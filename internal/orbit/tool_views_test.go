package orbit

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestToolViewIsolation(t *testing.T) {
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Orbit-Key") != "" || r.Header.Get("Tailscale-User-Login") != "" {
			t.Error("forwarded management details")
		}
		if r.URL.Path == "/api/test" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, "{\"valid\":true}")
			return
		}
		if r.URL.Path != "/dashboard" || r.URL.Query().Get("a") != "1" {
			t.Errorf("path changed: %s", r.URL)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self'")
		w.Header().Set("Content-Encoding", "gzip")
		zip := gzip.NewWriter(w)
		fmt.Fprint(zip, "<!doctype html><html lang=\"zh\"><head><title>Test</title></head><body>demo</body></html>")
		zip.Close()
	}))
	defer src.Close()
	port := src.Listener.Addr().(*net.TCPAddr).Port
	s := &Server{port: 9780}
	s.hub.items = []connection{{Kind: "ntfy", Base: src.URL}}
	defer s.views.close()
	if s.webTool(port) != "ntfy" || s.webTool(9780) != "" {
		t.Fatal("incorrect mapping")
	}
	entry := "/open-tool?port=" + strconv.Itoa(port) + "&id=ntfy&theme=fffdf7ffffff163548546f80006a8f-light-classic-17-serif&next=" + url.QueryEscape("/dashboard?a=1#b")
	handler := s.handler()
	open := func(path string, status int) string {
		r := httptest.NewRequest("GET", path, nil)
		r.Host = "127.0.0.1:9780"
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, r)
		if res.Code != status {
			t.Fatalf("open: %d %s", res.Code, res.Body.String())
		}
		return res.Header().Get("Location")
	}
	open(strings.Replace(entry, "id=ntfy", "id=gatus", 1), 404)
	loc := open(entry, 302)
	if loc == "" || strings.HasPrefix(loc, src.URL+"/") || open(entry, 302) != loc || len(s.views.hidden()) != 1 {
		t.Fatal("expected one isolated origin")
	}
	client := &http.Client{Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	res, err := client.Get(loc)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	cookies := res.Cookies()
	if res.StatusCode != 302 || len(cookies) != 1 || res.Header.Get("Location") != "/dashboard?a=1#b" {
		t.Fatal("bad bridge destination")
	}
	u, _ := url.Parse(loc)
	base := "http://" + u.Host
	check := func(path string, code int, want string) {
		req, _ := http.NewRequest("GET", base+path, nil)
		req.Header.Set("X-Orbit-Key", "should not propagate")
		req.Header.Set("Accept", "text/html")
		req.AddCookie(cookies[0])
		r, e := client.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		defer r.Body.Close()
		b, e := io.ReadAll(r.Body)
		if e != nil || r.StatusCode != code || !strings.Contains(string(b), want) {
			t.Errorf("%s: %v %d missing %q", path, e, r.StatusCode, want)
		}
		if path == "/dashboard?a=1" && (!strings.Contains(string(b), "data-orbit-mode=\"light\"") || r.Header.Get("Content-Security-Policy") != "default-src 'self'") {
			t.Error("lost mode or CSP")
		}
	}
	check("/dashboard?a=1", 200, "/.orbit/skin.css")
	check("/.orbit/skin.css", 200, "--orbit-bg:#fffdf7")
	check("/.orbit/skin.js", 200, "orbitInk")
	check("/api/test", 200, "{\"valid\":true}")
	check("/.orbit/open?next=//elsewhere.invalid", 400, "")
	s.hub.mu.Lock()
	s.hub.items = nil
	s.hub.mu.Unlock()
	check("/", 410, "")
}
func TestToolSkinGuard(t *testing.T) {
	m := Mount{Local: 18082, Remote: 18082, DNS: "test.ts.net", Account: accountID("me@test")}
	handler := guardedToolHandler(m, http.DefaultTransport, func() string { return "filebrowser" })
	for _, item := range []struct {
		login string
		want  int
	}{{"", 403}, {"other@test", 403}, {"me@test", 200}} {
		r := httptest.NewRequest("GET", "/.orbit/skin.css", nil)
		r.Host = m.authority()
		r.Header.Set("Tailscale-User-Login", item.login)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != item.want {
			t.Fatal(item.login, w.Code)
		}
	}
}
func TestNtfyConnectorLogin(t *testing.T) {
	for _, basic := range []bool{true, false} {
		c := connection{Kind: "ntfy", Base: "http://127.0.0.1:18081", Label: "test", Param: "testtopic", Secret: "tk_example"}
		if basic {
			c.Secret = "tester:example:password"
		}
		req, e := appRequest(context.Background(), c, true, "hello")
		if e != nil {
			t.Fatal(e)
		}
		user, pass, ok := req.BasicAuth()
		if basic && (!ok || user != "tester" || pass != "example:password") || !basic && req.Header.Get("Authorization") != "Bearer tk_example" {
			t.Fatal("wrong credentials mode")
		}
		var payload map[string]any
		if json.NewDecoder(req.Body).Decode(&payload) != nil || payload["topic"] != "testtopic" {
			t.Fatal("bad topic")
		}
		req.Body.Close()
	}
}
