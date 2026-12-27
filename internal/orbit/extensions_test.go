package orbit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
)

func sampleExtension(t *testing.T) extensionPackage {
	t.Helper()
	b, err := os.ReadFile("../../examples/ollama.json")
	if err != nil {
		t.Fatal(err)
	}
	var pkg extensionPackage
	if json.Unmarshal(b, &pkg) != nil || !pkg.valid() {
		t.Fatal("broken example")
	}
	return pkg
}
func TestExtensionLifecycle(t *testing.T) {
	s := sampleHub(t)
	pkg := sampleExtension(t)
	if err := checkExtensionFile("../../examples/ollama.json"); err != nil {
		t.Fatal(err)
	}
	if err := checkExtensionFile("../../go.mod"); err == nil {
		t.Fatal("accepted non JSON file")
	}
	call := func(path string, v any, code int) pluginView {
		t.Helper()
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return pluginCall(t, s, path, string(raw), true, code)
	}
	v := call("/install", extensionInstall{pkg, "", true}, 200)
	id := v.ID
	item := requirePlugin(t, v, id)
	if item.Package == nil || item.Package.Version != "1.0.0" || item.Previous != nil || item.Read != "/api/tags" || !slices.Equal(item.Capabilities, []string{"web", "probe"}) {
		t.Fatal("bad entry", item)
	}
	call("/manifest", pkg.manifest(), 400)
	call("/install", extensionInstall{pkg, "", true}, 400)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("unexpected credentials or method")
		}
		switch r.URL.Path {
		case "/local/api/tags":
			w.Write([]byte(`{"models":[{"name":"private-key"},{}]}`))
		case "/local/status":
			w.Write([]byte(`{"data":{"healthy":true}}`))
		default:
			t.Error("wrong path", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer upstream.Close()
	cmd := appCommand{Item: connection{Kind: id, Label: "test", Base: upstream.URL + "/local"}}
	cid, err := s.editApp(cmd, false)
	if err != nil {
		t.Fatal(err)
	}
	c, _ := s.hub.find(cid)
	check := func(detail string) {
		t.Helper()
		result := s.hub.invoke(context.Background(), c, false, "")
		if result.Detail != detail || result.State != "ok" {
			t.Fatal(result)
		}
	}
	check("共 2 项")
	call("/delete", pluginDelete{id, true}, 400)
	update := pkg
	update.Version = "1.10.0"
	update.Probe = extensionProbe{"/status", "json-equals", "data.healthy", "true"}
	if !s.hub.pinPlugin(id) {
		t.Fatal("pin")
	}
	call("/install", extensionInstall{update, pkg.Version, true}, 400)
	s.hub.unpinPlugin(id)
	off, on := false, true
	call("/toggle", pluginToggle{id, &off}, 200)
	v = call("/install", extensionInstall{update, pkg.Version, true}, 200)
	item = requirePlugin(t, v, id)
	if item.Enabled || item.Previous == nil || item.Connections != 1 || *item.Previous != pkg {
		t.Fatal("lost policy or connection", item)
	}
	call("/toggle", pluginToggle{id, &on}, 200)
	check("检查通过")
	// Read from disk after an application restart.
	next := &Server{file: s.file, port: s.port, operator: s.operator}
	next.startApps()
	s = next
	check("检查通过")
	call("/rollback", extensionRollback{id, pkg.Version, true}, 400)
	call("/install", extensionInstall{pkg, update.Version, true}, 400)
	v = call("/rollback", extensionRollback{id, update.Version, true}, 200)
	if requirePlugin(t, v, id).Previous != nil {
		t.Fatal("replayed rollback")
	}
	check("共 2 项")
	if _, err = s.editApp(appCommand{ID: cid, Confirm: true}, true); err != nil {
		t.Fatal(err)
	}
	v = call("/delete", pluginDelete{id, true}, 200)
	if s.hub.plugins.known(id) || len(s.hub.plugins.config.Packages) != 0 || len(v.Events) != 6 || v.Events[0].Action != "删除" {
		t.Fatal("lifecycle", v.Events)
	}
}
func TestExtensionBoundary(t *testing.T) {
	s := sampleHub(t)
	for _, path := range []string{"/install", "/rollback"} {
		pluginCall(t, s, path, "{}", false, 403)
	}
	for _, payload := range []string{`{"package":{"command":"echo hi"}}`, `{"package":{"url":"http://localhost"}}`, `{"package":{"probe":{"headers":{}}}}`} {
		pluginCall(t, s, "/install", payload, true, 400)
	}
	pkg := sampleExtension(t)
	for _, bad := range []string{"", "//host", "https://localhost", "/../etc", "/a//b", "/a?key=a", "/%2e", "/a#b", "/x\\y", "/\r\n"} {
		q := pkg
		q.Probe.Path = bad
		if q.valid() {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, bad := range []string{"", "01.2.3", "1.2", "1.2.3-beta", "9999999.0.0"} {
		q := pkg
		q.Version = bad
		if q.valid() {
			t.Errorf("accepted %q", bad)
		}
	}
	if !newerVersion("1.10.0", "1.9.9") {
		t.Fatal("lexical ordering")
	}
	for _, bad := range []string{"{}", `{"models":null}`, `{"models":"private-key"}`, `{"models":[]} trailing`} {
		r := appReport{State: "error"}
		pkg.Probe.summarize(&r, []byte(bad))
		if r.State == "ok" || strings.Contains(r.Detail, "private-key") {
			t.Fatal(r)
		}
	}
	for _, p := range builtinPlugins {
		if p.local != nil {
			spec, ok := launchSpec(p.ID)
			if !ok || spec.id != p.ID || spec.rank != p.local.rank || slices.Contains(pluginCapabilities(p), "accounts") != (spec.accounts != nil) {
				t.Fatal(p.ID)
			}
		}
	}
}
func BenchmarkExtensionCount(b *testing.B) {
	data := []byte(`{"models":[` + strings.Repeat(`{"name":"example","size":123456789},`, 999) + `{}]}`)
	p := extensionProbe{Adapter: "json-count", Field: "models"}
	b.ReportAllocs()
	for b.Loop() {
		r := appReport{}
		p.summarize(&r, data)
		if r.State != "ok" {
			b.Fatal(r)
		}
	}
}

func TestNestedItemCount(t *testing.T) {
	for _, src := range []string{`[ ]`, `[null]`, `[[1,2],{},3,",",true,false]`, `[{"string":"a\\\",b","nested":[1,2]},["\\\\",[]],2]`} {
		var a []json.RawMessage
		if json.Unmarshal([]byte(src), &a) != nil || countJSONItems([]byte(src)) != len(a) {
			t.Error(src)
		}
	}
}
