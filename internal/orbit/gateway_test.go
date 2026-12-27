package orbit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestBoardMagpieWeb(t *testing.T) {
	s := &Server{port: 9780, file: filepath.Join(fixtureDir(t), "services.json")}
	a := tailAccess{Host: originalHost, Account: accountID(testOwner), owner: true, DefaultHTTPS: true}
	if s.webGateways(a) != nil {
		t.Fatal("implicit gateway")
	}
	a.MagpieWeb, a.owner = true, false
	if s.webGateways(a) != nil {
		t.Fatal("preview must not receive a gateway")
	}
	a.owner = true
	gateways := s.webGateways(a)
	if len(gateways) != 1 || gateways[defaultDNS+":3430"] == nil {
		t.Fatal("board entry outside dedicated port")
	}
	if err := storePrivate(s.file+".owner", a); err != nil {
		t.Fatal(err)
	}
	h := s.handler()
	short := defaultHTTPSRequest(h, defaultDNS, "/magpie/?k=discard", nil)
	if short.Code != 302 || short.Header().Get("Location") != "https://"+defaultDNS+":3430/" {
		t.Fatal("missing Magpie shortcut")
	}
	for _, host := range []string{defaultDNS, defaultDNS + ":3430"} {
		for _, reject := range []func(*http.Request){
			func(r *http.Request) { r.Header.Set("Tailscale-User-Login", "another@example.org") },
			func(r *http.Request) { r.Header.Set("Tailscale-Funnel-Request", "true") },
			func(r *http.Request) { r.Header.Set("X-Forwarded-Host", originalHost) },
			func(r *http.Request) { r.Header.Set("Origin", "https://"+originalHost) },
			func(r *http.Request) { *r = *r.WithContext(context.Background()) },
		} {
			if w := defaultHTTPSRequest(h, host, "/magpie", reject); w.Code != 403 {
				t.Fatalf("accepted unauthorized request on %s", host)
			}
		}
	}
	ts := Tail{DNS: defaultDNS, login: testOwner, Routes: []Route{
		{Local: 9780, Remote: 3430, Simple: true}, {Local: 9780, Remote: 8443, Simple: true},
		{Local: 9780, Remote: 443, Simple: true}, {Local: 3430, Remote: 3430, Simple: true},
	}}
	s.markGateways(&ts, a)
	if !ts.Routes[0].Gateway || ts.Routes[0].Local != 3430 {
		t.Fatal("Magpie entry not linked to service")
	}
	for _, route := range ts.Routes[1:] {
		if route.Gateway {
			t.Fatal("adopted unrelated entry")
		}
	}
}

func TestLegacyAccess(t *testing.T) {
	s := &Server{port: 9780, config: Config{Gateway: true}}
	a := tailAccess{Host: "test.ts.net:9780", Account: accountID("owner"), owner: true}
	paths := s.webGateways(a)
	if len(paths) != 4 {
		t.Fatal("expected exactly four host routes")
	}
	for _, tt := range []struct {
		path, user string
		via        bool
		status     int
		location   string
	}{
		{"/", "owner", true, 302, "https://test.ts.net:9780/"},
		{"/magpie/?k=discard", "owner", true, 302, "https://test.ts.net:8443/"},
		{"/paseo", "owner", true, 302, "https://test.ts.net:8444/"},
		{"/clash", "owner", true, 302, "https://test.ts.net:8447/"},
		{"/api/state", "owner", true, 404, ""},
		{"/", "owner", false, 403, ""},
		{"/", "other", true, 403, ""},
		{"/", "", true, 403, ""},
	} {
		r := httptest.NewRequest("GET", tt.path, nil)
		r.RemoteAddr = "127.0.0.1:12345"
		r.Host = "test.ts.net"
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("X-Forwarded-Host", r.Host)
		r.Header.Set("Tailscale-User-Login", tt.user)
		r = r.WithContext(context.WithValue(r.Context(), servePeerKey{}, func() bool { return tt.via }))
		w := httptest.NewRecorder()
		paths[r.Host].ServeHTTP(w, r)
		if w.Code != tt.status || w.Header().Get("Location") != tt.location {
			t.Fatal(tt.path, w.Code, w.Header().Get("Location"))
		}
	}
	for host, h := range paths {
		r := httptest.NewRequest("GET", "/", nil)
		r.Host = host
		r.RemoteAddr = "127.0.0.1:3030"
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("X-Forwarded-Host", host)
		r.Header.Set("Tailscale-User-Login", "owner")
		r.Header.Set("Tailscale-Funnel-Request", "true")
		r = r.WithContext(context.WithValue(r.Context(), servePeerKey{}, func() bool { return true }))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal(host)
		}
	}
	a.owner = false
	if s.webGateways(a) != nil {
		t.Fatal("preview must not serve legacy apps")
	}
	a.owner = true
	s.config.Gateway = false
	if s.webGateways(a) != nil {
		t.Fatal("implicit gateway")
	}
}
func TestGatewayMark(t *testing.T) {
	s := &Server{port: 9780, config: Config{Gateway: true}}
	a := tailAccess{Host: "test.ts.net:9780", Account: accountID("owner"), owner: true}
	ts := Tail{DNS: "test.ts.net", login: "owner", Routes: []Route{
		{Local: 9780, Remote: 8443, Simple: true}, {Local: 9780, Remote: 8445, Simple: true}, {Local: 6767, Remote: 6767, Simple: true}, {Local: 9780, Remote: 8444, Simple: true}, {Local: 9780, Remote: 8447, Simple: false},
	}}
	s.markGateways(&ts, a)
	for i, want := range []int{3430, 9780, 6767, 6767, 9780} {
		if ts.Routes[i].Local != want || ts.Routes[i].Gateway != (i == 0 || i == 3) {
			t.Fatal(i)
		}
	}
}
func TestMagpieSettingsGate(t *testing.T) {
	s := &Server{port: 9780, operator: "local"}
	for _, path := range []string{"settings/magpie", "settings/gateway"} {
		r := httptest.NewRequest(http.MethodPost, "/api/"+path, strings.NewReader(`{"key":"never-in-errors"}`))
		r.Host = "127.0.0.1:9780"
		r.Header.Set("X-Orbit", "1")
		w := httptest.NewRecorder()
		s.handler().ServeHTTP(w, r)
		if w.Code != 403 || strings.Contains(w.Body.String(), "never-in-errors") {
			t.Fatal(path, w.Code)
		}
	}
}
