package orbit

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"orbit/web"
)

// Never serve third-party code under the management origin. Each registered
// local tool gets its own loopback origin on demand. No credentials are added.
type toolViews struct {
	mu     sync.Mutex
	byPort map[int]*toolView
	closed bool
}
type toolView struct {
	id        string
	addr      string
	srv       *http.Server
	transport *http.Transport
	cancel    context.CancelFunc
}

func (v *toolView) close() {
	v.cancel()
	v.srv.Close()
	v.transport.CloseIdleConnections()
}
func (vs *toolViews) close() {
	vs.mu.Lock()
	defer vs.mu.Unlock()
	vs.closed = true
	for _, v := range vs.byPort {
		v.close()
	}
	vs.byPort = nil
}
func (vs *toolViews) hidden() map[int]bool {
	vs.mu.Lock()
	defer vs.mu.Unlock()
	var out map[int]bool
	for _, v := range vs.byPort {
		if out == nil {
			out = map[int]bool{}
		}
		_, p, _ := net.SplitHostPort(v.addr)
		port, _ := strconv.Atoi(p)
		out[port] = true
	}
	return out
}

func (s *Server) webTool(port int) string {
	if !validPort(port) || port == s.port {
		return ""
	}
	cfg := s.currentConfig()
	for _, svc := range cfg.Services {
		if svc.Port == port && svc.Managed != "" {
			id := managedToolID(cfg.Programs[svc.Managed])
			if id == "ai" || svc.Protocol != "http" || !s.hub.pluginEnabled(id) {
				return ""
			}
			return id
		}
	}
	s.hub.mu.RLock()
	defer s.hub.mu.RUnlock()
	for _, c := range s.hub.items {
		if c.Kind == "ai" || !s.hub.plugins.enabled(c.Kind) {
			continue
		}
		u, err := url.Parse(c.Base)
		if err != nil || u.Scheme != "http" || u.User != nil || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost") {
			continue
		}
		if u.Port() == strconv.Itoa(port) || (u.Port() == "" && port == 80) {
			return c.Kind
		}
	}
	return ""
}

func (s *Server) toolViewOrigin(port int, id string) (string, error) {
	vs := &s.views
	vs.mu.Lock()
	defer vs.mu.Unlock()
	if vs.closed {
		return "", errors.New("Orbit 已关闭")
	}
	if v := vs.byPort[port]; v != nil {
		if v.id == id {
			return "http://" + v.addr, nil
		}
		v.close()
		delete(vs.byPort, port)
	}
	if len(vs.byPort) >= 96 {
		return "", errors.New("已打开的工具过多，请重新启动 Orbit")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithCancel(context.Background())
	addr := ln.Addr().String()
	tr := &http.Transport{IdleConnTimeout: 45 * time.Second, MaxIdleConnsPerHost: 6, ResponseHeaderTimeout: 90 * time.Second}
	dest := &url.URL{Scheme: "http", Host: serveLoopback(port)}
	proxy := &httputil.ReverseProxy{Transport: skinTransport{tr}, Rewrite: func(p *httputil.ProxyRequest) {
		p.SetURL(dest)
		p.Out.Host = dest.Host
		for k := range p.Out.Header {
			if strings.HasPrefix(k, "Tailscale-") || strings.HasPrefix(k, "X-Orbit") || strings.HasPrefix(k, "X-Forwarded-") {
				p.Out.Header.Del(k)
			}
		}
		if p.In.Header.Get("Origin") != "" {
			p.Out.Header.Set("Origin", "http://"+dest.Host)
		}
	}, ModifyResponse: func(r *http.Response) error {
		if loc, e := r.Location(); e == nil && loc.Scheme == "http" && loc.User == nil && redirectPort(loc) == port && (loc.Hostname() == "localhost" || loc.Hostname() == "127.0.0.1") {
			loc.Host = addr
			r.Header.Set("Location", loc.String())
		}
		if r.Header.Get("Access-Control-Allow-Origin") == "http://"+dest.Host {
			r.Header.Set("Access-Control-Allow-Origin", "http://"+addr)
		}
		return nil
	}, ErrorHandler: func(w http.ResponseWriter, r *http.Request, e error) {
		http.Error(w, "工具未启动，或当前无法连接。", 502)
	}}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if r.Host != addr || r.URL.IsAbs() || r.Method == "CONNECT" || len(r.Header.Values("Origin")) > 1 || (origin != "" && origin != "http://"+addr) || (r.Header.Get("Sec-Fetch-Site") == "cross-site" && r.Header.Get("Sec-Fetch-Mode") != "navigate") {
			http.Error(w, "仅可从本机打开工具", 403)
			return
		}
		if s.webTool(port) != id {
			http.Error(w, "插件已停用或连接已变化，请从 Orbit 重新打开", 410)
			return
		}
		serveToolUI(w, r, id, proxy)
	})
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	if vs.byPort == nil {
		vs.byPort = map[int]*toolView{}
	}
	vs.byPort[port] = &toolView{id, addr, srv, tr, cancel}
	go srv.Serve(ln)
	return "http://" + addr, nil
}

