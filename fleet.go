package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type fleetManager struct {
	nodes            fleetNodes
	mu               sync.Mutex
	settings         sync.Mutex
	file             string
	server           *Server
	data             fleetData
	health           map[string]fleetHealth
	checking         map[string]bool
	woken            map[string]time.Time
	tickets          map[string]fleetTicket
	timer            *time.Timer
	pending          int64
	busy             bool
	warning          string
	invalid          bool
	closed           bool
	io               fleetTransport
	changed          chan struct{}
	slots            chan struct{}
	snapshots        [2][]byte
	cacheZone        int
	receiver, portal *http.Server
	tail             tailRunner
	probePortal      func(Tail, Route) ProbeResult
}

func (s *Server) newFleet(transport fleetTransport) {
	f := &s.fleet
	f.file = s.file + ".fleet"
	f.server = s
	f.health = map[string]fleetHealth{}
	f.checking = map[string]bool{}
	f.woken = map[string]time.Time{}
	f.tickets = map[string]fleetTicket{}
	f.io = transport
	f.changed = make(chan struct{}, 1)
	f.slots = make(chan struct{}, 4)
	f.nodes.requests = make(chan struct{}, 4)
}

func (f *fleetManager) load() error {
	b, err := os.ReadFile(f.file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var data fleetData
	if err != nil || len(b) > 1024*1024 || json.Unmarshal(b, &data) != nil || len(data.Devices) > fleetLimit {
		return errors.New("无法读取设备配置，请检查 .fleet 文件")
	}
	seen := map[string]bool{}
	for _, d := range data.Devices {
		if d.ID == "" || seen[d.ID] || d.validate() != nil {
			return errors.New("设备记录无效，定时任务未启动")
		}
		seen[d.ID] = true
	}
	if m := data.Mobile; m != nil && (!m.valid() || len(m.Digest) != 43) {
		return errors.New("手机端配置无效")
	}
	if a := data.Receiver; a != nil && (!a.valid() || len(a.Digest) != 43 || len(a.Private) != ed25519.SeedSize) {
		return errors.New("受控端配置无效")
	}
	f.data = data
	return nil
}

func (s *Server) startFleet() func() {
	s.newFleet(fleetTransport{fleetProbe, fleetSend, fleetRemote, fleetPower})
	f := &s.fleet
	f.tail, f.probePortal = tailCommand, probeRoute
	if err := f.load(); err != nil {
		f.invalid = true
		f.warning = err.Error()
		return func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.restore()
		f.loop(ctx)
	}()
	return sync.OnceFunc(func() {
		cancel()
		f.settings.Lock()
		f.mu.Lock()
		f.closed = true
		f.cancelTimerLocked()
		f.mu.Unlock()
		if f.receiver != nil {
			f.receiver.Close()
		}
		if f.portal != nil {
			f.portal.Close()
		}
		f.settings.Unlock()
		f.nodes.close()
		<-done
	})
}

func (m fleetPortal) valid() bool {
	host, port, err := net.SplitHostPort(m.Host)
	n, e := strconv.Atoi(port)
	return err == nil && e == nil && n >= 1024 && n <= 65535 && strconv.Itoa(n) == port && strings.HasSuffix(host, ".ts.net") && tailHostname.MatchString(host) &&
		m.Login != "" && len(m.Login) <= 160 && !strings.ContainsAny(m.Login, " \r\n\t,")
}

func (a fleetGrant) valid() bool {
	return fleetTailIP(a.Bind) && fleetTailIP(a.Hub) && a.Bind != a.Hub && len(a.Scenes) <= 64
}

func (m fleetPortal) checkServe(tail Tail) error {
	host, port, _ := net.SplitHostPort(m.Host)
	httpsPort, _ := strconv.Atoi(port)
	if !m.valid() || !tail.Online || host != tail.DNS {
		return errors.New("请先连接 Tailscale 并填写控制端自己的完整域名")
	}
	if route, e := tail.routeAt(httpsPort, tail.DNS); e != nil {
		return errors.New("无法核对 Serve 规则，请检查 Tailscale 连接")
	} else if route.Remote != 0 {
		return errors.New("该端口已有共享，请更换空闲端口")
	}
	if slices.ContainsFunc(tail.Routes, func(v Route) bool { return v.Local == 9798 }) {
		return errors.New("本机 9798 端口已被其他规则引用，请先核对 Serve 规则")
	}
	return nil
}

func fleetHTTP(handler http.HandlerFunc) *http.Server {
	return &http.Server{Handler: handler, ReadHeaderTimeout: 4 * time.Second, ReadTimeout: 8 * time.Second, WriteTimeout: 110 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
}

func (f *fleetManager) openReceiver(a *fleetReceiver) (net.Listener, error) {
	if runtime.GOOS != "windows" || !a.valid() {
		return nil, errors.New("仅可在 Windows 上选择不同的本机和控制端 Tailscale 地址")
	}
	if _, err := fleetCert(a.Certificate, a.Bind); err != nil {
		return nil, err
	}
	t := readTailSnapshot()
	if !t.Online || t.IP != a.Bind {
		return nil, errors.New("请先连接到原 Tailscale 节点")
	}
	key := ed25519.NewKeyFromSeed(a.Private)
	cert := tls.Certificate{Certificate: [][]byte{a.Certificate}, PrivateKey: key}
	listener, err := net.Listen("tcp4", net.JoinHostPort(a.Bind, fleetAgentPort))
	if err != nil {
		return nil, errors.New("无法监听本机 Tailscale 地址的 9797 端口")
	}
	return tls.NewListener(listener, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13}), nil
}

func (f *fleetManager) restore() {
	f.settings.Lock()
	defer f.settings.Unlock()
	if f.closed {
		return
	}
	f.mu.Lock()
	mobile, receiver := f.data.Mobile, f.data.Receiver
	f.mu.Unlock()
	if mobile != nil && f.portal == nil {
		ln, err := net.Listen("tcp4", "127.0.0.1:9798")
		if err == nil {
			f.startPortal(ln)
		} else {
			f.mu.Lock()
			f.snapshots = [2][]byte{}
			f.warning = "手机入口未启动，请检查本机 9798 端口"
			f.mu.Unlock()
		}
	}
	if receiver != nil && f.receiver == nil {
		ln, err := f.openReceiver(receiver)
		if err == nil {
			f.receiver = fleetHTTP(f.servePeer)
			go f.receiver.Serve(ln)
			f.mu.Lock()
			if strings.HasPrefix(f.warning, "受控端未启动") {
				f.warning = ""
				f.snapshots = [2][]byte{}
			}
			f.mu.Unlock()
		} else {
			f.mu.Lock()
			f.snapshots = [2][]byte{}
			f.warning = "受控端未启动，" + err.Error()
			f.mu.Unlock()
		}
	}
}

type fleetSettings struct {
	Mobile   *fleetPortal `json:"mobile,omitempty"`
	PortalID string       `json:"portalID,omitempty"`
	Receiver *fleetGrant  `json:"receiver,omitempty"`
	Disable  bool         `json:"disable"`
}

func (f *fleetManager) configure(kind string, req fleetSettings) (string, error) {
	f.settings.Lock()
	defer f.settings.Unlock()
	if kind == "mobile" {
		f.server.writeMu.Lock()
		defer f.server.writeMu.Unlock()
	}
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return "", errFleetStale
	}
	configured := kind == "mobile" && f.data.Mobile != nil || kind == "receiver" && f.data.Receiver != nil
	current := f.data.Mobile
	f.mu.Unlock()
	if configured != req.Disable {
		return "", errors.New("设置已变化，请刷新后重试")
	}
	var ln net.Listener
	var err error
	var code, label string
	var portal *fleetMobile
	var receiver *fleetReceiver
	if kind == "mobile" {
		label = "手机入口"
		if req.Disable {
			if current == nil || current.revision() != req.PortalID {
				return "", errFleetStale
			}
			status, err := f.portalState(current, f.portalRunner(current.fleetPortal).read())
			if err != nil || !status.CanDisable {
				return "", errors.New("请先确认没有 Serve 规则指向本机 9798，再停用入口。可单独撤销令牌")
			}
		} else {
			if req.Mobile == nil || !req.Mobile.valid() {
				return "", errors.New("请核对 Tailscale 域名、HTTPS 端口和登录名")
			}
			if err := req.Mobile.checkServe(f.portalRunner(*req.Mobile).read()); err != nil {
				return "", err
			}
			if f.mountConflict(*req.Mobile) {
				return "", errors.New("端口与已保存的共享冲突，请先核对 Tailscale 页面")
			}
			code = rand.Text()
			portal = &fleetMobile{fleetPortal: *req.Mobile, Digest: fleetDigest(code)}
			ln, err = net.Listen("tcp4", "127.0.0.1:9798")
			if err != nil {
				return "", errors.New("本机 9798 端口被占用，请检查手机入口")
			}
		}
	} else {
		label = "电脑受控端"
		if !req.Disable {
			if req.Receiver == nil || !req.Receiver.valid() {
				return "", errors.New("请检查双方 Tailscale IPv4 地址")
			}
			cfg := f.server.currentConfig()
			for _, id := range req.Receiver.Scenes {
				if !slices.ContainsFunc(cfg.Workspaces, func(w Workspace) bool { return w.ID == id }) {
					return "", errors.New("请选择仍有效的本机工作场景")
				}
			}
			receiver, code, err = fleetNewReceiver(*req.Receiver)
			if err != nil {
				return "", err
			}
			ln, err = f.openReceiver(receiver)
			if err != nil {
				return "", err
			}
		}
	}
	f.mu.Lock()
	data := f.data
	if kind == "mobile" {
		data.Mobile = portal
	} else {
		data.Receiver = receiver
	}
	message := "启用" + label
	if req.Disable {
		message = "停用" + label
	}
	err = f.commitLocked(data, message)
	if err == nil {
		if kind == "receiver" {
			f.cancelTimerLocked()
		}
		f.warning = ""
		clear(f.tickets)
	}
	f.mu.Unlock()
	if err != nil {
		if ln != nil {
			ln.Close()
		}
		return "", err
	}
	if kind == "mobile" {
		if f.portal != nil {
			f.portal.Close()
			f.portal = nil
		}
		if ln != nil {
			f.startPortal(ln)
		}
	} else {
		if f.receiver != nil {
			f.receiver.Close()
			f.receiver = nil
		}
		if ln != nil {
			f.receiver = fleetHTTP(f.servePeer)
			go f.receiver.Serve(ln)
		}
	}
	return code, nil
}

