package orbit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// A bridge has its own loopback listener and exactly one fixed destination.
// Never attach this handler to the management server or use a request-supplied target.
type bridge struct {
	server    *http.Server
	cancel    context.CancelFunc
	transport *http.Transport
	expires   atomic.Int64
}

func (m Mount) target() int {
	if m.Guard != 0 {
		return m.Guard
	}
	return m.Local
}
func (m Mount) matches(r Route) bool {
	return r.Remote == m.Remote && r.Simple && r.Local == m.target() && r.TCP == m.TCP
}
func (m Mount) authority() string {
	if m.Remote == 443 {
		return m.DNS
	}
	return net.JoinHostPort(m.DNS, strconv.Itoa(m.Remote))
}
func accountID(login string) string {
	if login == "" {
		return ""
	}
	h := sha256.Sum256([]byte(strings.ToLower(login)))
	return hex.EncodeToString(h[:])
}

func rejectsHost(m Mount) bool {
	return rejectsHostAt(m, "")
}

func rejectsHostAt(m Mount, rawPath string) bool {
	if !validPort(m.Local) || !validPort(m.Remote) || !tailHostname.MatchString(m.DNS) {
		return false
	}
	path, _ := probePath(rawPath)
	if path == "" {
		return false
	}
	req, e := http.NewRequest(http.MethodGet, "http://"+serveLoopback(m.Local)+path, nil)
	if e != nil {
		return false
	}
	req.Host = m.authority()
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	tr := http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 32 << 10}
	res, e := tr.RoundTrip(req.WithContext(ctx))
	if e != nil {
		return false
	}
	defer res.Body.Close()
	return probeHTTP(res, cancel).State == "host"
}

func guardedHandler(m Mount, tr http.RoundTripper) http.Handler {
	return guardedToolHandler(m, tr, nil)
}
func guardedToolHandler(m Mount, tr http.RoundTripper, tool func() string) http.Handler {
	if tool != nil {
		tr = skinTransport{tr}
	}
	dest := &url.URL{Scheme: "http", Host: serveLoopback(m.Local)}
	expected := m.authority()
	proxy := httputil.ReverseProxy{
		Transport: tr,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(dest)
			p.Out.Host = dest.Host
			for key := range p.Out.Header {
				k := strings.ToLower(key)
				if strings.HasPrefix(k, "tailscale-") || strings.HasPrefix(k, "x-orbit") || strings.HasPrefix(k, "x-forwarded-") {
					p.Out.Header.Del(key)
				}
			}
			// The browser origin has already been checked against the exact HTTPS endpoint.
			if p.In.Header.Get("Origin") != "" {
				p.Out.Header.Set("Origin", "http://"+dest.Host)
			}
			p.Out.Header.Set("X-Forwarded-Proto", "https")
			p.Out.Header.Set("X-Forwarded-Host", expected)
		},
		ModifyResponse: func(r *http.Response) error {
			if r.Header.Get("Access-Control-Allow-Origin") == "http://"+dest.Host {
				r.Header.Set("Access-Control-Allow-Origin", "https://"+expected)
			}
			if u, e := r.Location(); e == nil && u.User == nil &&
				(u.Scheme == "http" || u.Scheme == "https") && redirectPort(u) == m.Local {
				switch strings.ToLower(strings.TrimSuffix(u.Hostname(), ".")) {
				case "127.0.0.1", "localhost", "::1":
					u.Scheme = "https"
					u.Host = expected
					r.Header.Set("Location", u.String())
				}
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, e error) { http.Error(w, "Local service unavailable", 502) },
	}
	return guardOwner(m, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if tool != nil {
			serveToolUI(w, r, tool(), &proxy)
			return
		}
		proxy.ServeHTTP(w, r)
	}))
}

