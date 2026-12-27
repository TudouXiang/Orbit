package orbit

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const panelSettingsPath = "/api/settings/account"

func panelTestServer(t *testing.T) *Server {
	t.Helper()
	s := &Server{file: filepath.Join(fixtureDir(t), "services.json"), port: 9780}
	if err := s.save(Config{}); err != nil {
		t.Fatal(err)
	}
	if err := s.load(); err != nil {
		t.Fatal(err)
	}
	s.initOperator()
	if s.operator == "" {
		t.Fatal("no operator credential")
	}
	return s
}

func panelRequest(h http.Handler, path, body, user, pass, key string) *httptest.ResponseRecorder {
	method := "GET"
	if body != "" {
		method = "POST"
	}
	r := httptest.NewRequest(method, "http://127.0.0.1:9780"+path, strings.NewReader(body))
	r.Header.Set("X-Orbit", "1")
	if user != "" {
		r.SetBasicAuth(user, pass)
	}
	if key != "" {
		r.Header.Set("X-Orbit-Key", key)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestPanelAccountLifecycle(t *testing.T) {
	s := panelTestServer(t)
	h := s.handler()
	if s.loginEnabled() || panelRequest(h, "/", "", "", "", "").Code != 200 {
		t.Fatal("unexpected login by default")
	}
	const body = `{"enabled":true,"username":"阿云","password":"雾里看花1234"}`
	for _, data := range []string{"", body} {
		if panelRequest(h, panelSettingsPath, data, "", "", "").Code != 403 {
			t.Fatal("unpaired local request")
		}
	}
	if w := panelRequest(h, panelSettingsPath, "", "", "", s.operator); !strings.Contains(w.Body.String(), `"enabled":false`) {
		t.Fatal("wrong defaults")
	}
	for _, data := range []string{
		`{}`, `{"enabled":null}`, `{"enabled":true,"username":"ab"}`,
		`{"enabled":true,"username":"a:b","password":"12345678"}`,
		`{"enabled":true,"username":"a ","password":"12345678"}`,
		`{"enabled":true,"username":"a","password":"短密码"}`,
		`{"enabled":true,"username":"a","password":"        "}`,
		`{"enabled":true,"username":"a","password":"12345678","extra":true}`,
	} {
		if panelRequest(h, panelSettingsPath, data, "", "", s.operator).Code != 400 || s.loginEnabled() {
			t.Fatal("invalid account accepted")
		}
	}
	w := panelRequest(h, panelSettingsPath, body, "", "", s.operator)
	var status panelStatus
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &status) != nil || !status.Enabled || !status.Editable || status.Username != "阿云" {
		t.Fatal("account not enabled")
	}
	file, err := os.ReadFile(s.file + ".account")
	if err != nil || bytes.Contains(file, []byte("雾里看花1234")) || !bytes.Contains(file, []byte("digest")) ||
		strings.Contains(w.Body.String(), "雾里看花1234") || strings.Contains(w.Body.String(), "digest") || strings.Contains(w.Body.String(), "salt") {
		t.Fatal("credential storage / response")
	}
	for _, path := range []string{"/", "/api/operator", panelSettingsPath} {
		if r := panelRequest(h, path, "", "", "", s.operator); r.Code != 401 || !strings.HasPrefix(r.Header().Get("WWW-Authenticate"), "Basic ") {
			t.Fatal("operator key bypassed login")
		}
	}
	restarted := &Server{file: s.file, port: 9780}
	if err := restarted.load(); err != nil {
		t.Fatal(err)
	}
	restarted.initOperator()
	if !restarted.loginEnabled() || restarted.operator != s.operator {
		t.Fatal("login or local identity changed across restart")
	}
	h = restarted.handler()
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Go(func() {
			r := panelRequest(h, "/api/operator", "", "阿云", "雾里看花1234", "")
			if r.Code != 200 || !strings.Contains(r.Body.String(), `"allowed":true`) {
				t.Error("authenticated request denied")
			}
		})
	}
	wg.Wait()
	if panelRequest(h, "/", "", "阿云", "wrong", "").Code != 401 {
		t.Fatal("bad password accepted on warm cache")
	}
	if panelRequest(h, panelSettingsPath, `{"enabled":true,"username":"orbit2","password":""}`, "阿云", "雾里看花1234", "").Code != 200 ||
		panelRequest(h, "/", "", "阿云", "雾里看花1234", "").Code != 401 {
		t.Fatal("rename did not invalidate old login")
	}
	if panelRequest(h, panelSettingsPath, `{"enabled":true,"username":"orbit2","password":"new-password"}`, "orbit2", "雾里看花1234", "").Code != 200 ||
		panelRequest(h, "/", "", "orbit2", "雾里看花1234", "").Code != 401 {
		t.Fatal("password rotation")
	}
	if w := panelRequest(h, panelSettingsPath, `{"enabled":false}`, "orbit2", "new-password", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"enabled":false`) {
		t.Fatal("disable")
	}
	if _, err := os.Stat(s.file + ".account"); !os.IsNotExist(err) || restarted.loginEnabled() ||
		panelRequest(h, "/", "", "", "", "").Code != 200 || panelRequest(h, panelSettingsPath, "", "orbit2", "new-password", "").Code != 403 ||
		panelRequest(h, panelSettingsPath, "", "", "", s.operator).Code != 200 {
		t.Fatal("local key not restored")
	}
}

func TestPanelAccountBoundaries(t *testing.T) {
	s := panelTestServer(t)
	path := s.file + ".account"
	if err := os.WriteFile(path, []byte("null"), 0600); err != nil {
		t.Fatal(err)
	}
	if s.load() == nil {
		t.Fatal("corrupt account silently disabled")
	}
	s.password = "environment"
	if s.load() != nil {
		t.Fatal("explicit environment password should override the local file")
	}
	h := s.handler()
	if r := panelRequest(h, panelSettingsPath, "", "orbit", s.password, ""); r.Code != 200 || !strings.Contains(r.Body.String(), `"editable":false`) {
		t.Fatal("legacy status")
	}
	if panelRequest(h, panelSettingsPath, `{"enabled":false}`, "orbit", s.password, "").Code != 403 {
		t.Fatal("external credentials replaced")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	s.password = ""
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if panelRequest(h, panelSettingsPath, `{"enabled":true,"username":"alice","password":"long enough"}`, "", "", s.operator).Code != 500 || s.loginEnabled() {
		t.Fatal("failed update changed the active login")
	}
}

func TestPanelAccountRemoteAndConcurrentChanges(t *testing.T) {
	s := panelTestServer(t)
	const host = "orbit.test.ts.net:9780"
	const login = "me@example.org"
	if err := storePrivate(s.file+".owner", tailAccess{Host: host, Account: accountID(login)}); err != nil {
		t.Fatal(err)
	}
	h := s.handler()
	remote := func(data string, trusted bool, password string) int {
		r := httptest.NewRequest("POST", panelSettingsPath, strings.NewReader(data))
		r.Host, r.RemoteAddr = host, "127.0.0.1:5678"
		r.Header.Set("Origin", "https://"+host)
		r.Header.Set("X-Forwarded-Host", host)
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("Tailscale-User-Login", login)
		r.Header.Set("X-Orbit", "1")
		if password != "" {
			r.SetBasicAuth("me", password)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), servePeerKey{}, func() bool { return trusted })))
		return w.Code
	}
	const enable = `{"enabled":true,"username":"me","password":"optional"}`
	const disable = `{"enabled":false}`
	if remote(enable, true, "") != 200 || remote(disable, true, "") != 401 ||
		remote(disable, false, "optional") != 409 || remote(disable, true, "optional") != 200 {
		t.Fatal("Tailscale owner transition")
	}
	// Two requests passed authorization at the same revision. Only the first
	// may install a login without matching the replacement login.
	s.panelAccountAPI(httptest.NewRecorder(), pairedPanelWrite(s, enable))
	w := httptest.NewRecorder()
	s.panelAccountAPI(w, pairedPanelWrite(s, disable))
	if w.Code != 409 || !s.loginEnabled() {
		t.Fatal("stale request cleared a new account")
	}
}

func pairedPanelWrite(s *Server, data string) *http.Request {
	r := httptest.NewRequest("POST", panelSettingsPath, strings.NewReader(data))
	r.Header.Set("X-Orbit-Key", s.operator)
	return r
}
