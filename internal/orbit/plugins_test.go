package orbit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func pluginCall(t *testing.T, s *Server, path, raw string, authorized bool, want int) pluginView {
	t.Helper()
	method := "GET"
	if raw != "" {
		method = "POST"
	}
	req := httptest.NewRequest(method, "http://127.0.0.1:9780/api/plugins"+path, strings.NewReader(raw))
	req.Header.Set("X-Orbit", "1")
	if authorized {
		req.Header.Set("X-Orbit-Key", s.operator)
	}
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, req)
	if w.Code != want {
		t.Fatalf("plugin %s: got %d, expected %d: %s", path, w.Code, want, w.Body.String())
	}
	var data pluginView
	if w.Code == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(w.Body.Bytes(), []byte("private-key")) {
			t.Fatal("private value appeared in plugin list")
		}
	}
	return data
}

func requirePlugin(t *testing.T, v pluginView, kind string) pluginEntry {
	t.Helper()
	for _, p := range v.Plugins {
		if p.ID == kind {
			return p
		}
	}
	t.Fatal("plugin missing", kind)
	return pluginEntry{}
}

func TestPluginRegistration(t *testing.T) {
	s := sampleHub(t)
	pluginCall(t, s, "", "", false, 403)
	for _, path := range []string{"/toggle", "/manifest", "/delete"} {
		pluginCall(t, s, path, "{}", false, 403)
	}
	v := pluginCall(t, s, "", "", true, 200)
	if v.ReadOnly || len(v.Plugins) != len(builtinPlugins) {
		t.Fatal("registry not loaded")
	}
	for _, id := range []string{"ntfy", "gatus", "olivetin", "syncthing", "beszel", "healthchecks", "filebrowser", "backrest", "ai", "mihomo", "smartclash", "tailnet"} {
		p := requirePlugin(t, v, id)
		if p.Native != (id == "mihomo" || id == "smartclash" || id == "tailnet") || !p.Enabled || !p.Recommended || p.Custom || p.Connections != 0 {
			t.Fatal("wrong default", p)
		}
	}
	for _, raw := range []string{`{"id":"gatus"}`, `{"id":"gatus","enabled":null}`, `{"id":"missing","enabled":true}`, `{"id":"ntfy","enabled":true,"command":"invalid"}`} {
		pluginCall(t, s, "/toggle", raw, true, 400)
	}
	pluginCall(t, s, "/delete", `{"id":"ntfy","confirm":true}`, true, 400)
}

func TestPluginPersistenceAndActions(t *testing.T) {
	s := sampleHub(t)
	v := pluginCall(t, s, "", "", true, 200)
	if requirePlugin(t, v, "ntfy").Connections != 0 {
		t.Fatal("unexpected connection")
	}
	c := connection{Label: "alerts", Kind: "ntfy", Param: "topic", Secret: "private-key", Base: "http://127.0.0.1:12001"}
	id, err := s.editApp(appCommand{Item: c}, false)
	if err != nil {
		t.Fatal(err)
	}
	c.ID = id
	if requirePlugin(t, pluginCall(t, s, "", "", true, 200), "ntfy").Connections != 1 {
		t.Fatal("stale connection count")
	}
	var calls atomic.Int32
	s.hub.execute = func(context.Context, connection, bool, string) appReport { calls.Add(1); return appReport{State: "ok"} }
	if s.hub.invoke(t.Context(), c, false, "").State != "ok" {
		t.Fatal("initial check")
	}
	v = pluginCall(t, s, "/toggle", `{"id":"ntfy","enabled":false}`, true, 200)
	if entry := requirePlugin(t, v, "ntfy"); entry.Enabled || entry.Connections != 1 {
		t.Fatal(entry)
	}
	if len(s.hub.list()) != 0 || slices.ContainsFunc(s.hub.activeCatalog(), func(d appType) bool { return d.ID == "ntfy" }) {
		t.Fatal("disabled plugin visible")
	}
	if _, err = s.editApp(appCommand{ID: id, Item: c}, false); err == nil {
		t.Fatal("stale edit allowed")
	}
	if _, err = s.editApp(appCommand{ID: id}, true); err == nil {
		t.Fatal("stale remove allowed")
	}
	if _, err = s.executeTask(t.Context(), jobTask{Kind: "ntfy", Target: id, Message: "test"}); err == nil {
		t.Fatal("disabled action executed by scheduler")
	}
	for _, run := range []bool{true, false} {
		if s.hub.invoke(t.Context(), c, run, "test").State != "error" {
			t.Fatal("disabled action or stale cached result")
		}
	}
	if calls.Load() != 1 {
		t.Fatal("upstream hit after disable")
	}
	s.startApps()
	if _, ok := s.hub.find(id); ok {
		t.Fatal("disabled connection available after restart")
	}
	if p := requirePlugin(t, pluginCall(t, s, "", "", true, 200), "ntfy"); p.Enabled || p.Connections != 1 {
		t.Fatal(p)
	}
	pluginCall(t, s, "/toggle", `{"id":"ntfy","enabled":true}`, true, 200)
	s.startApps()
	if got, ok := s.hub.find(id); !ok || got != c {
		t.Fatal("connection did not survive toggle")
	}
	if list := s.hub.list(); len(list) != 1 || list[0].Secret != "" || list[0].Last != nil {
		t.Fatal("stale or secret information visible")
	}
}

