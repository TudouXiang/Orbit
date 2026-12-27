package orbit

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

type bridgeLocation string

func (location bridgeLocation) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 302, Request: req, Header: http.Header{"Location": {string(location)}}, Body: http.NoBody}, nil
}

func TestGuardedRedirects(t *testing.T) {
	m := Mount{Local: 8080, Remote: 8443, DNS: "unit.example.ts.net", Account: accountID("owner@example.test")}
	for _, tc := range []struct{ target, want string }{
		{"http://localhost:8080/login?q=one#tab", "https://unit.example.ts.net:8443/login?q=one#tab"},
		{"http://[::1]:8080/start", "https://unit.example.ts.net:8443/start"},
		{"//127.0.0.1:8080/login", "https://unit.example.ts.net:8443/login"},
		{"/next", "https://unit.example.ts.net:8443/next"},
		{"http://localhost:8081/login", "http://localhost:8081/login"},
		{"http://remote.example:8080/login", "http://remote.example:8080/login"},
		{"https://user@localhost:8080/login", "https://user@localhost:8080/login"},
	} {
		h := guardedHandler(m, bridgeLocation(tc.target))
		req := httptest.NewRequest("GET", "/", nil)
		req.Host = m.authority()
		req.Header.Set("Tailscale-User-Login", "owner@example.test")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 302 || w.Header().Get("Location") != tc.want {
			t.Errorf("got %d %s, want %s", w.Code, w.Header().Get("Location"), tc.want)
		}
	}
}

func TestBridgeIsolation(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Host, "127.0.0.1:") {
			http.Error(w, "Invalid Host header", 403)
			return
		}
		if r.Header.Get("Tailscale-User-Login") != "" || r.Header.Get("X-Orbit") != "" || r.Header.Get("Origin") != "http://"+r.Host {
			http.Error(w, "headers", 400)
			return
		}
		io.WriteString(w, r.URL.RequestURI())
	}))
	defer app.Close()
	port, _ := strconv.Atoi(strings.Split(app.URL, ":")[2])
	m := Mount{DNS: "owner.example.ts.net", Local: port, Remote: 6767, Account: accountID("owner@example.test")}
	if !rejectsHost(m) {
		t.Fatal("missing rejection")
	}
	s := Server{port: 9780}
	if err := s.openBridge(&m); err != nil {
		t.Fatal(err)
	}
	defer s.closeBridges()
	for _, c := range []struct {
		host, login, origin string
		code                int
	}{
		{m.authority(), "owner@example.test", "https://" + m.authority(), 200},
		{m.authority(), "", "", 403},
		{m.authority(), "other@example.test", "", 403},
		{m.authority(), "owner@example.test", "https://different.invalid", 403},
		{"127.0.0.1:9780", "owner@example.test", "", 403},
	} {
		req, _ := http.NewRequest("GET", "http://"+serveLoopback(m.Guard)+"/path?q=1", nil)
		req.Host = c.host
		req.Header.Set("X-Orbit", "1")
		if c.origin != "" {
			req.Header.Set("Origin", c.origin)
		}
		if c.login != "" {
			req.Header.Set("Tailscale-User-Login", c.login)
		}
		res, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != c.code || c.code == 200 && string(b) != "/path?q=1" {
			t.Fatal(res.StatusCode, string(b))
		}
	}
	if m.matches(Route{Local: m.Local, Remote: m.Remote, Simple: true}) || !m.matches(Route{Local: m.Guard, Remote: m.Remote, Simple: true}) {
		t.Fatal("wrong ownership")
	}
	s.retireBridges(Config{})
	if len(s.guards) != 0 {
		t.Fatal("guard not retired")
	}
}

func TestBridgeDeadline(t *testing.T) {
	s := Server{port: 9780}
	m := Mount{Local: 3456, Remote: 8443, DNS: "test.ts.net", Account: accountID("user"), Expires: time.Now().Unix() - 1}
	if err := s.openBridge(&m); err != nil {
		t.Fatal(err)
	}
	defer s.closeBridges()
	for _, code := range []int{410, 403, 410} {
		res, err := http.Get("http://" + serveLoopback(m.Guard))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != code {
			t.Fatalf("got %d, want %d", res.StatusCode, code)
		}
		if code == 410 {
			m.Expires = 0
		} else {
			m.Expires = time.Now().Unix() - 1
		}
		s.retireBridges(Config{Mounts: []Mount{m}})
	}
}
