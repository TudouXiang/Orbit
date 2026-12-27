package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func sampleHub(tb testing.TB) *Server {
	s := &Server{file: filepath.Join(tb.TempDir(), "test.json"), port: 9780, operator: "operator-test"}
	s.startApps()
	tb.Cleanup(func() {
		// Windows file watchers can keep an atomic replacement delete-pending.
		for wait := time.Millisecond; wait <= 128*time.Millisecond; wait *= 2 {
			for _, suffix := range []string{".apps", ".health", ".activity", ".plugins", ".network"} {
				os.Remove(s.file + suffix)
			}
			if err := os.Remove(filepath.Dir(s.file)); err == nil || os.IsNotExist(err) {
				break
			}
			time.Sleep(wait)
		}
	})
	return s
}
func TestAppProtocol(t *testing.T) {
	fixtures := map[string]string{
		"gatus": `[{"results":[{"success":false},{"success":true}]}]`,
		"ntfy":  `{"healthy":true}`, "syncthing": `{"uptime":60,"alloc":100}`, "upsnap": `{"totalItems":5}`, "beszel": `{"totalItems":1,"items":[{"status":"up"}]}`,
		"healthchecks": `{"checks":[{"status":"up"}]}`, "dozzle": "OK", "forgejo": `{"version":"9.0"}`,
		"speedtest": `{"data":[{"ping":31,"download_bits":20000000,"upload_bits":8000000}]}`, "diun": `{"event":"message","message":"do not share"}`,
		"victorialogs": `{"total":"12"}`, "adguard": `{"protection_enabled":true}`, "changedetection": `{"id":{"paused":true}}`,
		"readeck": `[]`, "vaultwarden": `"now"`, "ai": `{"data":[]}`,
	}
	actions := map[string]string{"ntfy": "/", "nodered": "/test", "readeck": "/api/bookmarks", "upsnap": "/api/upsnap/wake/target", "olivetin": "/olivetin.api.v1.OliveTinApiService/StartAction", "backrest": "/v1.Backrest/Backup"}
	if len(catalog) < 25 || len(catalog) != len(appTypes) {
		t.Fatal("lost a connector")
	}
	for _, kind := range catalog {
		t.Run(kind.ID, func(t *testing.T) {
			var count atomic.Int32
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				run := count.Add(1) > 1
				key := r.Header.Get("Authorization") + r.Header.Get("X-API-Key")
				if (key != "") != (kind.Auth != "" && (run || kind.Read != "")) {
					t.Error("credentials sent to wrong endpoint")
				}
				if run {
					b, _ := io.ReadAll(r.Body)
					if r.URL.Path != actions[kind.ID] || kind.ID != "upsnap" && (r.Method != "POST" || !json.Valid(b)) {
						t.Error("action contract", r.URL.Path)
					}
					io.WriteString(w, `{"id":"ok"}`)
					return
				}
				if kind.Read != "" {
					if r.URL.RequestURI() != strings.ReplaceAll(kind.Read, "{topic}", "target") {
						t.Error("check URL", r.URL.RequestURI())
					}
					io.WriteString(w, fixtures[kind.ID])
				} else {
					io.WriteString(w, "<html>test</html>")
				}
			}))
			defer ts.Close()
			c := connection{Label: "local", Base: ts.URL, Kind: kind.ID}
			if kind.Param != "" {
				c.Param = "target"
			}
			if kind.ID == "nodered" {
				c.Param = "/test"
			}
			if kind.Auth != "" {
				c.Secret = "x:y"
			}
			for _, run := range []bool{false, true} {
				if run && kind.Action == "" {
					continue
				}
				r := checkApp(t.Context(), 9780, c, run, "https://example.org/")
				if r.State != "ok" && r.State != "web" {
					t.Fatal(kind.ID, r)
				}
				b, _ := json.Marshal(r)
				if strings.Contains(string(b), "do not share") {
					t.Fatal("response leaked")
				}
			}
		})
	}
}
func TestAppStorageAndPermissions(t *testing.T) {
	s := sampleHub(t)
	h := s.handler()
	call := func(path string, a appCommand, priv bool, code int) string {
		b, _ := json.Marshal(a)
		r := httptest.NewRequest("POST", "http://127.0.0.1:9780/api/apps"+path, bytes.NewReader(b))
		if path == "" {
			r.Method = "GET"
		}
		r.Header.Set("X-Orbit", "1")
		if priv {
			r.Header.Set("X-Orbit-Key", s.operator)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s: %d wanted %d %s", path, w.Code, code, w.Body.String())
		}
		return w.Body.String()
	}
	c := connection{Kind: "ntfy", Label: "local", Base: "http://127.0.0.1:8378", Secret: "TOP_SECRET", Param: "abc"}
	call("/save", appCommand{Item: c}, false, 403)
	call("/save", appCommand{Item: c}, true, 200)
	if strings.Contains(call("", appCommand{}, true, 200), "TOP_SECRET") || strings.Contains(call("", appCommand{}, false, 200), "8378") {
		t.Fatal("secret exposed")
	}
	s.startApps()
	if len(s.hub.items) != 1 || s.hub.items[0].Secret != "TOP_SECRET" {
		t.Fatal("credential not persisted")
	}
	id := s.hub.items[0].ID
	call("/run", appCommand{ID: id, Confirm: true}, false, 403)
	call("/run", appCommand{ID: id}, true, 400)
	c.Base = "http://127.0.0.1:8000"
	c.Secret = ""
	call("/save", appCommand{ID: id, Item: c}, true, 400)
	call("/save", appCommand{ID: id, Item: c, Clear: true}, true, 200)
	call("/remove", appCommand{ID: id}, true, 400)
	call("/remove", appCommand{ID: s.hub.items[0].ID}, true, 200)
	if len(s.hub.list()) != 0 {
		t.Fatal("not removed")
	}
}
func TestAppBoundaries(t *testing.T) {
	for _, base := range []string{"http://127.0.0.1:9780", "file:///tmp", "javascript:alert(1)", "http://169.254.169.254/", "http://user:pass@localhost/", "http://192.168.0.1", "http://100.101.2.3", "http://[fd7a:115c:a1e0::1]", "http://host.invalid", "http://[::ffff:169.254.169.254]/", "https://x/?token=key"} {
		if okApp(connection{Label: "test", Kind: "ntfy", Base: base, Secret: "secret", Param: "alerts"}, 9780) {
			t.Fatal("accepted", base)
		}
	}
	var hit atomic.Int32
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit.Add(1) }))
	defer dest.Close()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, dest.URL, 302) }))
	defer ts.Close()
	r := checkApp(t.Context(), 9780, connection{Label: "test", Kind: "ntfy", Base: ts.URL, Secret: "key", Param: "alerts"}, false, "")
	if r.State != "redirect" || hit.Load() != 0 {
		t.Fatal("redirected")
	}
}
func BenchmarkAppPanel(b *testing.B) {
	s := sampleHub(b)
	for i := range 32 {
		c := connection{Kind: "web", Label: fmt.Sprint(i), Base: "http://127.0.0.1:9000", ID: fmt.Sprint(i)}
		s.hub.items = append(s.hub.items, c)
	}
	req := httptest.NewRequest("GET", "http://127.0.0.1:9780/api/apps", nil)
	req.Header.Set("X-Orbit-Key", s.operator)
	b.ReportAllocs()
	for b.Loop() {
		s.appsAPI(httptest.NewRecorder(), req)
	}
}
func BenchmarkAppRefresh(b *testing.B) {
	s := sampleHub(b)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `[{"results":[{"success":true}]}]`) }))
	defer ts.Close()
	c := connection{ID: "g", Kind: "gatus", Base: ts.URL, Label: "test"}
	s.hub.items = []connection{c}
	b.ReportAllocs()
	for b.Loop() {
		v := s.hub.invoke(context.Background(), c, false, "")
		if v.State != "ok" {
			b.Fatal(v)
		}
	}
}

