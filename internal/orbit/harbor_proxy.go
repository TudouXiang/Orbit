package orbit

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Called only after the bridge has checked the Serve identity and origin.
// Upstreams are fixed installation endpoints, never taken from the request.
func migratedHandler(kind string, m Mount, tr http.RoundTripper, key func() (string, error)) http.Handler {
	port := map[string]int{"magpie": 3430, "paseo": 6767, "metacubexd": 9098}[kind]
	if port == 0 || port != m.Local || m.TCP || !validPort(m.Remote) || !tailHostname.MatchString(m.DNS) {
		return http.NotFoundHandler()
	}
	if tr == nil {
		tr = &http.Transport{}
	}
	if kind == "magpie" {
		tr = magpieTransport{tr, key}
	}
	page := migratedProxy(kind, m, tr, false)
	var core http.Handler
	if kind == "metacubexd" {
		core = migratedProxy(kind, m, tr, true)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if r.URL.IsAbs() || r.Method == http.MethodConnect || !strings.HasPrefix(path, "/") ||
			strings.HasPrefix(path, "//") || strings.Contains(path, "\\") {
			http.Error(w, "Invalid service request", http.StatusBadRequest)
			return
		}
		if upgrade := r.Header.Get("Upgrade"); upgrade != "" &&
			(!strings.EqualFold(upgrade, "websocket") || r.Header.Get("Origin") != "https://"+m.authority()) {
			http.Error(w, "Invalid service origin", http.StatusForbidden)
			return
		}
		if core != nil {
			if path == "/config.js" && (r.Method == "GET" || r.Method == "HEAD") {
				w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("X-Content-Type-Options", "nosniff")
				if r.Method == "GET" {
					io.WriteString(w, "window.__METACUBEXD_CONFIG__={defaultBackendURL:location.origin+'/mihomo',githubToken:''};")
				}
				return
			}
			if strings.HasPrefix(path, "/mihomo/") {
				if strings.HasPrefix(path, "/mihomo//") || !strings.HasPrefix(r.URL.EscapedPath(), "/mihomo/") {
					http.Error(w, "Invalid controller path", http.StatusBadRequest)
					return
				}
				core.ServeHTTP(w, r)
				return
			}
		}
		page.ServeHTTP(w, r)
	})
}

type magpieTransport struct {
	next http.RoundTripper
	key  func() (string, error)
}

// Read the current WebKey for each request, including WebSocket handshakes.
// Never attach it to a request to the controller, another service or a redirect.
func (t magpieTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	const target = "127.0.0.1:3430"
	if r.URL.Scheme != "http" || r.URL.Host != target || r.Host != target || t.key == nil {
		return nil, errors.New("invalid Magpie destination")
	}
	k, err := t.key()
	c := &http.Cookie{Name: "magpie_web_3430", Value: k}
	if err != nil || k == "" || c.Valid() != nil {
		return nil, errors.New("Magpie WebKey unavailable")
	}
	r.AddCookie(c)
	return t.next.RoundTrip(r)
}

