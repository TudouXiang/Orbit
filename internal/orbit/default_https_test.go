package orbit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

const (
	defaultDNS   = "orbit.test.ts.net"
	originalHost = defaultDNS + ":9780"
	testOwner    = "owner@example.org"
)

func defaultHTTPSRequest(h http.Handler, host, path string, change func(*http.Request)) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	if path == "/api/action" {
		r = httptest.NewRequest("POST", path, strings.NewReader(`{"action":"save","service":{"name":"Demo","port":3101,"remote":3101,"protocol":"http"}}`))
		r.Header.Set("Origin", "https://"+host)
	}
	r = r.WithContext(context.WithValue(r.Context(), servePeerKey{}, func() bool { return true }))
	r.Host, r.RemoteAddr = host, "127.0.0.1:50120"
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("X-Forwarded-Host", host)
	r.Header.Set("Tailscale-User-Login", testOwner)
	if strings.HasPrefix(path, "/api/") {
		r.Header.Set("X-Orbit", "1")
	}
	if change != nil {
		change(r)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestDefaultHTTPSOwner(t *testing.T) {
	for _, gateway := range []bool{false, true} {
		s := Server{port: 9780, file: filepath.Join(fixtureDir(t), "services.json"), config: Config{Gateway: gateway}}
		if err := storePrivate(s.file+".owner", map[string]any{"host": originalHost, "account": accountID(testOwner), "defaultHTTPS": true}); err != nil {
			t.Fatal(err)
		}
		h := s.handler()
		for _, host := range []string{defaultDNS, originalHost} {
			for _, path := range []string{"/", "/app.js", "/api/operator"} {
				w := defaultHTTPSRequest(h, host, path, nil)
				if w.Code != 200 || w.Header().Get("X-Orbit-Owner") != "1" || w.Header().Get("Location") != "" {
					t.Fatalf("gateway=%t %s%s: status %d, headers %v", gateway, host, path, w.Code, w.Header())
				}
				if path == "/api/operator" && !strings.Contains(w.Body.String(), `"allowed":true`) {
					t.Fatalf("operator denied on %s", host)
				}
			}
		}
		for _, tc := range []struct {
			host   string
			change func(*http.Request)
		}{
			{"other.test.ts.net", nil},
			{defaultDNS + ":9999", nil},
			{defaultDNS, func(r *http.Request) { r.Header.Set("X-Forwarded-Host", originalHost) }},
			{originalHost, func(r *http.Request) { r.Header.Set("X-Forwarded-Host", defaultDNS) }},
			{defaultDNS, func(r *http.Request) { r.Header.Set("Origin", "https://"+originalHost) }},
			{originalHost, func(r *http.Request) { r.Header.Set("Origin", "https://"+defaultDNS) }},
			{defaultDNS, func(r *http.Request) { r.Header.Del("Origin") }},
			{defaultDNS, func(r *http.Request) { r.Header.Set("Tailscale-User-Login", "stranger@example.org") }},
			{defaultDNS, func(r *http.Request) { r.Header.Set("Tailscale-Funnel-Request", "true") }},
			{defaultDNS, func(r *http.Request) { *r = *r.WithContext(context.Background()) }},
		} {
			if w := defaultHTTPSRequest(h, tc.host, "/api/action", tc.change); w.Code != 403 || len(s.currentConfig().Services) != 0 {
				t.Fatalf("untrusted write on %s, status %d", tc.host, w.Code)
			}
		}
		if w := defaultHTTPSRequest(h, defaultDNS, "/api/action", nil); w.Code != 200 || len(s.currentConfig().Services) != 1 {
			t.Fatal("same-origin write failed", w.Code, w.Body.String())
		}
		if gateway {
			for path, port := range map[string]string{"/magpie/?k=discard": "8443", "/paseo": "8444", "/clash/": "8447"} {
				w := defaultHTTPSRequest(h, defaultDNS, path, nil)
				if w.Code != 302 || w.Header().Get("Location") != "https://"+defaultDNS+":"+port+"/" {
					t.Fatal(path, w.Code, w.Header().Get("Location"))
				}
			}
		}
	}
}

func TestDefaultHTTPSRequiresOwnerOptIn(t *testing.T) {
	for _, tc := range []struct {
		suffix, host   string
		optIn, gateway bool
		want           int
	}{
		{".owner", originalHost, false, false, 403},
		{".owner", originalHost, false, true, 302},
		{".preview", originalHost, true, true, 403},
		{".owner", defaultDNS + ":9999", true, false, 403},
	} {
		s := Server{port: 9780, file: filepath.Join(fixtureDir(t), "services.json"), config: Config{Gateway: tc.gateway}}
		binding := map[string]any{"host": tc.host, "account": accountID(testOwner)}
		if tc.optIn {
			binding["defaultHTTPS"] = true
		}
		if err := storePrivate(s.file+tc.suffix, binding); err != nil {
			t.Fatal(err)
		}
		h := s.handler()
		w := defaultHTTPSRequest(h, defaultDNS, "/", nil)
		if w.Code != tc.want || tc.want == 302 && w.Header().Get("Location") != "https://"+originalHost+"/" {
			t.Fatalf("%+v: status %d, headers %v", tc, w.Code, w.Header())
		}
		if w := defaultHTTPSRequest(h, defaultDNS, "/api/operator", nil); w.Code == 200 || w.Header().Get("X-Orbit-Owner") != "" {
			t.Fatalf("%+v: exposed management API", tc)
		}
	}
}