func TestPluginCustomManifest(t *testing.T) {
	s := sampleHub(t)
	for _, raw := range []string{
		`{"name":"Bad","port":9999,"run":"custom"}`,
		`{"name":"Bad","port":9999,"auth":"basic"}`,
		`{"name":"Bad","port":9999,"mark":"unknown"}`,
		`{"name":"Bad","port":9999,"group":"bad"}`,
		`{"name":"Bad","port":0}`,
		`{"name":"<Bad>","port":12001}`,
		`{"id":"ntfy","name":"Override","port":9090}`,
		`{"name":"NTFY","port":9090}`,
	} {
		pluginCall(t, s, "/manifest", raw, true, 400)
	}
	add := pluginCall(t, s, "/manifest", `{"name":"Team Wiki","port":8123,"group":"开发"}`, true, 200)
	p := requirePlugin(t, add, add.ID)
	if slices.ContainsFunc(s.hub.appView(false).Catalog, func(a appType) bool { return a.ID == p.ID }) || slices.ContainsFunc(s.hub.activeCatalog(), func(a appType) bool { return a.ID == p.ID }) {
		t.Fatal("private manifest exposed to preview or unverified visitor")
	}
	if !slices.ContainsFunc(s.hub.appView(true).Catalog, func(a appType) bool { return a.ID == p.ID }) {
		t.Fatal("operator's plugin missing")
	}
	if p.ID == "" || !p.Custom || p.Native || !p.Enabled || p.Mark != "globe" || p.Group != "开发" || p.Read != "" || p.Auth != "" || p.Action != "" {
		t.Fatal(p)
	}
	s.startApps()
	update := pluginCall(t, s, "/manifest", fmt.Sprintf(`{"id":%q,"name":"Docs","port":8443,"help":"Wiki"}`, p.ID), true, 200)
	if got := requirePlugin(t, update, p.ID); got.Name != "Docs" || got.Help != "Wiki" || got.Port != 8443 {
		t.Fatal(got)
	}
	hits := atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "" || r.Header.Get("X-API-Key") != "" {
			t.Error("custom plugin exceeded its capabilities")
		}
		hits.Add(1)
		fmt.Fprint(w, "ok")
	}))
	defer server.Close()
	c := connection{Kind: p.ID, Label: "Wiki", Base: server.URL, Secret: "private-key"}
	if _, err := s.editApp(appCommand{Item: c}, false); err == nil {
		t.Fatal("manifest allows credentials")
	}
	c.Secret = ""
	id, err := s.editApp(appCommand{Item: c}, false)
	if err != nil {
		t.Fatal(err)
	}
	c.ID = id
	if got := s.hub.invoke(t.Context(), c, false, ""); got.State != "web" || hits.Load() != 1 {
		t.Fatal("expected web response", got)
	}
	if got := s.hub.invoke(t.Context(), c, true, ""); got.State != "error" || hits.Load() != 1 {
		t.Fatal("custom POST executed")
	}
	del := fmt.Sprintf(`{"id":%q,"confirm":true}`, p.ID)
	pluginCall(t, s, "/delete", del, true, 400)
	if _, err := s.editApp(appCommand{ID: id}, true); err != nil {
		t.Fatal(err)
	}
	pluginCall(t, s, "/delete", fmt.Sprintf(`{"id":%q}`, p.ID), true, 400)
	pluginCall(t, s, "/delete", del, true, 200)
	s.startApps()
	if s.hub.pluginEnabled(p.ID) {
		t.Fatal("deleted plugin still available")
	}
	if _, err := s.editApp(appCommand{Item: c}, false); err == nil {
		t.Fatal("stale manifest accepted")
	}
}