func guardOwner(m Mount, next http.Handler) http.Handler {
	expected := m.authority()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logins := r.Header.Values("Tailscale-User-Login")
		origins := r.Header.Values("Origin")
		if m.Account == "" || len(logins) != 1 || accountID(logins[0]) != m.Account || !strings.EqualFold(r.Host, expected) ||
			len(origins) > 1 || len(origins) == 1 && origins[0] != "https://"+expected || r.URL.IsAbs() || r.Method == http.MethodConnect ||
			(r.Header.Get("Sec-Fetch-Site") == "cross-site" && r.Header.Get("Sec-Fetch-Mode") != "navigate") {
			http.Error(w, "Access restricted to the node owner", 403)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) openBridge(m *Mount) error {
	if m.TCP || !validPort(m.Local) || m.Local == s.port || !validPort(m.Remote) || m.Account == "" || !tailHostname.MatchString(m.DNS) ||
		m.Guard != 0 && (!validPort(m.Guard) || m.Guard == s.port || m.Guard == m.Local) {
		return errors.New("无法建立独立的共享入口")
	}
	var ln net.Listener
	var err error
	if m.Guard != 0 {
		ln, err = net.Listen("tcp4", serveLoopback(m.Guard))
	} else {
		// Keep listener ports out of the normal OS ephemeral range.
		for i := 0; i < 16; i++ {
			ln, err = net.Listen("tcp4", serveLoopback(18000+rand.IntN(10000)))
			if err == nil {
				break
			}
		}
	}
	if err != nil {
		return errors.New("本机共享入口已被占用，请检查端口")
	}
	m.Guard = ln.Addr().(*net.TCPAddr).Port
	ctx, cancel := context.WithCancel(context.Background())
	tr := &http.Transport{IdleConnTimeout: 30 * time.Second, MaxIdleConnsPerHost: 4, ResponseHeaderTimeout: 60 * time.Second}
	b := &bridge{cancel: cancel, transport: tr}
	b.expires.Store(m.Expires)
	localPort := m.Local
	handler := guardedToolHandler(*m, tr, func() string { return s.webTool(localPort) })
	gated := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if until := b.expires.Load(); until > 0 && time.Now().Unix() >= until {
			http.Error(w, "Share expired", http.StatusGone)
			return
		}
		handler.ServeHTTP(w, r)
	})
	server := &http.Server{Handler: gated, BaseContext: func(net.Listener) context.Context { return ctx }, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 64 << 10}
	if s.guards == nil {
		s.guards = map[int]*bridge{}
	}
	b.server = server
	port := m.Guard
	s.guards[port] = b
	s.activeBridges.Store(port, b)
	go func() {
		defer s.activeBridges.CompareAndDelete(port, b)
		if err := server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Print("共享入口中断：", err)
		}
	}()
	return nil
}
func (s *Server) restoreBridges() {
	for _, m := range s.currentConfig().Mounts {
		if m.Guard != 0 {
			if err := s.openBridge(&m); err != nil {
				log.Print(err)
				s.withdrawGuard(m)
			}
		}
	}
}
func (s *Server) closeBridge(port int) {
	if b := s.guards[port]; b != nil {
		s.activeBridges.CompareAndDelete(port, b)
		b.cancel()
		b.server.Close()
		b.transport.CloseIdleConnections()
		delete(s.guards, port)
	}
}
func (s *Server) closeBridges() {
	for port := range s.guards {
		s.closeBridge(port)
	}
}
func (s *Server) retireBridges(cfg Config) {
	for port, b := range s.guards {
		idx := slices.IndexFunc(cfg.Mounts, func(m Mount) bool { return m.Guard == port })
		if idx < 0 {
			s.closeBridge(port)
		} else {
			b.expires.Store(cfg.Mounts[idx].Expires)
		}
	}
}

