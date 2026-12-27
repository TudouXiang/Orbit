package orbit

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestTailOwner(t *testing.T) {
	const host = "orbit.test.ts.net:9780"
	const login = "owner@example.org"
	s := Server{port: 9780, file: filepath.Join(fixtureDir(t), "services.json"), operator: "local-key", keyFile: "secret-path"}
	defer s.processes.Close()
	if err := storePrivate(s.file+".owner", tailAccess{Host: host, Account: accountID(login)}); err != nil {
		t.Fatal(err)
	}
	h := s.handler()
	call := func(path string, body *Action, change func(*http.Request)) *httptest.ResponseRecorder {
		method := "GET"
		if body != nil {
			method = "POST"
		}
		b, _ := json.Marshal(body)
		ctx := context.WithValue(context.Background(), servePeerKey{}, func() bool { return true })
		r := httptest.NewRequestWithContext(ctx, method, path, bytes.NewReader(b))
		r.Host, r.RemoteAddr = host, "127.0.0.1:50120"
		for key, value := range map[string]string{
			"X-Forwarded-Proto": "https", "X-Forwarded-Host": host, "Tailscale-User-Login": login,
			"Origin": "https://" + host, "Sec-Fetch-Site": "same-origin", "X-Orbit": "1",
		} {
			r.Header.Set(key, value)
		}
		if change != nil {
			change(r)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	owner := call("/api/operator", nil, nil)
	if owner.Code != 200 || owner.Header().Get("X-Orbit-Owner") != "1" || owner.Header().Get("X-Orbit-Preview") != "" ||
		!strings.Contains(owner.Body.String(), `"allowed":true`) || strings.Contains(owner.Body.String(), "keyFile") {
		t.Fatal("owner not authorized", owner.Code, owner.Body.String())
	}
	local := func(r *http.Request) {
		r.Host = "127.0.0.1:9780"
		r.Header = http.Header{"X-Orbit": {"1"}}
	}
	if w := call("/api/operator", nil, local); w.Code != 200 || !strings.Contains(w.Body.String(), `"allowed":false`) {
		t.Fatal("owner privileges leaked into local API")
	}
	port, program := runnerSample(t, "serve")
	svc := Service{Name: "Demo", Protocol: "http", Port: port, Remote: port}
	save := &Action{Action: "save", Service: svc, Program: &program}
	for _, change := range []func(*http.Request){
		func(r *http.Request) { *r = *r.WithContext(context.Background()) },
		func(r *http.Request) { r.Header.Set("Tailscale-User-Login", "stranger@example.org") },
		func(r *http.Request) { r.Header.Add("Tailscale-User-Login", login) },
		func(r *http.Request) { r.Header.Del("Tailscale-User-Login") },
		func(r *http.Request) { r.Header.Set("Tailscale-Funnel-Request", "1") },
		func(r *http.Request) { r.Header.Del("Origin") },
		func(r *http.Request) { r.Header.Add("Origin", "https://"+host) },
		func(r *http.Request) { r.Header.Set("Origin", "https://other.test.ts.net") },
		func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		func(r *http.Request) { r.Header.Set("X-Forwarded-Host", "other.test.ts.net") },
		func(r *http.Request) { r.Header.Del("X-Orbit") },
		func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "http") },
		func(r *http.Request) { r.Method = "DELETE" },
	} {
		if w := call("/api/action", save, change); w.Code != 403 || len(s.currentConfig().Services) != 0 {
			t.Fatal("unverified write", w.Code, w.Body.String())
		}
	}
	if w := call("/api/action", save, nil); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	svc = s.currentConfig().Services[0]
	if svc.Managed == "" {
		t.Fatal("managed program not saved")
	}
	path := "/api/logs?port=" + strconv.Itoa(port)
	launches := 0
	for _, action := range []string{"start", "restart", "stop", "remove"} {
		if w := call("/api/action", &Action{Action: action, Service: svc, Port: port}, nil); w.Code != 200 {
			t.Fatal(action, w.Body.String())
		}
		if action == "start" || action == "restart" {
			launches++
			runnerWait(t, &s.processes, port, func() bool {
				return strings.Count(call(path, nil, nil).Body.String(), "fixture ready") == launches
			})
			if call(path, nil, local).Code != 403 {
				t.Fatal("privilege leak to local requests")
			}
		}
	}
	if len(s.currentConfig().Services) != 0 || s.processes.Busy(port) {
		t.Fatal("fixture remains active")
	}
	s.password = "test-password"
	if call("/api/operator", nil, nil).Code != 401 || call("/api/operator", nil, func(r *http.Request) {
		r.SetBasicAuth("orbit", s.password)
	}).Code != 200 {
		t.Fatal("Basic authentication must remain enforced")
	}
}