func TestAppCoalescing(t *testing.T) {
	s := sampleHub(t)
	var calls atomic.Int32
	c := connection{ID: "id", Kind: "ntfy", Label: "local", Base: "http://127.0.0.1:1", Param: "topic"}
	h := &s.hub
	h.items = []connection{c}
	h.execute = func(context.Context, connection, bool, string) appReport {
		calls.Add(1)
		time.Sleep(3 * time.Millisecond)
		return appReport{State: "ok"}
	}
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			if h.invoke(t.Context(), c, false, "").State != "ok" {
				t.Error("lost response")
			}
		})
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatal("duplicate check", calls.Load())
	}
	for range 2 {
		h.invoke(t.Context(), c, true, "same input")
	}
	h.invoke(t.Context(), c, false, "")
	if calls.Load() != 4 {
		t.Fatal("write incorrectly cached or stale read", calls.Load())
	}
	h.mu.Lock()
	h.reads[c.ID].expires = time.Now().Add(-time.Second)
	h.mu.Unlock()
	h.invoke(t.Context(), c, false, "")
	if calls.Load() != 5 {
		t.Fatal("expired snapshot reused")
	}
}

func TestAppDiscardStaleRead(t *testing.T) {
	s := sampleHub(t)
	h := &s.hub
	c := connection{Kind: "ntfy", ID: "mock", Label: "local", Param: "reports"}
	h.items = []connection{c}
	started, finish := make(chan struct{}), make(chan struct{})
	h.execute = func(_ context.Context, _ connection, write bool, _ string) appReport {
		if !write {
			close(started)
			<-finish
		}
		return appReport{State: "ok"}
	}
	result := make(chan appReport, 1)
	go func() { result <- h.invoke(t.Context(), c, false, "") }()
	<-started
	h.invoke(t.Context(), c, true, "fixture")
	close(finish)
	if (<-result).State == "ok" || len(h.reports) > 0 {
		t.Fatal("published stale result")
	}
}