func (s *Server) protect(m *Mount, previous int) error {
	t := readTail()
	if _, e := t.routeAt(m.Remote, m.DNS); e != nil {
		return e
	}
	next := *m
	next.Account = accountID(t.login)
	if next.Account == "" {
		return errors.New("服务拒绝节点域名，且无法验证本机所属账号。请先为应用添加准确的节点域名")
	}
	if e := s.openBridge(&next); e != nil {
		return e
	}
	for _, svc := range s.currentConfig().Services {
		if svc.Port == next.Guard {
			s.closeBridge(next.Guard)
			return errors.New("共享入口与已保存端口冲突，请重试")
		}
	}
	err := s.publish(next, previous)
	if err != nil && !errors.Is(err, errServeUnconfirmed) {
		s.closeBridge(next.Guard)
		return err
	}
	*m = next
	return err
}

// Never leave a persistent Serve destination pointing to a free internal
// listener on graceful shutdown. Only exact guards are eligible for removal.
func (s *Server) stopSharing() {
	for _, m := range s.currentConfig().Mounts {
		if m.Guard != 0 {
			s.withdrawGuard(m)
		}
	}
	s.closeBridges()
}
func (s *Server) withdrawGuard(m Mount) {
	cfg := s.currentConfig()
	for _, v := range cfg.Services {
		if v.Port == m.Local {
			err := s.mutate(Action{Action: "unmount", Service: v, Port: v.Port, DNS: m.DNS, ExpectedExpiry: &m.Expires, Privileged: true})
			if err != nil {
				log.Printf("未确认关闭仅本人入口 :%d，请核对 Tailscale Serve：%v", m.Remote, err)
			}
			return
		}
	}
}

// An external HTTPS route can be checked, but never adopted, repaired or
// removed. Only probe the current Serve root on our own node, never its
// private proxy URL. A changed destination invalidates the client's request.
func externalProbeRoute(t Tail, port, remote int) (Route, bool) {
	if !validPort(port) || !validPort(remote) {
		return Route{}, false
	}
	r, err := t.routeAt(remote, t.DNS)
	return r, err == nil && r.Local == port && !r.TCP && r.URL == "https://"+(Mount{Remote: remote, DNS: t.DNS}).authority()
}

func sharePath(cfg Config, port int) string {
	for _, svc := range cfg.Services {
		if svc.Port == port && svc.Protocol == "http" {
			return svc.Path
		}
	}
	return ""
}

func (s *Server) checkShare(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	port, err := strconv.Atoi(q.Get("port"))
	if err != nil || !validPort(port) || len(q["port"]) != 1 {
		http.Error(w, "请选择有效的本机端口", 400)
		return
	}
	cfg := s.currentConfig()
	if q.Has("remote") {
		remote, err := strconv.Atoi(q.Get("remote"))
		if err != nil || !validPort(remote) || len(q["remote"]) != 1 {
			http.Error(w, "请选择有效的共享端口", 400)
			return
		}
		t := readTailSnapshot()
		if cfg.Gateway || remote == 3430 {
			s.markGateways(&t, loadTailAccess(s.file))
		}
		route, ok := externalProbeRoute(t, port, remote)
		if !ok {
			http.Error(w, "未能确认原 HTTPS 转发目标，请刷新共享列表", 409)
			return
		}
		path := ""
		if route.Simple {
			path = sharePath(cfg, port)
		}
		json.NewEncoder(w).Encode(probeRoutePath(t, route, path))
		return
	}
	for _, m := range cfg.Mounts {
		if m.Local != port {
			continue
		}
		if m.Guard != 0 {
			if _, ok := s.activeBridges.Load(m.Guard); !ok {
				http.Error(w, "转发入口未运行，请检查 Tailscale Serve", 409)
				return
			}
		}
		t := readTailSnapshot()
		route, e := t.routeAt(m.Remote, m.DNS)
		if e != nil || !m.matches(route) {
			http.Error(w, "无法确认当前共享规则，请刷新核对", 409)
			return
		}
		result := probeRoutePath(t, route, sharePath(cfg, port))
		json.NewEncoder(w).Encode(result)
		return
	}
	http.Error(w, "找不到 Orbit 创建的共享", 404)
}
