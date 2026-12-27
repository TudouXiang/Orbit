package orbit

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

type migratedRoundTrip func(*http.Request) (*http.Response, error)

func (f migratedRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func migratedReply(r *http.Request, body string) *http.Response {
	return &http.Response{Request: r, StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}
}

func migratedRequest(m Mount, path string) *http.Request {
	r := httptest.NewRequest("GET", path, nil)
	r.Host = m.authority()
	r.Header.Set("Origin", "https://"+r.Host)
	return r
}

func TestMigratedMagpieKeyRotation(t *testing.T) {
	m := Mount{DNS: "node.example.ts.net", Local: 3430, Remote: 8443}
	key := "temporary-test-value"
	calls := 0
	downstream := migratedRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Host != "127.0.0.1:3430" || r.URL.String() != "http://127.0.0.1:3430/web?q=ok" || r.Header.Get("Origin") != "http://127.0.0.1:3430" {
			t.Fatal("wrong upstream or origin")
		}
		for _, name := range []string{"Tailscale-User-Login", "X-Forwarded-Host", "X-Real-Ip", "Forwarded", "X-Orbit-Session", "X-Original-URL"} {
			if r.Header.Get(name) != "" {
				t.Errorf("upstream received %s", name)
			}
		}
		if r.Header.Get("Cookie") != "magpie_web_3430="+key {
			t.Fatal("wrong key or leaked another cookie")
		}
		res := migratedReply(r, "")
		res.StatusCode = http.StatusFound
		res.Header.Set("Location", "http://localhost:3430/next?q=1#here")
		res.Header.Set("Set-Cookie", "magpie_web_3430="+key)
		return res, nil
	})
	handler := migratedHandler("magpie", m, downstream, func() (string, error) { return key, nil })
	for _, k := range []string{"temporary-test-value", "rotated-test-value", "bad;cookie", ""} {
		key = k
		r := migratedRequest(m, "/web?q=ok")
		r.Header.Set("Cookie", "orbit=test; magpie_web_3430=forged; harbor8443_keep=wrong")
		for _, name := range []string{"Tailscale-User-Login", "X-Forwarded-Host", "X-Real-Ip", "Forwarded", "X-Orbit-Session", "X-Original-URL"} {
			r.Header.Set(name, "test")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if k == "" || strings.Contains(k, ";") {
			if w.Code != 502 {
				t.Fatalf("invalid key accepted: %d", w.Code)
			}
			continue
		}
		if w.Code != 302 || w.Header().Get("Location") != "https://"+m.authority()+"/next?q=1#here" ||
			len(w.Header().Values("Set-Cookie")) > 0 || strings.Contains(w.Body.String(), k) {
			t.Fatal("bad redirect or exposed key")
		}
	}
	if calls != 2 {
		t.Fatal("invalid key reached upstream")
	}
}

func TestMigratedRejectsWrongTarget(t *testing.T) {
	m := Mount{DNS: "node.example.ts.net", Local: 3430, Remote: 8443}
	fail := func() (string, error) { t.Fatal("WebKey must not be read"); return "", nil }
	tr := migratedRoundTrip(func(*http.Request) (*http.Response, error) {
		t.Fatal("unexpected request to upstream")
		return nil, nil
	})
	for _, kind := range []string{"other", "metacubexd", "paseo"} {
		w := httptest.NewRecorder()
		migratedHandler(kind, m, tr, fail).ServeHTTP(w, migratedRequest(m, "/"))
		if w.Code != 404 {
			t.Fatalf("%s got %d", kind, w.Code)
		}
	}
	if _, err := (magpieTransport{tr, fail}).RoundTrip(httptest.NewRequest("GET", "http://127.0.0.1:9099/", nil)); err == nil {
		t.Fatal("accepted another destination")
	}
	for _, path := range []string{"//other/", "http://other/url", "/test%5cother", "/ws"} {
		r := migratedRequest(m, path)
		if path == "/ws" {
			r.Header.Set("Upgrade", "websocket")
			r.Header.Set("Origin", "https://other")
		}
		w := httptest.NewRecorder()
		migratedHandler("magpie", m, tr, fail).ServeHTTP(w, r)
		if w.Code != 400 && w.Code != 403 {
			t.Fatalf("accepted %s", path)
		}
	}
	w := httptest.NewRecorder()
	migratedHandler("magpie", m, tr, func() (string, error) { return "", errors.New("sensitive detail") }).ServeHTTP(w, migratedRequest(m, "/"))
	if w.Code != 502 || strings.Contains(w.Body.String(), "sensitive") {
		t.Fatal("key error mishandled")
	}
}

func TestMigratedPaseoBootstrapAndCookieScope(t *testing.T) {
	m := Mount{DNS: "node.example.ts.net", Local: 6767, Remote: 8444}
	tr := migratedRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Cookie") != "sid=owned" || r.Header.Get("Accept-Encoding") != "identity" || r.Host != "127.0.0.1:6767" {
			t.Fatal("Paseo request mismatch")
		}
		res := migratedReply(r, "<script>window.__PASEO_INITIAL_DAEMON_CONNECTION__ = {\"listen\":\"localhost:6767\",\"nested\":{\"other\":true}};done()</script>")
		res.Header.Set("ETag", "stale")
		res.Header.Set("Content-Type", "text/html; charset=utf-8")
		res.Header.Add("Set-Cookie", "sid=new; Domain=127.0.0.1; Path=/; HttpOnly; SameSite=Strict")
		return res, nil
	})
	r := migratedRequest(m, "/")
	r.Header.Set("Cookie", "orbit=wrong; harbor8444_sid=owned; harbor8447_token=wrong")
	w := httptest.NewRecorder()
	migratedHandler("paseo", m, tr, nil).ServeHTTP(w, r)
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "\"listen\":\""+m.authority()+"\"") || !strings.Contains(body, "\"useTls\":true") || !strings.Contains(body, "\"label\":\"node\"") ||
		!strings.HasSuffix(body, ";done()</script>") || strings.Contains(body, "localhost") || w.Header().Get("ETag") != "" ||
		w.Header().Get("Content-Length") != strconv.Itoa(len(body)) || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("bad bootstrap: %s", body)
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "harbor8444_sid" || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].Domain != "" ||
		cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatal("unscoped response cookie")
	}
}

