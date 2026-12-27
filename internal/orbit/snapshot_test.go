package orbit

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestSnapshotExpiryManualRefreshAndRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c snapshotCache
		var n int
		collect := func() ([]byte, error) {
			n++
			if n == 4 {
				return nil, errors.New("unavailable")
			}
			return []byte(strconv.Itoa(n)), nil
		}
		check := func(query string, status int, body string) {
			t.Helper()
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", "/api/state"+query, nil)
			c.serve(w, r, 2*time.Second, collect)
			if w.Code != status || w.Body.String() != body {
				t.Fatalf("%s: got %d %q, want %d %q", query, w.Code, w.Body.String(), status, body)
			}
		}
		check("", http.StatusOK, "1")
		time.Sleep(time.Second)
		check("", http.StatusOK, "1")
		check("?fresh=1", http.StatusOK, "2")
		time.Sleep(2 * time.Second)
		check("", http.StatusOK, "3")
		check("?fresh=1", http.StatusServiceUnavailable, "unavailable\n")
		check("", http.StatusOK, "5")
	})
}

func TestSnapshotSharedRefreshAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c snapshotCache
		var n atomic.Int32
		release := make(chan struct{})
		collect := func() ([]byte, error) {
			n.Add(1)
			<-release
			return []byte("ok"), nil
		}
		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			if _, err := c.get(ctx, false, time.Second, collect); !errors.Is(err, context.Canceled) {
				t.Errorf("canceled client got %v", err)
			}
		}()
		synctest.Wait()
		for i := range 32 {
			go func() {
				data, err := c.get(t.Context(), i%2 == 0, time.Second, collect)
				if err != nil || string(data.raw) != "ok" {
					t.Errorf("got %v, %v", data, err)
				}
			}()
		}
		synctest.Wait()
		cancel()
		synctest.Wait()
		close(release)
		synctest.Wait()
		if n.Load() != 1 {
			t.Errorf("expected one collection, got %d", n.Load())
		}
	})
}

func TestSnapshotWriteDuringCollection(t *testing.T) {
	app := Server{file: filepath.Join(fixtureDir(t), "services.json")}
	v := Service{Name: "before", Port: 8000, Protocol: "http", Remote: 8443}
	app.config.Services = []Service{v}
	synctest.Test(t, func(t *testing.T) {
		started, release := make(chan struct{}), make(chan struct{})
		collect := func() ([]byte, error) {
			cfg := app.currentConfig()
			if cfg.Services[0].Name == "before" {
				close(started)
				<-release
			}
			return []byte(cfg.Services[0].Name), nil
		}
		check := func(c *snapshotCache, want string) {
			t.Helper()
			data, err := c.get(t.Context(), false, time.Minute, collect)
			if err != nil || string(data.raw) != want {
				t.Errorf("got %v, %v, want %s", data, err, want)
			}
		}
		app.units.get(t.Context(), false, time.Minute, func() ([]byte, error) {
			return []byte("before"), nil
		})
		go check(&app.states, "after")
		<-started
		v.Name = "after"
		if err := app.mutate(Action{Action: "save", Port: v.Port, Service: v}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		check(&app.units, "after")
		check(&app.states, "after")
		close(release)
		synctest.Wait()
		check(&app.states, "after")
	})
}

func TestSnapshotFailedEditPreservesConfig(t *testing.T) {
	// Renaming a file over the directory must fail.
	app := Server{file: fixtureDir(t)}
	v := Service{Name: "before", Port: 8000, Protocol: "http", Remote: 8443}
	app.config.Services = []Service{v}
	old := app.currentConfig()
	v.Name = "after"
	if app.mutate(Action{Action: "save", Port: v.Port, Service: v}) == nil {
		t.Fatal("save unexpectedly succeeded")
	}
	if old.Services[0].Name != "before" || app.currentConfig().Services[0].Name != "before" || len(app.currentConfig().Events) != 0 {
		t.Fatal("failed edit leaked into published data")
	}
}

func TestEditAgainstStaleService(t *testing.T) {
	app := Server{file: filepath.Join(fixtureDir(t), "services.json")}
	v := Service{Name: "before", Port: 8000, Protocol: "http", Remote: 8443}
	app.config.Services = []Service{v}
	update := Action{Action: "save", Port: v.Port, Service: v, Previous: &v}
	update.Service.Name = "saved"
	if err := app.mutate(update); err != nil {
		t.Fatal(err)
	}
	update.Service.Name = "stale"
	if app.mutate(update) == nil {
		t.Fatal("stale edit was accepted")
	}
	cfg := app.currentConfig()
	if cfg.Services[0].Name != "saved" || len(cfg.Events) != 1 {
		t.Fatal("stale edit changed published data")
	}
}

func TestCompressedSnapshot(t *testing.T) {
	var cache snapshotCache
	raw := bytes.Repeat([]byte("sample"), 1024)
	n := 0
	for _, enc := range []string{"", "gzip", "gzip", "identity"} {
		req := httptest.NewRequest("GET", "/api/state", nil)
		req.Header.Set("Accept-Encoding", enc)
		w := httptest.NewRecorder()
		cache.serve(w, req, time.Minute, func() ([]byte, error) { n++; return raw, nil })
		data := w.Body.Bytes()
		if enc == "gzip" {
			if len(data) >= len(raw) || w.Header().Get("Content-Encoding") != "gzip" {
				t.Fatal("no compression")
			}
			g, err := gzip.NewReader(w.Body)
			if err != nil {
				t.Fatal(err)
			}
			data, err = io.ReadAll(g)
			g.Close()
			if err != nil {
				t.Fatal(err)
			}
		}
		if n != 1 || !bytes.Equal(data, raw) {
			t.Fatal("wrong response or unnecessary collection")
		}
	}
}
