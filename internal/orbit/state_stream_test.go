package orbit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestStateStreamAccess(t *testing.T) {
	s := Server{port: 9780, file: filepath.Join(fixtureDir(t), "services.json")}
	h := s.handler()
	query := func(path string, headers map[string]string) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/api/state/stream"+path, nil)
		req.Host = "127.0.0.1:9780"
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		h.ServeHTTP(w, req)
		return w.Code
	}
	if query("", nil) != 403 || query("", map[string]string{"X-Orbit": "1", "Sec-Fetch-Site": "cross-site"}) != 403 {
		t.Fatal("stream accepted a missing header or cross-site request")
	}
	for _, q := range []string{"?seconds=0", "?seconds=1", "?seconds=5&seconds=15", "?since=" + strings.Repeat("a", 65)} {
		if query(q, map[string]string{"X-Orbit": "1"}) != 400 {
			t.Fatal("accepted unsupported stream options", q)
		}
	}
	s.password = "fixture"
	if query("", map[string]string{"X-Orbit": "1"}) != 401 {
		t.Fatal("stream skipped panel login")
	}
	s.password = ""
	const login = "test@example.org"
	const host = "preview.example.ts.net:9780"
	if err := storePrivate(s.file+".preview", tailAccess{Host: host, Account: accountID(login)}); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/api/state/stream", nil)
	r.Host, r.RemoteAddr = host, "127.0.0.1:12345"
	for k, v := range map[string]string{"X-Orbit": "1", "X-Forwarded-Host": host, "X-Forwarded-Proto": "https", "Tailscale-User-Login": login, "Sec-Fetch-Site": "same-origin"} {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	if w.Code != 403 || w.Header().Get("X-Orbit-Preview") != "1" || w.Header().Get("X-Orbit-Stream") != "" {
		t.Fatal("preview accepted stream")
	}
	if err := storePrivate(s.file+".owner", tailAccess{Host: host, Account: accountID(login)}); err != nil {
		t.Fatal(err)
	}
	owner := s.handler()
	// Bad interval deliberately stops before collection on an authorized request.
	r.URL.RawQuery = "seconds=1"
	w = httptest.NewRecorder()
	owner.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("accepted unverified proxy")
	}
	r = r.WithContext(context.WithValue(r.Context(), servePeerKey{}, func() bool { return true }))
	w = httptest.NewRecorder()
	owner.ServeHTTP(w, r)
	if w.Code != 400 || w.Header().Get("X-Orbit-Owner") != "1" {
		t.Fatal("authorized owner did not reach interval validation")
	}
	r.Header.Set("Tailscale-User-Login", "other@example.org")
	w = httptest.NewRecorder()
	owner.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("accepted different Tailscale user")
	}
}

func TestStateStreamWireAndRotation(t *testing.T) {
	s := Server{port: 9780}
	h := s.handler()
	synctest.Test(t, func(t *testing.T) {
		publish := func(body string) {
			_, err := s.states.get(t.Context(), true, 2*time.Second, func() ([]byte, error) { return []byte(body), nil })
			if err != nil {
				t.Fatal(err)
			}
		}
		publish(`{"collectedAt":"one","ports":[1],"config":{"services":[]}}`)
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/api/state/stream?since=one&seconds=60", nil)
		r.Host = "127.0.0.1:9780"
		r.Header.Set("X-Orbit", "1")
		done := make(chan struct{})
		go func() { defer close(done); h.ServeHTTP(w, r) }()
		synctest.Wait()
		time.Sleep(16 * time.Second)
		synctest.Wait()
		publish(`{"collectedAt":"two","ports":[],"config":{"services":[]}}`)
		synctest.Wait()
		s.panel.current.Store(&panelVerifier{})
		publish(`{"collectedAt":"private","ports":[],"config":{"services":[1]}}`)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("stream not closed on login change")
		}
		// Inspect only after joining the writer. Advancing synctest's clock
		// alone does not synchronize earlier reads with later writes.
		want := ": ready\n\n: ready\n\nevent: patch\ndata: {\"collectedAt\":\"two\",\"ports\":[]}\n\n"
		if !w.Flushed || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/event-stream") || w.Body.String() != want {
			t.Fatal("unexpected stream", w.Body.String())
		}
	})
}