func TestPluginBusy(t *testing.T) {
	s := sampleHub(t)
	c := connection{Kind: "ntfy", ID: "a", Label: "fixture", Param: "topic", Base: "http://127.0.0.1:8246"}
	s.hub.items = []connection{c}
	for _, run := range []bool{false, true} {
		active, done, completed := make(chan struct{}), make(chan struct{}), make(chan struct{})
		s.hub.execute = func(_ context.Context, _ connection, _ bool, _ string) appReport {
			close(active)
			<-done
			return appReport{State: "ok"}
		}
		go func() { s.hub.invoke(t.Context(), c, run, "test"); close(completed) }()
		<-active
		disabled := false
		_, err := s.updatePlugins(pluginToggle{"ntfy", &disabled})
		close(done)
		<-completed
		if err == nil {
			t.Fatal("disabled while request was live")
		}
	}
	pluginCall(t, s, "/toggle", `{"id":"ntfy","enabled":false}`, true, 200)
}

func TestPluginPauseBackground(t *testing.T) {
	s := sampleHub(t)
	s.network.data = netData{Controller: netController{Port: 9000, Secret: "private-key"}, Rule: &netAutoRule{Group: "fixture", Nodes: []string{"a", "b"}, Current: "a", Target: "github"}}
	if requirePlugin(t, pluginCall(t, s, "", "", true, 200), "mihomo").Connections != 1 {
		t.Fatal("controller not counted")
	}
	pluginCall(t, s, "/toggle", `{"id":"mihomo","enabled":false}`, true, 200)
	if v := s.network.summary(true); v["mihomoDisabled"] != true || v["connected"] != false || v["automatic"] != false || v["rule"] != nil || v["port"] != nil {
		t.Fatal("controller still exposed")
	}
	for _, path := range []string{"/connect", "/disconnect", "/measure", "/groups", "/auto", "/switch"} {
		if _, err := s.network.execute(t.Context(), path, netAction{}, s.port); err == nil || !strings.Contains(err.Error(), "已停用") {
			t.Fatal("disabled native operation accepted", path)
		}
	}
	s.network.tick(t.Context(), time.Now())
	if s.network.data.Rule == nil || s.network.data.Rule.LastCheck != 0 || s.network.data.Controller.Port != 9000 {
		t.Fatal("disabled native rule executed")
	}
	pluginCall(t, s, "/toggle", `{"id":"mihomo","enabled":true}`, true, 200)
	if v := s.network.summary(true); v["connected"] != true || v["automatic"] != true {
		t.Fatal("controller did not resume")
	}
	count := atomic.Int32{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { count.Add(1) }))
	defer upstream.Close()
	task := jobTask{Kind: "heartbeat", PingURL: upstream.URL + "/ping/00000000-0000-0000-0000-000000000000"}
	if err := s.validateTask(task); err != nil {
		t.Fatal(err)
	}
	pluginCall(t, s, "/toggle", `{"id":"healthchecks","enabled":false}`, true, 200)
	if _, err := s.executeTask(t.Context(), task); err == nil || count.Load() != 0 {
		t.Fatal("disabled heartbeat reached upstream")
	}
}

