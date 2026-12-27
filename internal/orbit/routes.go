package orbit

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"orbit/web"
)

func (s *Server) handler() http.Handler {
	static := web.Handler()
	access := loadTailAccess(s.file)
	gateways := s.webGateways(access)
	root := ""
	if access.DefaultHTTPS {
		root = s.ownerDNS(access)
	}
	suffix := ":" + strconv.Itoa(s.port)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Keep each origin exact, including for POSTs. Only the three legacy
		// shortcuts still go through the redirect handler on the shared root.
		binding := access
		if root != "" && r.Host == root && (gateways[root] == nil || legacyShortcut(r.URL.Path) == 0) {
			binding.Host = root
		} else if next := gateways[r.Host]; next != nil {
			next.ServeHTTP(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		remote := (r.Host != "127.0.0.1"+suffix && r.Host != "localhost"+suffix) || forwarded(r)
		login := s.panel.current.Load()
		if remote {
			if !binding.permits(r) || access.owner && s.password == "" && login == nil && !viaServe(r) {
				http.Error(w, "此入口仅允许本机或已授权的 Tailscale 账号访问", 403)
				return
			}
			h.Set("Cross-Origin-Resource-Policy", "same-origin")
		} else if r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+r.Host {
			http.Error(w, "仅限本机访问", 403)
			return
		}
		if s.password != "" || login != nil {
			if !s.acceptLogin(r, login) {
				h.Set("WWW-Authenticate", `Basic realm="Orbit", charset="UTF-8"`)
				http.Error(w, "需要登录", 401)
				return
			}
			if login != nil {
				r = r.WithContext(context.WithValue(r.Context(), panelKey{}, login))
			}
		}
		if remote {
			if access.owner {
				r = r.WithContext(context.WithValue(r.Context(), ownerKey{}, true))
				h.Set("X-Orbit-Owner", "1")
				if access.MagpieWeb && root != "" && r.Host == root && gateways[root+":3430"] != nil &&
					strings.TrimSuffix(r.URL.Path, "/") == "/magpie" && viaServe(r) {
					h.Set("Location", "https://"+root+":3430/")
					w.WriteHeader(http.StatusFound)
					return
				}
			} else {
				h.Set("X-Orbit-Preview", "1")
			}
		}
		if r.URL.Path == "/open-tool" {
			s.openTool(w, r)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			static.ServeHTTP(w, r)
			return
		}
		if r.Header.Get("X-Orbit") != "1" {
			http.Error(w, "请求无效", 403)
			return
		}
		h.Set("Content-Type", "application/json")
		if remote && !access.owner {
			s.previewAPI(w, r)
			return
		}
		switch {
		case r.URL.Path == "/api/plugin-accounts":
			s.pluginAccountsAPI(w, r)
		case r.URL.Path == "/api/settings/magpie":
			s.magpieSettings(w, r)
		case r.URL.Path == "/api/settings/gateway":
			s.gatewaySettings(w, r, access)
		case r.URL.Path == "/api/update":
			s.updateAPI(w, r)
		case r.URL.Path == "/api/settings/account":
			s.panelAccountAPI(w, r)
		case r.URL.Path == "/api/activity" && r.Method == "GET":
			s.activityAPI(w, r)
		case r.URL.Path == "/api/health" || strings.HasPrefix(r.URL.Path, "/api/health/"):
			s.healthAPI(w, r)
		case r.URL.Path == "/api/jobs" || strings.HasPrefix(r.URL.Path, "/api/jobs/"):
			s.jobsAPI(w, r)
		case r.URL.Path == "/api/tool-services" || (r.URL.Path == "/api/tool-services/startup" && r.Method == "POST"):
			s.toolServicesAPI(w, r)
		case r.URL.Path == "/api/plugins" || strings.HasPrefix(r.URL.Path, "/api/plugins/"):
			s.pluginsAPI(w, r)
		case r.URL.Path == "/api/apps" || strings.HasPrefix(r.URL.Path, "/api/apps/"):
			s.appsAPI(w, r)
		case r.URL.Path == "/api/tailscale":
			s.tailscaleAPI(w, r)
		case r.URL.Path == "/api/smartclash":
			s.smartClashAPI(w, r)
		case r.URL.Path == "/api/mihomo" || strings.HasPrefix(r.URL.Path, "/api/mihomo/"):
			s.mihomoAPI(w, r)
		case (r.Method == "GET" || r.Method == "POST") && (r.URL.Path == "/api/network" || strings.HasPrefix(r.URL.Path, "/api/network/")):
			s.networkAPI(w, r)
		case (r.Method == "GET" || r.Method == "POST") && (r.URL.Path == "/api/fleet" || strings.HasPrefix(r.URL.Path, "/api/fleet/")):
			s.fleetAPI(w, r)
		case r.URL.Path == "/api/probe" && r.Method == "GET":
			s.checkShare(w, r)
		case r.URL.Path == "/api/state/stream" && r.Method == "GET":
			s.stateStream(w, r)
		case r.URL.Path == "/api/state" && r.Method == "GET":
			w.Header().Set("X-Orbit-Stream", "1")
			s.states.serve(w, r, 2*time.Second, s.stateJSON)
		case r.URL.Path == "/api/units" && r.Method == "GET":
			s.units.serve(w, r, 5*time.Second, unitsJSON)
		case r.Method == "GET" && (r.URL.Path == "/api/operator" || r.URL.Path == "/api/program" || r.URL.Path == "/api/logs" || r.URL.Path == "/api/listener" || r.URL.Path == "/api/ready"):
			s.utilities(w, r)
		case r.URL.Path == "/api/action" && r.Method == "POST":
			var a Action
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&a) != nil {
				http.Error(w, "请求格式错误", 400)
				return
			}
			if a.Action == "expire" {
				http.Error(w, "操作不支持", 400)
				return
			}
			a.Privileged = s.authorized(r)
			if err := s.mutate(a); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			fmt.Fprint(w, "{}")
		default:
			http.NotFound(w, r)
		}
	})
}
