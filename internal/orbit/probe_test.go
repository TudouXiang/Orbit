package orbit

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestProbeRequiresVerifiedRoute(t *testing.T) {
	node := Tail{Online: true, DNS: "example.com", IP: "100.64.0.1"}
	route := Route{Local: 8080, Remote: 443, Simple: true}
	type testCase struct {
		change func(*Tail, *Route)
		want   string
	}
	cases := []testCase{
		{func(n *Tail, r *Route) { n.Online = false }, "error"},
		{func(n *Tail, r *Route) { n.Error = "PRIVATE" }, "error"},
		{func(n *Tail, r *Route) { r.Simple = false }, "error"},
		{func(n *Tail, r *Route) { r.Remote = 0 }, "error"},
		{func(n *Tail, r *Route) { r.Remote = 65536 }, "error"},
		{func(n *Tail, r *Route) { r.TCP = true }, "tcp"},
		{func(n *Tail, r *Route) { r.TCP = true; r.Simple = false }, "error"},
	}
	for _, ip := range []string{"", "100.63.255.255", "100.128.0.0", "127.0.0.1", "10.0.0.3", "::1", "::ffff:100.64.0.10", "fd7a:115c:a1e1::1", "fd7a:115c:a1e0::1%zone", "localhost", "1.1.1.1"} {
		cases = append(cases, testCase{func(n *Tail, r *Route) { n.IP = ip }, "error"})
	}
	for _, dns := range []string{"", "/PRIVATE", "a.com@attacker", "a.com:443", "-bad.com", "a..b", "127.0.0.1", strings.Repeat("a", 64) + ".com"} {
		cases = append(cases, testCase{func(n *Tail, r *Route) { n.DNS = dns }, "error"})
	}
	var called atomic.Bool
	for i, c := range cases {
		n, r := node, route
		c.change(&n, &r)
		got := probeWith(n, r, func(context.Context, string, string) (net.Conn, error) {
			called.Store(true)
			return nil, errors.New("unexpected dial")
		}, nil)
		if called.Load() || got.State != c.want || got.Code != 0 || strings.Contains(got.Message, "PRIVATE") {
			t.Fatalf("case %d dialed=%t response=%+v", i, called.Load(), got)
		}
	}
}

func TestProbePinnedHTTPS(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://proxy.invalid:3128")
	for _, test := range []struct {
		ip           string
		port         int
		target, host string
	}{
		{"100.64.0.1", 443, "100.64.0.1:443", "example.com"},
		{"100.127.255.254", 8443, "100.127.255.254:8443", "example.com:8443"},
		{"fd7a:115c:a1e0:abab::1", 9443, "[fd7a:115c:a1e0:abab::1]:9443", "example.com:9443"},
	} {
		t.Run(test.target, func(t *testing.T) {
			var requests atomic.Int32
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.TLS.ServerName != "example.com" || r.Method != "GET" || r.RequestURI != "/" || r.Host != test.host || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
					t.Errorf("unexpected request: SNI %q %s %q host %q", r.TLS.ServerName, r.Method, r.RequestURI, r.Host)
				}
				w.Header().Set("Location", "https://elsewhere.invalid/PRIVATE")
				w.WriteHeader(302)
				w.Write([]byte("PRIVATE"))
			}))
			defer srv.Close()
			roots := x509.NewCertPool()
			roots.AddCert(srv.Certificate())
			node := Tail{Online: true, DNS: "example.com", IP: test.ip}
			r := Route{Local: 8080, Remote: test.port, Simple: true, URL: "https://unsafe.invalid/path?PRIVATE"}
			dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
				deadline, ok := ctx.Deadline()
				if network != "tcp" || addr != test.target || !ok || time.Until(deadline) > 5*time.Second {
					t.Errorf("unexpected dial %q %q %v %v", network, addr, deadline, ok)
				}
				return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
			}
			got := probeWith(node, r, dial, roots)
			b, _ := json.Marshal(got)
			if got.State != "redirect" || got.Code != 302 || strings.Contains(string(b), "PRIVATE") || requests.Load() != 1 {
				t.Errorf("unexpected redirect response %s, requests=%d", b, requests.Load())
			}
		})
	}
}

func TestProbeValidatesTLS(t *testing.T) {
	var called atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called.Store(true) }))
	defer srv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	for _, test := range []struct {
		dns   string
		roots *x509.CertPool
	}{
		{"wrong.invalid", roots},
		{"example.com", x509.NewCertPool()},
	} {
		node := Tail{Online: true, DNS: test.dns, IP: "100.65.6.7"}
		r := Route{Simple: true, Remote: 443}
		got := probeWith(node, r, func(ctx context.Context, network, addr string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
		}, test.roots)
		if called.Load() || got.State != "error" || got.Code != 0 || !strings.Contains(got.Message, "证书") || strings.Contains(got.Message, test.dns) {
			t.Fatalf("certificate error not isolated %+v", got)
		}
	}
}

