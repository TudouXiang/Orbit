package orbit

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testJobs(t *testing.T) *Server {
	t.Helper()
	s := &Server{file: filepath.Join(fixtureDir(t), "services.json"), operator: "operator", port: 9780}
	s.startApps()
	t.Cleanup(s.startJobs())
	return s
}

func jobPOST(s *Server, path string, a jobAction, operator bool) *httptest.ResponseRecorder {
	raw, _ := json.Marshal(a)
	req := httptest.NewRequest("POST", "http://127.0.0.1:9780/api/jobs/"+path, strings.NewReader(string(raw)))
	if operator {
		req.Header.Set("X-Orbit-Key", "operator")
	}
	w := httptest.NewRecorder()
	s.jobsAPI(w, req)
	return w
}

func TestJobsNext(t *testing.T) {
	now := time.Date(2026, 12, 27, 8, 45, 0, 0, time.Local)
	for _, tc := range []struct {
		job  jobTask
		wait time.Duration
	}{
		{jobTask{Repeat: "daily", At: "09:00"}, 15 * time.Minute},
		{jobTask{Repeat: "daily", At: "08:45"}, 24 * time.Hour},
		{jobTask{Repeat: "weekly", Weekday: 1, At: "08:45"}, 24 * time.Hour},
		{jobTask{Repeat: "weekly", Weekday: 0, At: "08:45"}, 7 * 24 * time.Hour},
		{jobTask{Repeat: "interval", Minutes: 3}, 3 * time.Minute},
	} {
		if got := tc.job.nextTime(now).Sub(now); got != tc.wait {
			t.Errorf("got %v expected %v", got, tc.wait)
		}
	}
	for _, bad := range []jobTask{{Repeat: "weekly", Weekday: 7, At: "12:00"}, {Repeat: "daily", At: "25:00"}, {Repeat: "interval", Minutes: 0}} {
		if !bad.nextTime(now).IsZero() {
			t.Fatal("invalid schedule accepted")
		}
	}
}