func TestMigratedMetaController(t *testing.T) {
	m := Mount{DNS: "node.example.ts.net", Local: 9098, Remote: 8447}
	tr := migratedRoundTrip(func(r *http.Request) (*http.Response, error) {
		res := migratedReply(r, "")
		if r.URL.Path == "/" {
			if r.Host != "127.0.0.1:9098" {
				t.Fatal("wrong dashboard")
			}
			return res, nil
		}
		if r.Host != "127.0.0.1:9099" || r.URL.RequestURI() != "/proxies/a%2Fb?q=1" || r.Header.Get("Origin") != "http://127.0.0.1:9098" ||
			r.Header.Get("Authorization") != "Bearer test" {
			t.Fatalf("bad controller request: %s", r.URL)
		}
		res.StatusCode = 307
		res.Header.Set("Location", "/proxies/a%2Fb?updated=1")
		res.Header.Set("Access-Control-Allow-Origin", "*")
		return res, nil
	})
	handler := migratedHandler("metacubexd", m, tr, nil)
	for _, path := range []string{"/", "/config.js", "/mihomo/proxies/a%2Fb?q=1", "/mihomo//other", "/mihomo%2Fother"} {
		r := migratedRequest(m, path)
		r.Header.Del("Origin")
		r.Header.Set("Authorization", "Bearer test")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		switch path {
		case "/":
			if w.Code != 200 {
				t.Fatal("dashboard failed")
			}
		case "/config.js":
			if w.Code != 200 || !strings.Contains(w.Body.String(), "defaultBackendURL:location.origin+'/mihomo'") {
				t.Fatal("wrong config")
			}
		case "/mihomo/proxies/a%2Fb?q=1":
			if w.Code != 307 || w.Header().Get("Location") != "https://"+m.authority()+"/mihomo/proxies/a%2Fb?updated=1" ||
				w.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatal("wrong controller headers")
			}
		default:
			if w.Code != 400 {
				t.Fatalf("bad path accepted %s", path)
			}
		}
	}
}

// Exercise both directions of a real upgrade and flushing an unfinished event
// stream. The transport dials only this test server, never the local services.
func TestMigratedStreams(t *testing.T) {
	for _, kind := range []string{"magpie", "paseo", "metacubexd"} {
		t.Run(kind, func(t *testing.T) {
			m := Mount{DNS: "node.example.ts.net", Local: map[string]int{"magpie": 3430, "paseo": 6767, "metacubexd": 9098}[kind], Remote: 8443}
			port, path := m.Local, "/socket"
			if kind == "metacubexd" {
				port, path = 9099, "/mihomo/socket"
			}
			finish := make(chan struct{})
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/socket" || r.Host != serveLoopback(port) || r.Header.Get("Origin") != "http://"+serveLoopback(m.Local) ||
					(kind == "magpie" && r.Header.Get("Cookie") != "magpie_web_3430=test") {
					http.Error(w, "wrong target", 400)
					return
				}
				if r.Header.Get("Upgrade") == "" {
					w.Header().Set("Content-Type", "text/event-stream")
					fmt.Fprint(w, "data: test\n\n")
					w.(http.Flusher).Flush()
					select {
					case <-finish:
					case <-r.Context().Done():
					}
					return
				}
				conn, rw, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(5 * time.Second))
				fmt.Fprint(rw, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
				rw.Flush()
				if line, err := rw.ReadString('\n'); err == nil {
					fmt.Fprint(conn, line)
				}
			}))
			defer backend.Close()
			tr := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if addr != serveLoopback(port) {
					return nil, errors.New("wrong target")
				}
				return (&net.Dialer{}).DialContext(ctx, "tcp", backend.Listener.Addr().String())
			}}
			defer tr.CloseIdleConnections()
			front := httptest.NewServer(migratedHandler(kind, m, tr, func() (string, error) { return "test", nil }))
			defer front.Close()
			defer close(finish)
			client := front.Client()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			for _, upgrade := range []bool{false, true} {
				req, _ := http.NewRequestWithContext(ctx, "GET", front.URL+path, nil)
				req.Host = m.authority()
				req.Header.Set("Origin", "https://"+m.authority())
				if upgrade {
					req.Header.Set("Connection", "Upgrade")
					req.Header.Set("Upgrade", "websocket")
				}
				res, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				defer res.Body.Close()
				expected := "data: test\n"
				if upgrade {
					socket, ok := res.Body.(io.Writer)
					if res.StatusCode != 101 || !ok {
						t.Fatalf("upgrade failed: %d", res.StatusCode)
					}
					expected = "ping\n"
					if _, err := io.WriteString(socket, expected); err != nil {
						t.Fatal(err)
					}
				}
				if line, err := bufio.NewReader(res.Body).ReadString('\n'); err != nil || line != expected {
					t.Fatalf("stream: %q %v", line, err)
				}
			}
		})
	}
}