func TestStateStreamCoalescesDemand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const clients = 12
		var c snapshotCache
		var n, frames, ended atomic.Int32
		collect := func() ([]byte, error) {
			count := n.Add(1)
			return fmt.Appendf(nil, `{"collectedAt":"%d","ports":[1234],"config":{"services":[]}}`, count), nil
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		for i := range clients {
			req := httptest.NewRequestWithContext(t.Context(), "GET", "/api/state/stream", nil)
			if i == 0 {
				req = req.WithContext(ctx)
			}
			go func() {
				defer ended.Add(1)
				first := true
				c.stream(req, 5*time.Second, "", collect, func(kind string, body []byte) bool {
					if first && kind != "state" || !first && kind != "patch" {
						t.Error("wrong frame", kind)
					}
					first = false
					frames.Add(1)
					return true
				})
			}()
		}
		synctest.Wait()
		if frames.Load() != clients || n.Load() != 1 {
			t.Fatal("startup", frames.Load(), n.Load())
		}
		time.Sleep(6 * time.Second)
		synctest.Wait()
		if frames.Load() != clients*2 || n.Load() != 2 {
			t.Fatal("timed update", frames.Load(), n.Load())
		}
		cancel()
		synctest.Wait()
		c.invalidate()
		synctest.Wait()
		if frames.Load() != clients*3-1 || n.Load() != 3 {
			t.Fatal("write fanout", frames.Load(), n.Load())
		}
		c.stopStreams()
		synctest.Wait()
		if ended.Load() != clients {
			t.Fatal("shutdown leaked streams", ended.Load())
		}
		time.Sleep(time.Minute)
		if n.Load() != 3 {
			t.Fatal("sampled without demand")
		}
	})
}

func TestStateStreamLatestSnapshot(t *testing.T) {
	base := newSnapshot([]byte(`{"collectedAt":"a","ports":[1],"states":{"old":"running"},"config":{"events":[]}}`))
	changed := newSnapshot([]byte(`{"collectedAt":"c","ports":[],"states":{},"config":{"events":[]}}`))
	if kind, body := base.stateFrame(nil, "wrong"); kind != "state" || !bytes.Equal(body, base.raw) {
		t.Fatal("wrong base must resync")
	}
	if kind, body := changed.stateFrame(base, ""); kind != "patch" || string(body) != `{"collectedAt":"c","ports":[],"states":{}}` {
		t.Fatal("patch must replace cleared fields", string(body))
	}
	for _, raw := range []string{`{"collectedAt":"d"}`, `{"collectedAt":"e","new":"value","states":{},"config":{"events":[]}}`} {
		if kind, _ := newSnapshot([]byte(raw)).stateFrame(changed, ""); kind != "state" {
			t.Fatal("schema change must replace full state")
		}
	}
}

func streamBenchmarkSample(t testing.TB, cpu int) *snapshot {
	t.Helper()
	services := make([]Service, 500)
	for i := range services {
		services[i] = Service{Port: 14000 + i, Name: fmt.Sprintf("Service %03d", i), Remote: 14000 + i, Protocol: "http", Icon: "globe"}
	}
	body, err := json.Marshal(map[string]any{"config": Config{Services: services}, "collectedAt": fmt.Sprint(cpu), "metrics": map[string]int{"cpu": cpu}, "states": map[string]string{"example": "running"}})
	if err != nil {
		t.Fatal(err)
	}
	return newSnapshot(body)
}

func TestStateStreamWireVolume(t *testing.T) {
	old, current := streamBenchmarkSample(t, 10), streamBenchmarkSample(t, 11)
	kind, patch := current.stateFrame(old, "")
	fullGzip := len(current.gzip())
	frame := len("event: patch\ndata: \n\n") + len(patch)
	if kind != "patch" || frame >= fullGzip/10 || slices.Contains(patch, byte('\n')) {
		t.Fatal("unexpected wire volume", kind, frame, fullGzip)
	}
	t.Logf("500 services, only sample time and CPU changed: compressed state %d bytes, SSE patch %d bytes", fullGzip, frame)
}

func BenchmarkStateStream(b *testing.B) {
	base, current := streamBenchmarkSample(b, 10), streamBenchmarkSample(b, 11)
	base.stateFields()
	current.stateFields()
	b.ReportAllocs()
	for b.Loop() {
		if kind, _ := current.stateFrame(base, ""); kind != "patch" {
			b.Fatal(kind)
		}
	}
}