func (s *Server) openTool(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" || forwarded(r) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, "请从本机 Orbit 打开", 403)
		return
	}
	port, _ := strconv.Atoi(r.URL.Query().Get("port"))
	id := s.webTool(port)
	if id == "" || r.URL.Query().Get("id") != id {
		http.Error(w, "找不到此工具，请刷新插件列表", 404)
		return
	}
	origin, err := s.toolViewOrigin(port, id)
	if err != nil {
		http.Error(w, err.Error(), 503)
		return
	}
	http.Redirect(w, r, origin+"/.orbit/open?"+r.URL.Query().Encode(), http.StatusFound)
}

var skinCode = regexp.MustCompile("^[0-9a-f]{30}-(light|dark)-(glass|classic)-([1-9]|1[0-9]|2[0-4])-(sans|serif)$")

const defaultSkin = "10111b191b25f6f6fc999eb4a793ff-dark-glass-12-sans"

func skinVars(code string) string {
	if !skinCode.MatchString(code) {
		code = defaultSkin
	}
	p := strings.Split(code, "-")
	font := "Inter,'Segoe UI','Microsoft YaHei UI',sans-serif"
	if p[4] == "serif" {
		font = "'Songti SC','STSong','SimSun',serif"
	}
	return fmt.Sprintf(":root{--orbit-bg:#%s;--orbit-surface:#%s;--orbit-fg:#%s;--orbit-muted:#%s;--orbit-accent:#%s;--orbit-line:#%s20;--orbit-radius:%spx;--orbit-font:%s}\n", code[:6], code[6:12], code[12:18], code[18:24], code[24:30], code[12:18], p[3], font)
}

type skinKey struct{}
type skinChoice struct{ id, code string }
type skinTransport struct{ http.RoundTripper }

type viewResource struct {
	body    []byte
	version string
}

func skinResource(path string) func() viewResource {
	return sync.OnceValue(func() viewResource {
		b, err := web.ReadFile(path)
		if err != nil {
			panic(err)
		}
		return viewResource{b, fmt.Sprintf("%x", sha256.Sum256(b))}
	})
}

var skinCSS = skinResource("tool-skin.css")
var skinJS = skinResource("tool-skin.js")