func awaitJob(t *testing.T, m *jobManager) jobEvent {
	t.Helper()
	deadline := time.Now().Add(7 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		if len(m.active) == 0 && len(m.book.History) > 0 {
			event := m.book.History[0]
			m.mu.Unlock()
			return event
		}
		m.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("task did not finish")
	return jobEvent{}
}

func TestJobsClaims(t *testing.T) {
	s := testJobs(t)
	msg := "fixture-secret-message"
	s.hub.items = []connection{{ID: "app", Label: "Test", Base: "http://127.0.0.1:9856", Kind: "ntfy", Param: "local"}}
	var calls atomic.Int32
	block := make(chan struct{})
	entered := make(chan struct{}, 2)
	s.hub.execute = func(ctx context.Context, c connection, run bool, text string) appReport {
		if !run || text != msg {
			t.Error("wrong message")
		}
		calls.Add(1)
		entered <- struct{}{}
		select {
		case <-block:
		case <-ctx.Done():
		}
		return appReport{State: "ok"}
	}
	task := jobTask{Name: "fixture", Kind: "ntfy", Target: "app", Message: msg, Repeat: "interval", Minutes: 5}
	for _, path := range []string{"run", "toggle", "remove", "save", "capture", "preview", "restore"} {
		if jobPOST(s, path, jobAction{Job: task}, false).Code != 403 {
			t.Fatal("unauthenticated write", path)
		}
	}
	task.Enabled = true
	if jobPOST(s, "save", jobAction{Job: task}, true).Code != 400 {
		t.Fatal("unconfirmed enable")
	}
	task.Enabled = false
	if jobPOST(s, "save", jobAction{Job: task}, true).Code != 200 {
		t.Fatal("save")
	}
	m := &s.jobs
	if strings.Contains(string(m.overview()), msg) {
		t.Fatal("message returned by summary")
	}
	read := func() jobTask { m.mu.Lock(); defer m.mu.Unlock(); return m.book.Tasks[0] }
	old := read()
	if old.Next != 0 || old.Enabled {
		t.Fatal("not off by default")
	}
	if err := s.changeTask("toggle", jobAction{ID: old.ID, Enable: true, Confirm: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.startTask(old.ID, true); err == nil {
		t.Fatal("stale ID accepted")
	}
	id := read().ID
	m.mu.Lock()
	m.book.Tasks[0].Next = time.Now().Unix() - 1
	m.signal()
	m.mu.Unlock()
	select {
	case <-entered:
	case <-time.After(4 * time.Second):
		t.Fatal("scheduler missed due task")
	}
	if read().Next <= time.Now().Unix() {
		t.Fatal("next occurrence not reserved")
	}
	if s.startTask(id, true) == nil || s.changeTask("remove", jobAction{ID: id, Confirm: true}) == nil {
		t.Fatal("active task was changed")
	}
	close(block)
	ev := awaitJob(t, m)
	if ev.Manual || ev.State != "ok" || calls.Load() != 1 {
		t.Fatal(ev)
	}
	if s.startTask(id, true) == nil {
		t.Fatal("duplicate accepted")
	}
	if strings.Contains(string(m.overview()), msg) {
		t.Fatal("history contains private message")
	}
	s.hub.mu.Lock()
	s.hub.items = nil
	s.hub.mu.Unlock()
	if _, err := s.executeTask(t.Context(), task); err == nil || calls.Load() != 1 {
		t.Fatal("stale connection used")
	}
}

func TestJobsHeartbeatAndApps(t *testing.T) {
	s := testJobs(t)
	const id = "70cb9c0b-a27d-42a7-9cb8-3282f2b9cfe8"
	var requests atomic.Int32
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/ping/"+id || r.Method != "POST" || r.ContentLength > 0 || r.Header.Get("Authorization") != "" {
			t.Error("invalid ping")
		}
		w.WriteHeader(200)
	}))
	defer local.Close()
	heartbeat := jobTask{Name: "test", Kind: "heartbeat", PingURL: local.URL + "/ping/" + id, Repeat: "daily", At: "09:00"}
	if err := s.changeTask("save", jobAction{Job: heartbeat}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(s.jobs.overview()), id) {
		t.Fatal("ping URL leaked")
	}
	if _, err := s.executeTask(t.Context(), heartbeat); err != nil || requests.Load() != 1 {
		t.Fatal(err)
	}
	for _, bad := range []string{"https://hc-ping.com/foo", "http://hc-ping.com/" + id, local.URL + "/api/action", local.URL + "/ping/" + id + "?extra", "http://127.0.0.1:9780/ping/" + id} {
		if heartbeatTarget(bad, s.port) {
			t.Fatal("bad target", bad)
		}
	}
	if !heartbeatTarget("https://hc-ping.com/"+id, s.port) {
		t.Fatal("expected hosted URL support")
	}
	certServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("certificate task made an HTTP request") }))
	defer certServer.Close()
	s.hub.items = []connection{
		{ID: "notify", Label: "Push", Base: local.URL, Kind: "ntfy", Param: "test"},
		{ID: "backup", Label: "Repo", Base: local.URL, Kind: "backrest", Param: "plan-1"},
		{ID: "https", Label: "TLS", Base: certServer.URL, Kind: "ntfy", Param: "test", Secret: "private"},
	}
	var sends int
	s.hub.execute = func(ctx context.Context, c connection, run bool, text string) appReport {
		if run {
			sends++
			return appReport{State: "ok"}
		}
		return appReport{State: "ok", Expires: time.Now().Add(time.Hour).Unix()}
	}
	for _, kind := range []string{"backrest", "check", "certificate"} {
		task := jobTask{Kind: kind, Target: "https", Notify: "notify", Days: 14}
		if kind == "backrest" {
			task.Target = "backup"
			task.Notify = ""
		}
		_, err := s.executeTask(t.Context(), task)
		if (kind == "certificate") != (err != nil) {
			t.Fatal(kind, err)
		}
	}
	if sends != 2 {
		t.Fatal("incorrect write count", sends)
	}
}