func TestPluginCorruptPolicy(t *testing.T) {
	s := sampleHub(t)
	path := s.file + ".plugins"
	const broken = `{"version":1,"disabled":null}`
	if err := os.WriteFile(path, []byte(broken), 0600); err != nil {
		t.Fatal(err)
	}
	s.startApps()
	if !s.pluginView("").ReadOnly || len(s.hub.activeCatalog()) != 0 || s.network.mihomoEnabled() {
		t.Fatal("broken policy reenabled a plugin")
	}
	pluginCall(t, s, "/toggle", `{"id":"ntfy","enabled":true}`, true, 400)
	if b, _ := os.ReadFile(path); string(b) != broken {
		t.Fatal("damaged config overwritten")
	}
}

func TestPluginConcurrent(t *testing.T) {
	s := sampleHub(t)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 40 {
				_ = s.pluginView("")
				_ = s.hub.activeCatalog()
				_ = s.hub.list()
				_ = s.network.summary(true)
			}
		})
	}
	for i := range 6 {
		enabled := i%2 == 1
		if _, err := s.updatePlugins(pluginToggle{"ntfy", &enabled}); err != nil {
			t.Error(err)
		}
	}
	wg.Wait()
}

func BenchmarkPluginPanel(b *testing.B) {
	s := sampleHub(b)
	req := httptest.NewRequest("GET", "http://127.0.0.1:9780/api/plugins", nil)
	req.Header.Set("X-Orbit-Key", s.operator)
	b.ReportAllocs()
	for b.Loop() {
		s.pluginsAPI(httptest.NewRecorder(), req)
	}
}

func BenchmarkPluginCatalog(b *testing.B) {
	s := sampleHub(b)
	b.ReportAllocs()
	for b.Loop() {
		_ = s.hub.activeCatalog()
	}
}

func BenchmarkPluginPublicPanel(b *testing.B) {
	s := sampleHub(b)
	for i := range 32 {
		s.hub.items = append(s.hub.items, connection{ID: fmt.Sprint(i), Kind: "web", Label: "test", Base: "http://127.0.0.1:10100"})
	}
	req := httptest.NewRequest("GET", "http://127.0.0.1:9780/api/apps", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	b.ReportAllocs()
	for b.Loop() {
		s.appsAPI(httptest.NewRecorder(), req)
	}
}

func TestPluginPanelIsolation(t *testing.T) {
	s := sampleHub(t)
	h := s.handler()
	view := func(authorized bool) appView {
		r := httptest.NewRequest("GET", "http://127.0.0.1:9780/api/apps", nil)
		r.Header.Set("X-Orbit", "1")
		if authorized {
			r.Header.Set("X-Orbit-Key", s.operator)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var got appView
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatal("could not load catalog")
		}
		return got
	}
	if v := view(false); v.Locked == nil || *v.Locked != 0 {
		t.Fatal("empty locked count")
	}
	item := pluginCall(t, s, "/manifest", `{"name":"Confidential project","port":8123}`, true, 200)
	cid, err := s.editApp(appCommand{Item: connection{Kind: item.ID, Label: "Internal", Base: "http://127.0.0.1:8123"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if v := view(true); len(v.Items) != 1 || v.Items[0].ID != cid || v.Locked != nil || len(v.Catalog) != len(catalog)+1 {
		t.Fatal("missing private view")
	}
	for range 3 {
		if v := view(false); v.Locked == nil || *v.Locked != 1 || len(v.Items) != 0 || len(v.Catalog) != len(catalog) {
			t.Fatal("private data exposed or count stale")
		}
	}
	pluginCall(t, s, "/toggle", fmt.Sprintf(`{"id":%q,"enabled":false}`, item.ID), true, 200)
	if v := view(false); v.Locked == nil || *v.Locked != 0 {
		t.Fatal("public view not invalidated")
	}
	if v := view(true); len(v.Items) != 0 || len(v.Catalog) != len(catalog) {
		t.Fatal("private view not invalidated")
	}
}