func TestProbeResponse(t *testing.T) {
	for _, c := range []struct {
		code       int
		text, want string
	}{
		{200, "PRIVATE", "ok"},
		{200, " Invalid Host Header\r\n", "host"},
		{200, `{"error":"Invalid Host header"}`, "host"},
		{200, `{"message":"INVALID HOST HEADER","details":"PRIVATE"}`, "host"},
		{200, "<title>How to fix Invalid Host header</title>", "ok"},
		{200, `{"docs":"Invalid Host header"}`, "ok"},
		{204, "", "partial"},
		{301, "", "redirect"},
		{400, "INVALID HOST HEADER: PRIVATE", "host"},
		{400, "Invalid HTTP_HOST header", "host"},
		{400, "bad request", "error"},
		{401, "PRIVATE", "auth"},
		{403, "Access denied", "auth"},
		{403, "Permission denied: cannot edit allowedHosts", "auth"},
		{403, "Invalid Host header", "host"},
		{403, "Blocked request. This host (PRIVATE) is not allowed. Add it to server.allowedHosts.", "host"},
		{403, strings.Repeat("x", probeBodyLimit) + "Invalid Host header", "auth"},
		{502, "PRIVATE", "error"},
	} {
		body := strings.NewReader(c.text)
		got := probeResponse(c.code, body)
		if got.Code != c.code || got.State != c.want || got.Message == "" || strings.Contains(got.Message, "PRIVATE") || len(c.text)-body.Len() > probeBodyLimit {
			t.Errorf("HTTP %d expected %q got %+v", c.code, c.want, got)
		}
	}
}

func TestProbeRegisteredPath(t *testing.T) {
	node := Tail{Online: true, DNS: "example.com", IP: "100.64.1.3"}
	route := Route{Simple: true, Remote: 8443, URL: "https://unused.invalid/PRIVATE"}
	for _, path := range []string{"//other.invalid/", "https://other.invalid/", "/a\\b", "/%2Fother.invalid", "/%5cout", "/foo/%2e%2e/admin", "/a\nb", "/%00", "/%23frag", "/%253f"} {
		fake := func(context.Context, string, string) (net.Conn, error) {
			t.Error("unsafe path was dialed")
			return nil, errors.New("unexpected dial")
		}
		if v := probeWithPath(node, route, path, fake, nil); v.State != "error" || v.Code != 0 {
			t.Fatalf("unexpected path check: %+v", v)
		}
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Host != "example.com:8443" || req.RequestURI != "/app/a%20b/" || req.URL.RawQuery != "" || req.Method != http.MethodGet {
			t.Error("wrong probe destination")
		}
		io.WriteString(w, "ready")
	}))
	defer srv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != "100.64.1.3:8443" {
			t.Error("not pinned to tailnet address")
			return nil, errors.New("unexpected dial")
		}
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	for _, tc := range []struct{ path, want string }{
		{"/app/a%20b/", "ok"},
		{"/app/a%20b/?x=PRIVATE#frag", "partial"},
		{"/app/a%20b/#PRIVATE", "partial"},
	} {
		got := probeWithPath(node, route, tc.path, dial, roots)
		if got.State != tc.want || got.Code != 200 || strings.Contains(got.Message, "PRIVATE") {
			t.Fatalf("path response: %+v", got)
		}
	}
	route.TCP = true
	if v := probeRoutePath(node, route, "/path?PRIVATE"); v.State != "tcp" {
		t.Fatal("attempted HTTP probe on TCP rule")
	}
}

func TestProbeLocation(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "https://example.com/app", nil)
	for _, tc := range []struct{ location, want string }{
		{"", "error"}, {"/login", "redirect"}, {"https://other.example/path?PRIVATE", "redirect"},
		{"https://example.com:443/app", "error"}, {"#PRIVATE", "error"},
		{"http://127.0.0.1:8080/PRIVATE", "error"}, {"//[::1]:3000/", "error"},
		{"http://LocalHost.:8080/PRIVATE", "error"}, {"http://[::ffff:127.0.0.1]/", "error"},
		{"http://0.0.0.0/", "error"}, {"https://example.com:70000/app", "error"},
		{"https://user:PRIVATE@example.com", "error"}, {"javascript:PRIVATE", "error"},
	} {
		r := &http.Response{StatusCode: 302, Request: req, Header: http.Header{"Location": {tc.location}}, Body: http.NoBody}
		got := probeHTTP(r, func() {})
		if got.State != tc.want || got.Code != 302 || strings.Contains(got.Message, "PRIVATE") {
			t.Errorf("redirect %s: %+v", tc.want, got)
		}
	}
}

func TestProbeStream(t *testing.T) {
	for _, kind := range []string{"text/event-stream; charset=utf-8", "application/octet-stream"} {
		reader, writer := io.Pipe()
		r := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {kind}}, Body: reader}
		start := time.Now()
		fallback := time.AfterFunc(2*time.Second, func() { writer.Close() })
		got := probeHTTP(r, func() { writer.CloseWithError(context.Canceled) })
		fallback.Stop()
		reader.Close()
		writer.Close()
		if got.State != "partial" || time.Since(start) > time.Second {
			t.Fatalf("stream check did not stop: %+v", got)
		}
	}
}

func TestProbeTransportFailures(t *testing.T) {
	node := Tail{Online: true, DNS: "example.com", IP: "100.65.6.7"}
	r := Route{Simple: true, Remote: 443}
	for _, err := range []error{context.DeadlineExceeded, errors.New("PRIVATE")} {
		got := probeWith(node, r, func(context.Context, string, string) (net.Conn, error) { return nil, err }, nil)
		if got.State != "error" || got.Code != 0 || strings.Contains(got.Message, "PRIVATE") || (err == context.DeadlineExceeded && !strings.Contains(got.Message, "超时")) {
			t.Errorf("unexpected failure %+v", got)
		}
	}
}
