package orbit

import (
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Only nodes with an explicit owner binding AND a local opt-in can host
// these legacy names. They never fall through to the Orbit management API.
type gatewayEntry struct {
	Name       string `json:"name"`
	Local      int    `json:"local"`
	Remote     int    `json:"remote"`
	Enabled    bool   `json:"enabled"`
	Conflict   bool   `json:"conflict"`
	URL        string `json:"url"`
	kind, path string
}

var legacyEntries = [...]gatewayEntry{
	{Name: "Magpie Web", Local: 3430, Remote: 8443, kind: "magpie", path: "/magpie"},
	{Name: "Paseo", Local: 6767, Remote: 8444, kind: "paseo", path: "/paseo"},
	{Name: "MetaCubeXD", Local: 9098, Remote: 8447, kind: "metacubexd", path: "/clash"},
	{Name: "Orbit · 原首页和短链接", Local: 9780, Remote: 443, kind: "redirect"},
}

var magpieEntries = [...]gatewayEntry{
	{Name: "Magpie Web", Local: 3430, Remote: 3430, kind: "magpie", path: "/magpie"},
}

func gatewayFor(remote int) gatewayEntry {
	return findGateway(legacyEntries[:], remote)
}

func findGateway(entries []gatewayEntry, remote int) gatewayEntry {
	for _, e := range entries {
		if e.Remote == remote {
			return e
		}
	}
	return gatewayEntry{}
}

// The board opt-in grants only the Magpie entry. It must never bring up the
// Windows host's legacy apps, aliases, or their Serve management controls.
func (s *Server) gatewayProfile(a tailAccess) (string, []gatewayEntry) {
	dns := s.ownerDNS(a)
	if dns != "" {
		if s.currentConfig().Gateway {
			return dns, legacyEntries[:]
		}
		if a.MagpieWeb {
			return dns, magpieEntries[:]
		}
	}
	return "", nil
}

func legacyShortcut(path string) int {
	path = strings.TrimSuffix(path, "/")
	for _, e := range legacyEntries {
		if e.path != "" && path == e.path {
			return e.Remote
		}
	}
	return 0
}

func legacyIndex(dns string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.Method != "GET" && r.Method != "HEAD" {
			http.Error(w, "Method not allowed", 405)
			return
		}
		target := 9780
		if r.URL.Path != "/" {
			target = legacyShortcut(r.URL.Path)
			if target == 0 {
				http.NotFound(w, r)
				return
			}
		}
		w.Header().Set("Location", "https://"+dns+":"+strconv.Itoa(target)+"/")
		w.WriteHeader(http.StatusFound)
	})
}
func (s *Server) webGateways(a tailAccess) map[string]http.Handler {
	dns, entries := s.gatewayProfile(a)
	if dns == "" {
		return nil
	}
	result := make(map[string]http.Handler, len(entries))
	for _, e := range entries {
		m := Mount{Local: e.Local, Remote: e.Remote, Account: a.Account, DNS: dns}
		var h http.Handler
		if e.kind == "redirect" {
			h = legacyIndex(dns)
		} else {
			tr := &http.Transport{IdleConnTimeout: 30 * time.Second, MaxIdleConnsPerHost: 8, ResponseHeaderTimeout: 90 * time.Second}
			var key func() (string, error)
			if e.kind == "magpie" {
				key = magpieGatewayKey(m, tr)
			}
			h = migratedHandler(e.kind, m, tr, key)
		}
		next := guardOwner(m, h)
		host := m.authority()
		result[host] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			peer, _, err := net.SplitHostPort(r.RemoteAddr)
			if err != nil || peer != "127.0.0.1" || len(r.Header.Values("Tailscale-Funnel-Request")) > 0 ||
				len(r.Header.Values("X-Forwarded-Proto")) != 1 || r.Header.Get("X-Forwarded-Proto") != "https" ||
				len(r.Header.Values("X-Forwarded-Host")) != 1 || r.Header.Get("X-Forwarded-Host") != host || !viaServe(r) {
				http.Error(w, "仅限本机所属的 Tailscale 账号访问", 403)
				return
			}
			// Streaming uploads and upgrades may outlive the panel's read deadline.
			_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
			next.ServeHTTP(w, r)
		})
	}
	return result
}

// Annotate a snapshot only. Serve mutation and expiry always use the raw target.
func (s *Server) markGateways(t *Tail, a tailAccess) {
	dns, entries := s.gatewayProfile(a)
	if t.Error != "" || t.DNS == "" || dns != t.DNS || accountID(t.login) != a.Account {
		return
	}
	for i, r := range t.Routes {
		if e := findGateway(entries, r.Remote); e.Remote != 0 && r.Local == s.port && r.Simple && !r.TCP {
			t.Routes[i].Local = e.Local
			t.Routes[i].Gateway = true
		}
	}
}
func (s *Server) gatewaySettings(w http.ResponseWriter, r *http.Request, a tailAccess) {
	if !s.operatorOnly(w, r) {
		return
	}
	dns, entries := s.gatewayProfile(a)
	if dns == "" {
		http.NotFound(w, r)
		return
	}
	var req struct {
		DNS     string `json:"dns"`
		Remote  int    `json:"remote"`
		Enabled *bool  `json:"enabled"`
	}
	switch r.Method {
	case "POST":
		if !orbitBody(w, r, &req) {
			return
		}
		if req.DNS != dns || req.Enabled == nil || findGateway(entries, req.Remote).Remote == 0 {
			http.Error(w, "请刷新后核对原入口", 400)
			return
		}
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
	case "GET":
	default:
		http.Error(w, "操作不支持", 405)
		return
	}
	t := readTailSnapshot()
	if t.Error != "" || t.DNS != dns || accountID(t.login) != a.Account {
		http.Error(w, "无法确认此设备的 Tailscale 账号，请检查连接", 409)
		return
	}
	if req.Enabled != nil {
		// changeTail independently checks for conflicts and reads back the exact rule.
		err := changeTail(s.port, req.Remote, *req.Enabled, dns, false)
		s.states.invalidate()
		if err != nil {
			http.Error(w, err.Error(), 409)
			return
		}
		t = readTailSnapshot()
		if t.Error != "" || t.DNS != dns || accountID(t.login) != a.Account {
			http.Error(w, "请刷新确认入口状态", 409)
			return
		}
	}
	s.markGateways(&t, a)
	items := append([]gatewayEntry(nil), entries...)
	for i, e := range items {
		if e.Remote == 443 && a.DefaultHTTPS {
			items[i].Name = "Orbit · 默认首页和短链接"
		}
		route, _ := t.routeAt(e.Remote, dns)
		items[i].Enabled = route.Gateway
		items[i].Conflict = route.Remote != 0 && !route.Gateway
		if route.Gateway {
			items[i].URL = route.URL
		}
	}
	orbitReply(w, map[string]any{"dns": dns, "items": items}, nil)
}