func migratedProxy(kind string, m Mount, tr http.RoundTripper, core bool) http.Handler {
	pageHost := serveLoopback(m.Local)
	dest := &url.URL{Scheme: "http", Host: pageHost}
	if core {
		dest.Host = serveLoopback(9099)
	}
	// Cookies are scoped to host, not port. Preserve existing Harbor sessions
	// while keeping each service's credentials out of every other upstream.
	prefix := "harbor" + strconv.Itoa(m.Remote) + "_"
	return &httputil.ReverseProxy{
		Transport: tr,
		Rewrite: func(p *httputil.ProxyRequest) {
			if core {
				p.Out.URL.Path = strings.TrimPrefix(p.Out.URL.Path, "/mihomo")
				p.Out.URL.RawPath = strings.TrimPrefix(p.Out.URL.RawPath, "/mihomo")
			}
			p.SetURL(dest)
			p.Out.Host = dest.Host
			h := p.Out.Header
			for name := range h {
				lower := strings.ToLower(name)
				if strings.HasPrefix(lower, "tailscale-") || strings.HasPrefix(lower, "x-orbit") ||
					strings.HasPrefix(lower, "x-forwarded-") || strings.HasPrefix(lower, "proxy-") ||
					strings.HasPrefix(lower, "x-original-") || strings.HasPrefix(lower, "x-rewrite-") ||
					lower == "forwarded" || lower == "x-real-ip" {
					delete(h, name)
				}
			}
			if core || p.In.Header.Get("Origin") != "" {
				h.Set("Origin", "http://"+pageHost)
			}
			if h.Get("Referer") != "" {
				h.Set("Referer", "http://"+pageHost+"/")
			}
			h.Del("Cookie")
			if kind != "magpie" {
				for _, c := range p.In.Cookies() {
					if strings.HasPrefix(c.Name, prefix) && len(c.Name) > len(prefix) {
						c.Name = strings.TrimPrefix(c.Name, prefix)
						p.Out.AddCookie(c)
					}
				}
			}
			if kind == "paseo" && p.In.Method == "GET" && h.Get("Upgrade") == "" {
				h.Set("Accept-Encoding", "identity")
			}
		},
		ModifyResponse: func(res *http.Response) error {
			h := res.Header
			h.Del("Alt-Svc")
			h.Del("Clear-Site-Data")
			h.Set("Referrer-Policy", "no-referrer")
			if h.Get("X-Frame-Options") == "" {
				h.Set("X-Frame-Options", "SAMEORIGIN")
			}
			if core {
				for name := range h {
					if strings.HasPrefix(strings.ToLower(name), "access-control-") {
						delete(h, name)
					}
				}
				h.Set("Cache-Control", "no-store")
			}
			cookies := h.Values("Set-Cookie")
			h.Del("Set-Cookie")
			if kind != "magpie" {
				for _, value := range cookies {
					c, err := http.ParseSetCookie(value)
					if err == nil {
						c.Name, c.Domain, c.Secure = prefix+c.Name, "", true
						h.Add("Set-Cookie", c.String())
					}
				}
			}
			if u, err := res.Location(); err == nil && u.User == nil && (u.Scheme == "http" || u.Scheme == "https") {
				switch strings.ToLower(strings.TrimSuffix(u.Hostname(), ".")) {
				case "127.0.0.1", "localhost", "::1":
					port := redirectPort(u)
					if port == m.Local || core && port == 9099 {
						u.Scheme, u.Host = "https", m.authority()
						if port == 9099 {
							u.Path = "/mihomo" + u.Path
							if u.RawPath != "" {
								u.RawPath = "/mihomo" + u.RawPath
							}
						}
						h.Set("Location", u.String())
					}
				}
			}
			if kind == "paseo" && res.StatusCode == http.StatusOK && res.Request != nil && res.Request.Method == "GET" &&
				strings.EqualFold(strings.TrimSpace(strings.SplitN(h.Get("Content-Type"), ";", 2)[0]), "text/html") &&
				(h.Get("Content-Encoding") == "" || h.Get("Content-Encoding") == "identity") && h.Get("Content-Disposition") == "" {
				return rewritePaseoBootstrap(res, m.authority())
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, "Local service unavailable", http.StatusBadGateway)
		},
	}
}

var paseoAssignment = regexp.MustCompile(`window\.__PASEO_INITIAL_DAEMON_CONNECTION__\s*=\s*`)

// Only the small HTML bootstrap is rewritten. API responses, downloads,
// event streams and WebSockets go through the normal streaming proxy.
func rewritePaseoBootstrap(res *http.Response, authority string) error {
	const limit = 3 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(body) > limit {
		return errors.New("invalid Paseo bootstrap")
	}
	if pos := paseoAssignment.FindIndex(body); pos != nil {
		start := pos[1]
		decoder := json.NewDecoder(bytes.NewReader(body[start:]))
		var previous map[string]json.RawMessage
		if err := decoder.Decode(&previous); err != nil {
			return errors.New("invalid Paseo connection settings")
		}
		connection, _ := json.Marshal(map[string]any{"listen": authority, "useTls": true, "label": strings.SplitN(authority, ".", 2)[0]})
		body = bytes.Join([][]byte{body[:start], connection, body[start+int(decoder.InputOffset()):]}, nil)
		res.Header.Set("Cache-Control", "no-store")
		for _, name := range []string{"ETag", "Last-Modified", "Content-MD5", "Digest"} {
			res.Header.Del(name)
		}
	}
	res.Body.Close()
	res.Body = io.NopCloser(bytes.NewReader(body))
	res.ContentLength = int64(len(body))
	res.Header.Set("Content-Length", strconv.Itoa(len(body)))
	return nil
}
