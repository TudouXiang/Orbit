package orbit

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Windows can briefly report a non-empty directory after an atomic rename
// or an executable scan. Retry only our private fixture, after later cleanup
// hooks have stopped their workers. TempDir still checks the final result.
func fixtureDir(t testing.TB) string {
	t.Helper()
	dir := t.TempDir()
	if runtime.GOOS == "windows" {
		t.Cleanup(func() {
			for delay := time.Millisecond; delay <= time.Second; delay *= 2 {
				if os.RemoveAll(dir) == nil {
					return
				}
				time.Sleep(delay)
			}
		})
	}
	return dir
}

func TestDashboardBoundaries(t *testing.T) {
	app := Server{port: 9780, file: filepath.Join(fixtureDir(t), "test.json")}
	handler := app.handler()
	for _, tc := range []struct {
		host, origin, key string
		want              int
	}{
		{"localhost:9780", "http://localhost:9780", "1", 400},
		{"127.0.0.1:9780", "http://other.example", "1", 403},
		{"other.example:9780", "", "1", 403},
		{"127.0.0.1:9780", "", "", 403},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "http://"+tc.host+"/api/action", nil)
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("X-Orbit", tc.key)
		handler.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("got %d, wanted %d", w.Code, tc.want)
		}
	}
	app.password = "test"
	for _, login := range []bool{true, false} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "http://localhost:9780/", nil)
		if login {
			r.SetBasicAuth("orbit", "test")
		}
		handler.ServeHTTP(w, r)
		if (login && w.Code != 200) || (!login && w.Code != 401) {
			t.Errorf("login=%v code=%d", login, w.Code)
		}
	}
}

func TestSavedServices(t *testing.T) {
	app := Server{port: 9780, file: filepath.Join(fixtureDir(t), "test.json")}
	handler := app.handler()
	request := func(a Action, want int) {
		t.Helper()
		data, _ := json.Marshal(a)
		r := httptest.NewRequest("POST", "http://127.0.0.1:9780/api/action", bytes.NewBuffer(data))
		r.Header.Set("X-Orbit", "1")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("got %d, want %d: %s", w.Code, want, w.Body.String())
		}
	}
	v := Service{Name: "Example", Icon: "server", Port: 8080, Protocol: "http", Remote: 8443}
	request(Action{Action: "save", Service: v}, http.StatusOK)
	request(Action{Action: "save", Service: v}, 400)
	for _, p := range []int{0, 9780, 65536} {
		bad := v
		bad.Port = p
		request(Action{Action: "save", Service: bad}, 400)
	}
	request(Action{Action: "unmount", Port: v.Port, Service: v}, 400)
	request(Action{Action: "start", Port: v.Port, Service: v}, 400)
	updated := v
	updated.Name = "服务"
	request(Action{Action: "save", Port: v.Port, Service: updated}, 200)
	request(Action{Action: "remove", Port: v.Port, Service: v}, 400)
	restored := Server{file: app.file}
	if err := restored.load(); err != nil || len(restored.config.Services) != 1 || restored.config.Services[0] != updated {
		t.Fatal("configuration did not persist")
	}
	app.config.Mounts = []Mount{{Local: v.Port, Remote: v.Remote, DNS: "test.ts.net"}}
	request(Action{Action: "remove", Port: v.Port, Service: updated}, 400)
	other := updated
	other.Protocol = "tcp"
	request(Action{Action: "save", Port: v.Port, Service: other}, 400)
	app.config.Mounts = nil
	request(Action{Action: "remove", Port: v.Port, Service: updated}, 200)
	if len(app.config.Services) != 0 {
		t.Fatal("did not remove")
	}
}

func TestServiceInventory(t *testing.T) {
	items, err := listUnits()
	if err != nil {
		t.Skip(err)
	}
	for _, item := range items {
		if !validUnit(item.Name) || (item.State != "running" && item.State != "unknown" && item.State != "stopped") {
			t.Error(item)
		}
	}
}
