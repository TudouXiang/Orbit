package orbit

import (
	"context"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestExternalCheckIsReadOnly(t *testing.T) {
	route := Route{Remote: 8443, Local: 7777, URL: "https://example.com:8443"}
	node := Tail{Online: true, IP: "100.64.1.10", DNS: "example.com", Routes: []Route{route}}
	if _, ok := externalProbeRoute(node, 7778, 8443); ok {
		t.Fatal("changed target accepted")
	}
	if _, ok := externalProbeRoute(node, 7777, 8444); ok {
		t.Fatal("unassigned port")
	}
	if _, ok := externalProbeRoute(node, 7777, 8443); !ok {
		t.Fatal("verified root rejected")
	}
	if (Mount{DNS: node.DNS, Local: 7777, Remote: 8443}).matches(route) {
		t.Fatal("complex rule became removable")
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "example.com:8443" || r.RequestURI != "/" || r.Method != "GET" {
			t.Error("wrong destination")
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, "{\"up\":true}")
	}))
	defer srv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	calls := 0
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if network != "tcp" || addr != "100.64.1.10:8443" {
			t.Error("not pinned")
		}
		calls++
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	if got := probeWith(node, route, dial, roots); got.State != "ok" || !strings.Contains(got.Message, "JSON") {
		t.Fatal(got)
	}
	if got := probeWithPath(node, route, "/wrong", dial, roots); got.State != "error" {
		t.Fatal(got)
	}
	route.URL = "https://other.example/"
	if got := probeWith(node, route, dial, roots); got.State != "error" || calls != 1 {
		t.Fatal("unverified path or target was used")
	}
}

func TestShareProbeInput(t *testing.T) {
	s := &Server{}
	for _, q := range []string{"port=0", "port=11&port=12", "port=1&remote=0", "port=11&remote=80&remote=77", "port=80&remote=-1"} {
		w := httptest.NewRecorder()
		s.checkShare(w, httptest.NewRequest("GET", "/api/probe?"+q, nil))
		if w.Code != 400 {
			t.Error(q, w.Code)
		}
	}
	cfg := Config{Services: []Service{{Port: 1001, Protocol: "http", Path: "/ui"}, {Port: 1002, Protocol: "tcp"}}}
	if sharePath(cfg, 1001) != "/ui" || sharePath(cfg, 1002) != "" || sharePath(cfg, 9999) != "" {
		t.Error("service path")
	}
	for _, c := range []struct{ body, kind, want string }{
		{"", "text/html", "partial"}, {"  ", "application/json", "partial"},
		{"{\"list\":\"" + strings.Repeat("a", 16000) + "\"}", "application/json", "ok"}, {"{broken", "application/json", "error"}, {"{\"up\":true}", "application/json", "ok"},
		{strings.Repeat("[", probeJSONLimit+1), "application/json", "partial"},
		{"<html>ok</html>", "text/html", "ok"},
	} {
		if got := probePayload(200, strings.NewReader(c.body), c.kind); got.State != c.want {
			t.Error(c.kind, got)
		}
	}
}

func TestShareHostCheckUsesServicePath(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/svc" && r.URL.RawQuery == "" {
			io.WriteString(w, "{\"error\":\"Invalid Host header\"}")
			return
		}
		io.WriteString(w, "welcome")
	}))
	defer app.Close()
	u, _ := url.Parse(app.URL)
	port, _ := strconv.Atoi(u.Port())
	m := Mount{Local: port, Remote: 9876, DNS: "example.com"}
	if rejectsHost(m) || !rejectsHostAt(m, "/svc?private=a#fragment") || rejectsHostAt(m, "//other") {
		t.Fatal("invalid repair decision")
	}
}

func TestShareGatewayAuth(t *testing.T) {
	for code, text := range map[int]string{401: "send a magpie gateway key as Authorization: Bearer PRIVATE", 403: "proxy or tunnel: magpie needs gateway key PRIVATE"} {
		got := probeResponse(code, strings.NewReader(text))
		if got.State != "auth" || !strings.Contains(got.Message, "Magpie") || strings.Contains(got.Message, "PRIVATE") {
			t.Fatal(got)
		}
	}
}