func TestJobsWorkspace(t *testing.T) {
	s := testJobs(t)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	s.config = Config{Services: []Service{{Name: "local", Port: port}}, Workspaces: []Workspace{{ID: "test", Name: "test", Steps: []Step{{Port: port, Open: true}}}}}
	if _, err = s.executeTask(t.Context(), jobTask{Kind: "workspace", Target: "test"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.executeTask(t.Context(), jobTask{Kind: "workspace", Target: "stale"}); err == nil {
		t.Fatal("stale workspace accepted")
	}
}

func TestJobsSnapshotRestore(t *testing.T) {
	s := testJobs(t)
	svc := func(port int) Service {
		return Service{Name: strconv.Itoa(port), Port: port, Remote: port, Protocol: "http", Icon: "server"}
	}
	s.config = Config{Services: []Service{svc(8101), svc(8102), svc(8103), svc(8104), svc(8105), svc(8106)},
		Programs:   map[string]Program{"managed": {Executable: "credential"}},
		Mounts:     []Mount{{Local: 8104, Remote: 8104, DNS: "protected.invalid"}},
		Workspaces: []Workspace{{ID: "mixed", Name: "mixed", Steps: []Step{{Port: 8103}, {Port: 8105}}}, {ID: "plain", Name: "plain", Steps: []Step{{Port: 8101}}}}}
	s.config.Services[1].Managed = "managed"
	s.config.Services[2].Unit = "sensitive"
	s.config.Services[5].Path = "/?secret=private"
	if err := s.captureJobs("test"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(s.file + ".snapshots")
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"credential", "protected.invalid", "secret=private", "sensitive", "mixed"} {
		if strings.Contains(string(data), secret) {
			t.Fatal("archive contains private configuration")
		}
	}
	a := s.jobs.archives[0]
	if a.Count != 1 || a.Scenes != 1 || a.Protected != 5 {
		t.Fatal(a)
	}
	s.config.Services[0].Name = "edited"
	s.config.Services[2].Name = "system-changed"
	s.config.Services = append(s.config.Services, svc(8111))
	s.config.Workspaces = s.config.Workspaces[:1]
	preview, err := s.restoreJobs(a.ID, "", false)
	if err != nil || len(preview.Changes) != 3 {
		t.Fatal(preview, err)
	}
	s.config.Services[0].Name = "raced"
	if _, err = s.restoreJobs(a.ID, preview.Revision, true); err == nil {
		t.Fatal("stale restore applied")
	}
	preview, err = s.restoreJobs(a.ID, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.restoreJobs(a.ID, preview.Revision, true); err != nil {
		t.Fatal(err)
	}
	now := s.currentConfig()
	if len(now.Services) != 6 || !slices.Contains(now.Services, svc(8101)) || len(now.Workspaces) != 2 || len(s.jobs.archives) != 2 || len(now.Mounts) != 1 || now.Programs["managed"].Executable != "credential" {
		t.Fatal("restore lost protected state")
	}
	if !slices.ContainsFunc(now.Services, func(v Service) bool { return v.Name == "system-changed" && v.Unit == "sensitive" }) {
		t.Fatal("system service changed")
	}
	before := s.jobs.archives[0]
	p, err := s.restoreJobs(before.ID, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.restoreJobs(before.ID, p.Revision, true); err != nil || len(s.currentConfig().Services) != 7 {
		t.Fatal("could not undo restore", err)
	}
}

func BenchmarkJobsOverview(b *testing.B) {
	m := jobManager{}
	for i := range 80 {
		m.book.Tasks = append(m.book.Tasks, jobTask{ID: strconv.Itoa(i), Name: fmt.Sprintf("备份计划 %d", i), Kind: "snapshot", Repeat: "daily", At: "18:00", Enabled: true, Next: 1730000000})
	}
	for i := range 120 {
		m.book.History = append(m.book.History, jobEvent{ID: strconv.Itoa(i), Task: "7", Name: "定时推送", At: 1730000000, State: "ok", Note: "消息已发送"})
	}
	b.ReportAllocs()
	for b.Loop() {
		if len(m.overview()) == 0 {
			b.Fatal("empty overview")
		}
	}
}

func TestJobsProtectedHeartbeats(t *testing.T) {
	s := testJobs(t)
	const suffix = "/ping/70cb9c0b-a27d-42a7-9cb8-3282f2b9cfe8"
	for _, host := range []string{"192.168.20.3", "10.0.10.4", "100.64.2.4", "office.local", "example.org"} {
		task := jobTask{Name: "Heartbeat", Kind: "heartbeat", PingURL: "http://" + host + suffix, Repeat: "interval", Minutes: 15}
		if err := s.changeTask("save", jobAction{Job: task}); err == nil {
			t.Fatal("accepted sensitive HTTP URL", host)
		}
		if _, err := s.executeTask(t.Context(), task); err == nil {
			t.Fatal("executed sensitive HTTP URL", host)
		}
	}
	for _, host := range []string{"http://127.0.0.1:8150", "http://[::1]:8150", "http://localhost:8150", "https://192.168.20.3", "https://checks.example.org"} {
		if !heartbeatTarget(host+suffix, s.port) {
			t.Fatal("valid endpoint rejected", host)
		}
	}
}

func TestJobsCacheInvalidation(t *testing.T) {
	s := testJobs(t)
	m := &s.jobs
	first := string(m.overview())
	if err := s.captureJobs("manual"); err != nil {
		t.Fatal(err)
	}
	second := string(m.overview())
	if first == second || !strings.Contains(second, "manual") {
		t.Fatal("snapshot not visible")
	}
	if err := s.changeTask("save", jobAction{Job: jobTask{Name: "daily", Kind: "snapshot", Repeat: "daily", At: "09:30"}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(m.overview()), "daily") {
		t.Fatal("job not visible")
	}
}

func TestJobsCertificateOnly(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	expires, err := jobCertificate(t.Context(), server.URL+"/private", 9780, roots)
	if err != nil || !expires.Equal(server.Certificate().NotAfter) {
		t.Fatal(expires, err)
	}
	if _, err := jobCertificate(t.Context(), server.URL, server.Listener.Addr().(*net.TCPAddr).Port, roots); err == nil {
		t.Fatal("management port allowed")
	}
	s := testJobs(t)
	s.hub.items = []connection{{ID: "tls", Label: "TLS", Base: server.URL, Kind: "ntfy", Param: "private", Secret: "private"}}
	s.hub.execute = func(context.Context, connection, bool, string) appReport {
		t.Error("certificate check used tool API")
		return appReport{}
	}
	if _, err := s.executeTask(t.Context(), jobTask{Kind: "certificate", Target: "tls", Days: 10}); err == nil {
		t.Fatal("untrusted TLS accepted")
	}
	if hits.Load() != 0 || len(s.hub.reads) != 0 || len(s.hub.reports) != 0 {
		t.Fatal("unexpected HTTP interaction or app cache entry")
	}
}

func TestJobsRestoredSceneIdentity(t *testing.T) {
	s := testJobs(t)
	v := Service{Name: "Demo", Port: 9201, Remote: 9201, Protocol: "http", Path: "/old"}
	cfg := Config{Services: []Service{v}, Workspaces: []Workspace{{ID: "previous", Name: "Demo", Steps: []Step{{Port: 9201}}}}}
	snap := jobSnapshot(cfg, "capture")
	next, _, err := s.planRestore(cfg, snap)
	if err != nil || next.Workspaces[0].ID != "previous" {
		t.Fatal("unchanged workspace identity lost")
	}
	cfg.Services[0].Path = "/new"
	next, _, err = s.planRestore(cfg, snap)
	if err != nil || next.Workspaces[0].ID == "previous" {
		t.Fatal("changed route reused old workspace identity")
	}
}