func serveToolUI(w http.ResponseWriter, r *http.Request, id string, proxy http.Handler) {
	if id == "" {
		proxy.ServeHTTP(w, r)
		return
	}
	name := "OrbitAppearance-" + id
	code := defaultSkin
	if c, err := r.Cookie(name); err == nil && (c.Value == "off" || skinCode.MatchString(c.Value)) {
		code = c.Value
	}
	if r.Method == "GET" {
		switch r.URL.Path {
		case "/.orbit/open":
			q := r.URL.Query()
			path := q.Get("next")
			if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.ContainsAny(path, "\\\r\n\t") {
				http.Error(w, "请重新打开插件", 400)
				return
			}
			if t := q.Get("theme"); t == "off" || skinCode.MatchString(t) {
				code = t
			}
			http.SetCookie(w, &http.Cookie{Name: name, Value: code, Path: "/", SameSite: http.SameSiteLaxMode, Secure: tailSkinTLS(r), HttpOnly: true, MaxAge: 86400 * 180})
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, path, http.StatusFound)
			return
		case "/.orbit/skin.css", "/.orbit/skin.js":
			css := strings.HasSuffix(r.URL.Path, ".css")
			asset := skinJS
			mime := "text/javascript"
			if css {
				asset = skinCSS
				mime = "text/css"
			}
			resource := asset()
			tag := resource.version
			if css {
				tag += "-" + code
			}
			tag = strconv.Quote(tag)
			w.Header().Set("ETag", tag)
			w.Header().Set("Vary", "Cookie")
			if r.Header.Get("If-None-Match") == tag {
				w.WriteHeader(304)
				return
			}
			w.Header().Set("Content-Type", mime+"; charset=utf-8")
			w.Header().Set("Cache-Control", "private, no-cache")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			if css {
				io.WriteString(w, skinVars(code))
			}
			w.Write(resource.body)
			return
		}
	}
	if code != "off" && r.Method == "GET" && (r.Header.Get("Sec-Fetch-Dest") == "document" || strings.Contains(r.Header.Get("Accept"), "text/html") || r.URL.Path == "/") {
		r = r.WithContext(context.WithValue(r.Context(), skinKey{}, skinChoice{id, code}))
	}
	proxy.ServeHTTP(w, r)
}
func tailSkinTLS(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

func (t skinTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	theme, has := r.Context().Value(skinKey{}).(skinChoice)
	// Palette cookies are private to the view and never part of the upstream API.
	if strings.Contains(r.Header.Get("Cookie"), "OrbitAppearance-") {
		cookies := r.Header.Values("Cookie")
		r.Header.Del("Cookie")
		for _, line := range cookies {
			var keep []string
			for cookie := range strings.SplitSeq(line, ";") {
				cookie = strings.TrimSpace(cookie)
				if cookie != "" && !strings.HasPrefix(cookie, "OrbitAppearance-") {
					keep = append(keep, cookie)
				}
			}
			if len(keep) > 0 {
				r.Header.Add("Cookie", strings.Join(keep, "; "))
			}
		}
	}
	if has {
		r.Header.Del("Accept-Encoding")
		r.Header.Del("If-None-Match")
		r.Header.Del("If-Modified-Since")
	}
	res, err := t.RoundTripper.RoundTrip(r)
	if err == nil && has {
		injectToolPage(res, theme)
	}
	return res, err
}

var htmlStart = regexp.MustCompile("(?i)<html([\\s>])")
var headEnd = regexp.MustCompile("(?i)</head\\s*>")
var bodyStart = regexp.MustCompile("(?i)<body[\\s>]")

type skinBody struct {
	io.Reader
	io.Closer
}

// Inspect only a bounded prefix of navigations; never buffer downloads, streams
// or API responses. Keep CSP and the tool's script tags intact.
func injectToolPage(res *http.Response, theme skinChoice) {
	if res.StatusCode != 200 || !strings.EqualFold(strings.TrimSpace(strings.SplitN(res.Header.Get("Content-Type"), ";", 2)[0]), "text/html") || res.Header.Get("Content-Encoding") != "" || res.Header.Get("Content-Disposition") != "" {
		return
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	defer func() { res.Body = skinBody{io.MultiReader(bytes.NewReader(b), res.Body), res.Body} }()
	if err != nil {
		return
	}
	pos := headEnd.FindIndex(b)
	if pos == nil {
		pos = bodyStart.FindIndex(b)
	}
	if pos == nil {
		return
	}
	p := strings.Split(theme.code, "-")
	attr := fmt.Sprintf(" data-orbit-tool=\"%s\" data-orbit-mode=\"%s\" data-orbit-surface=\"%s\"", html.EscapeString(theme.id), p[1], p[2])
	extra := "<link rel=\"stylesheet\" href=\"/.orbit/skin.css\"><script defer src=\"/.orbit/skin.js\"></script>"
	var out bytes.Buffer
	out.Grow(len(b) + len(extra) + len(attr) + 6)
	if at := htmlStart.FindIndex(b[:pos[0]]); at != nil {
		out.Write(b[:at[0]+5])
		out.WriteString(attr)
		out.Write(b[at[0]+5 : pos[0]])
	} else {
		before := b[:pos[0]]
		cut := 0
		if bytes.HasPrefix(bytes.ToLower(bytes.TrimSpace(before)), []byte("<!doctype")) {
			cut = bytes.IndexByte(before, '>') + 1
		}
		out.Write(before[:cut])
		out.WriteString("<html" + attr + ">")
		out.Write(before[cut:])
	}
	out.WriteString(extra)
	out.Write(b[pos[0]:])
	b = out.Bytes()
	res.ContentLength = -1
	for _, k := range []string{"Content-Length", "ETag", "Last-Modified", "Content-MD5", "Digest"} {
		res.Header.Del(k)
	}
	res.Header.Set("Cache-Control", "private, no-store")
}