func (s *Server) fleetAPI(w http.ResponseWriter, r *http.Request) {
	f := &s.fleet
	if !s.authorized(r) {
		if r.Method == "GET" && r.URL.Path == "/api/fleet" {
			fmt.Fprint(w, `{"locked":true}`)
		} else {
			http.Error(w, "请先验证本机托管权限", http.StatusForbidden)
		}
		return
	}
	f.route(w, r, "local")
}

func (f *fleetManager) route(w http.ResponseWriter, r *http.Request, origin string) {
	mobile := origin != "local"
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	if f.invalid || f.server == nil {
		http.Error(w, "设备中心配置无效，请检查 .fleet 文件后重启", 503)
		return
	}
	if !mobile && (r.URL.Path == "/api/fleet/nodes" || r.URL.Path == "/api/fleet/node") {
		f.nodeAPI(w, r)
		return
	}
	if r.Method == "GET" && r.URL.Path == "/api/fleet" {
		snapshot, err := f.snapshot(mobile)
		if err != nil {
			http.Error(w, "设备状态读取失败", 500)
			return
		}
		w.Write(snapshot)
		return
	}
	if r.Method != "POST" {
		http.Error(w, "不支持此操作", 405)
		return
	}
	var result any = struct{}{}
	var err error
	switch r.URL.Path {
	case "/api/fleet/action":
		var a fleetRequest
		if err = fleetDecode(w, r, &a); err == nil {
			result, err = f.command(r.Context(), a, origin)
		}
	case "/api/fleet/check":
		var req struct {
			ID string `json:"id"`
		}
		if err = fleetDecode(w, r, &req); err == nil {
			f.mu.Lock()
			var d fleetEntry
			if i := f.findLocked(req.ID); i >= 0 {
				d = f.data.Devices[i]
			}
			last := f.health[d.ID].Checked
			f.mu.Unlock()
			if d.ID == "" {
				err = errFleetStale
			} else if time.Now().Unix()-last >= 2 {
				f.poll(r.Context(), d)
			}
		}
	default:
		if mobile {
			http.Error(w, "手机端不允许修改设备配置", 403)
			return
		}
		switch r.URL.Path {
		case "/api/fleet/save", "/api/fleet/remove":
			var req struct {
				Device  fleetDevice `json:"device"`
				Pairing string      `json:"pairing"`
				Unpair  bool        `json:"unpair"`
			}
			if err = fleetDecode(w, r, &req); err == nil {
				err = f.edit(req.Device, req.Pairing, req.Unpair, r.URL.Path == "/api/fleet/remove")
			}
		case "/api/fleet/mobile", "/api/fleet/receiver":
			var req fleetSettings
			if err = fleetDecode(w, r, &req); err == nil {
				var code string
				code, err = f.configure(strings.TrimPrefix(r.URL.Path, "/api/fleet/"), req)
				reply := map[string]string{"code": code}
				if code != "" && r.URL.Path == "/api/fleet/mobile" {
					reply["portalID"] = (fleetMobile{Digest: fleetDigest(code)}).revision()
				}
				result = reply
			}
		case "/api/fleet/serve":
			var req fleetServeAction
			if err = fleetDecode(w, r, &req); err == nil {
				result, err = f.manageServe(req)
			}
		case "/api/fleet/cancel":
			f.mu.Lock()
			if f.timer == nil {
				err = errors.New("没有待取消的关机")
			} else {
				f.cancelTimerLocked()
				err = f.commitLocked(f.data, "本机取消定时关机")
			}
			f.mu.Unlock()
		default:
			http.NotFound(w, r)
			return
		}
	}
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	json.NewEncoder(w).Encode(result)
}

