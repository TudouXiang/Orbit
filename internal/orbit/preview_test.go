package orbit

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPrivatePreview(t *testing.T) {
	s := Server{port: 9780, file: filepath.Join(fixtureDir(t), "services.json"), operator: "test-operator"}
	const host = "fixture.example.ts.net:9780"
	const login = "demo@example.org"
	call := func(h http.Handler, path string, mutate func(*http.Request)) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.Host = host
		r.RemoteAddr = "127.0.0.1:50201"
		for k, v := range map[string]string{"X-Forwarded-Host": host, "X-Forwarded-Proto": "https", "Tailscale-User-Login": login, "X-Orbit": "1", "X-Orbit-Key": s.operator} {
			r.Header.Set(k, v)
		}
		if mutate != nil {
			mutate(r)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if call(s.handler(), "/", nil).Code != 403 {
		t.Fatal("enabled by default")
	}
	if err := storePrivate(s.file+".preview", tailAccess{Host: host, Account: accountID(login)}); err != nil {
		t.Fatal(err)
	}
	h := s.handler()
	if call(h, "/", nil).Code != 200 {
		t.Fatal("cannot open home")
	}
	for _, change := range []func(*http.Request){
		func(r *http.Request) { r.Host = "localhost:9780" },
		func(r *http.Request) { r.Host = "another.example.ts.net:9780" },
		func(r *http.Request) { r.RemoteAddr = "192.168.0.4:80" },
		func(r *http.Request) { r.Header.Set("Origin", "https://untrusted.example") },
		func(r *http.Request) { r.Header.Set("Tailscale-User-Login", "other@example.org") },
		func(r *http.Request) { r.Header.Del("Tailscale-User-Login") },
		func(r *http.Request) { r.Header.Add("Tailscale-User-Login", login) },
		func(r *http.Request) { r.Header.Set("Tailscale-Funnel-Request", "1") },
		func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "http") },
		func(r *http.Request) { r.Method = "POST" },
	} {
		if call(h, "/api/apps", change).Code != 403 {
			t.Fatal("untrusted request")
		}
	}
	for _, path := range []string{"/api/operator", "/api/program", "/api/action", "/api/probe", "/api/logs", "/api/ready", "/api/health/host", "/api/units", "/api/fleet/serve"} {
		if call(h, path, nil).Code != 403 {
			t.Fatal("exposed private endpoint", path)
		}
	}
	raw := []byte(`{"host":"demo","config":{"services":[{"port":1234,"path":"/secret","managed":"secret"}],"events":[{"text":"secret"}]},"processes":{"1234":{"state":"running","error":"secret"}},"ports":[{"port":1234,"process":"secret"},{"port":4321,"process":"secret"}]}`)
	s.states.body = newSnapshot(raw)
	s.states.expires = time.Now().Add(time.Minute)
	w := call(h, "/api/state?fresh=1", nil)
	var v previewState
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || !v.Preview || v.Host != "demo" || strings.Contains(w.Body.String(), "secret") || len(v.Ports) != 1 {
		t.Fatal(w.Body.String())
	}
	if call(h, "/api/apps", nil).Code != 200 || call(h, "/api/fleet", nil).Body.String() != "{\"locked\":true}\n" {
		t.Fatal("read-only access")
	}
	if w := call(h, "/api/operator", func(r *http.Request) { r.Host = "127.0.0.1:9780"; r.Header = http.Header{"X-Orbit": {"1"}} }); w.Code != 200 {
		t.Fatal("local access broken")
	}
}