// Separate loopback server. Serve removes forged identity headers on ingress,
// but a local client can supply its own, so require a second, independent key.
func (f *fleetManager) serveMobile(w http.ResponseWriter, r *http.Request) {
	peer, _, _ := net.SplitHostPort(r.RemoteAddr)
	f.mu.Lock()
	m := f.data.Mobile
	f.mu.Unlock()
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
	if m == nil || peer != "127.0.0.1" || r.Host != m.Host ||
		r.Header.Get("X-Forwarded-Proto") != "https" || r.Header.Get("X-Forwarded-Host") != m.Host ||
		r.Header.Get("Tailscale-Funnel-Request") != "" || len(r.Header.Values("Tailscale-User-Login")) != 1 ||
		r.Header.Get("Tailscale-User-Login") != mime.QEncoding.Encode("utf-8", m.Login) {
		http.Error(w, "请使用已授权的 Tailscale 身份", 403)
		return
	}
	if m.Revoked {
		http.Error(w, "手机访问密钥已撤销", 403)
		return
	}
	if r.Method == "GET" {
		switch r.URL.Path {
		case "/":
			h.Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, fleetMobileHTML)
			return
		case "/fleet-mobile.js", "/fleet.js", "/icons.js", "/style.css", "/fleet.css", "/orbit.svg":
			staticHandler().ServeHTTP(w, r)
			return
		}
	}
	if !fleetAuth(r, m.Digest) || r.Header.Get("X-Orbit") != "1" ||
		(r.Method == "POST" || r.Header.Get("Origin") != "") && r.Header.Get("Origin") != "https://"+m.Host {
		http.Error(w, "访问密钥无效或已撤销", 403)
		return
	}
	f.route(w, r, "mobile:"+m.Digest)
}

const fleetMobileHTML = `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>设备中心 · Orbit</title><link rel="icon" href="/orbit.svg"><link rel="stylesheet" href="/style.css"><link rel="stylesheet" href="/fleet.css"><script defer src="/icons.js"></script><script defer src="/fleet.js"></script><script defer src="/fleet-mobile.js"></script></head><body class="fleet-mobile"><main class="wrap" id="devices"></main><dialog></dialog><div id="toasts" role="status"></div></body></html>`
