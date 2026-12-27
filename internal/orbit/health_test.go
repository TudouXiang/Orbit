package orbit

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func watchEnv(t testing.TB) (*Server, []Service) {
	s := sampleHub(t)
	svcs := []Service{
		{Name: "fixture", Protocol: "http", Port: 29173, Remote: 29173, Unit: "fixture.service"},
		{Name: "dependency", Protocol: "tcp", Port: 29174, Remote: 29174},
		{Name: "independent", Protocol: "http", Port: 29175, Remote: 29175},
	}
	s.config.Services = svcs
	d := &s.health
	d.file = s.file + ".health"
	d.readings = map[string]healthReading{}
	d.state = func(Service) string { return "running" }
	d.evidence = func(context.Context, string, time.Time) []string { return []string{"private - test event"} }
	d.stats = func() Metrics { return Metrics{CPU: 11, Disk: 91} }
	d.recover = func(a Action) error { t.Fatal("unexpected recovery"); return nil }
	d.dial = func(context.Context, int) bool { return false }
	return s, svcs
}
func TestHealthLifecycle(t *testing.T) {
	s, v := watchEnv(t)
	d := &s.health
	id, err := s.changeRule(watchRule{Service: v[0], Heal: true}, "save")
	if err != nil {
		t.Fatal(err)
	}
	up := false
	d.dial = func(context.Context, int) bool { return up }
	attempts := 0
	d.recover = func(a Action) error {
		if a.Service != v[0] || a.Action != "restart" || !d.allowed(id, v[0], s.config) {
			t.Error("wrong target")
		}
		attempts++
		return nil
	}
	now := time.Unix(1800000000, 0)
	tick := func() { s.healthTick(t.Context(), now); now = now.Add(15 * time.Second) }
	tick()
	if len(d.book.Cases) > 0 || attempts != 0 {
		t.Fatal("transient failure caused action")
	}
	tick()
	if len(d.book.Cases) != 1 || attempts != 0 {
		t.Fatal("missing incident")
	}
	tick()
	if attempts != 1 {
		t.Fatal("did not recover")
	}
	for range 26 {
		tick()
	}
	if attempts != 2 || d.readings[id].State != "cooldown" {
		t.Fatal("retry cap", attempts)
	}
	up = true
	tick()
	x := d.book.Cases[0]
	if len(x.Evidence) < 4 || x.End == 0 || len(x.Samples) < 3 || len(x.Hints) < 2 {
		t.Fatalf("lacking context %+v", x)
	}
	for _, v := range []string{"fixture", "private", "29173"} {
		if strings.Contains(anonymized(x), v) {
			t.Fatal("disclosed evidence", v)
		}
	}
	if d.annotate(x.ID, "updated local setting", false) != nil {
		t.Fatal("note")
	}
	var disk healthBook
	if readPrivate(d.file, &disk) != nil || disk.Cases[0].Note != "updated local setting" {
		t.Fatal("note not persisted")
	}
	up = false
	tick()
	tick()
	if len(d.similar(d.book.Cases[0])) != 1 {
		t.Fatal("missing prior knowledge")
	}
	d.manual(Action{Action: "stop", Service: v[0]})
	tick()
	if !d.book.Rules[0].Paused || d.allowed(id, v[0], s.config) || attempts != 2 {
		t.Fatal("manual stop did not pause recovery")
	}
	if err := d.clear(x.ID); err != nil {
		t.Fatal(err)
	}
}
func TestHealthDependencies(t *testing.T) {
	s, v := watchEnv(t)
	if _, e := s.changeRule(watchRule{Service: v[1], Heal: true}, "save"); e == nil {
		t.Fatal("arbitrary process enabled")
	}
	id, e := s.changeRule(watchRule{Service: v[0], Parent: v[1], Heal: true}, "save")
	if e != nil {
		t.Fatal(e)
	}
	if _, e := s.changeRule(watchRule{Service: v[1], Parent: v[2]}, "save"); e != nil {
		t.Fatal(e)
	}
	if _, e := s.changeRule(watchRule{Service: v[2], Parent: v[0]}, "save"); e == nil {
		t.Fatal("cycle")
	}
	now := time.Now()
	for i := range 6 {
		s.healthTick(t.Context(), now.Add(time.Duration(i)*15*time.Second))
	}
	if !strings.Contains(s.health.readings[id].Trouble, "依赖") {
		t.Fatal("unavailable dependency not detected")
	}
	s.config.Services = slices.Clone(v)
	s.config.Services[0].Unit = "changed.service"
	for i := range 6 {
		s.healthTick(t.Context(), now.Add(time.Duration(i+6)*15*time.Second))
	}
	if !strings.Contains(s.health.readings[id].Trouble, "已改变") {
		t.Fatal("configuration drift")
	}
}
func TestHealthAPIAndAI(t *testing.T) {
	s, v := watchEnv(t)
	_, err := s.changeRule(watchRule{Service: v[0]}, "save")
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		s.healthTick(t.Context(), time.Now().Add(time.Duration(i)*15*time.Second))
	}
	id := s.health.book.Cases[0].ID
	h := s.handler()
	call := func(path string, cmd *diagCommand, auth bool, want int) string {
		method := "GET"
		if cmd != nil {
			method = "POST"
		}
		b, _ := json.Marshal(cmd)
		req := httptest.NewRequest(method, "http://127.0.0.1:9780/api/health"+path, strings.NewReader(string(b)))
		req.Header.Set("X-Orbit", "1")
		if auth {
			req.Header.Set("X-Orbit-Key", s.operator)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("got %d %s want %d", w.Code, w.Body, want)
		}
		return w.Body.String()
	}
	call("/case?id="+id, nil, false, 403)
	if strings.Contains(call("", nil, false, 200), "private") {
		t.Fatal("leaked logs")
	}
	if !strings.Contains(call("/case?id="+id, nil, true, 200), "private") {
		t.Fatal("missing evidence")
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Messages []struct{ Content string } }
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer key" || json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Messages) != 1 || body.Messages[0].Content != "reviewed" {
			t.Error("unexpected AI input")
		}
		fmt.Fprint(w, `{"choices":[{"message":{"content":"mock answer"}}]}`)
	}))
	defer ts.Close()
	ai, err := s.editApp(appCommand{Item: connection{Kind: "ai", Label: "local", Base: ts.URL + "/v1", Secret: "key", Param: "test"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	cmd := &diagCommand{Op: "analyze", ID: id, Text: "reviewed", Client: ai}
	call("", cmd, true, 400)
	cmd.Confirm = true
	call("", cmd, false, 403)
	if !strings.Contains(call("", cmd, true, 200), "mock answer") {
		t.Fatal("no AI response")
	}
	if !strings.Contains(call("/case?id="+id, nil, true, 200), "mock answer") {
		t.Fatal("analysis not stored")
	}
}
func BenchmarkHealthRound(b *testing.B) {
	s, _ := watchEnv(b)
	s.config.Services = nil
	for i := range 24 {
		v := Service{Port: 31001 + i, Name: "managed endpoint", Remote: 31001 + i, Protocol: "http"}
		s.config.Services = append(s.config.Services, v)
		s.health.book.Rules = append(s.health.book.Rules, watchRule{ID: fmt.Sprint(i), Service: v})
	}
	s.health.dial = func(context.Context, int) bool { time.Sleep(2 * time.Millisecond); return true }
	b.ReportAllocs()
	for b.Loop() {
		s.healthTick(b.Context(), time.Now())
	}
}

func TestHealthRoundIsolation(t *testing.T) {
	s, v := watchEnv(t)
	d := &s.health
	id, err := s.changeRule(watchRule{Service: v[0], Parent: v[1], Heal: true}, "save")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.changeRule(watchRule{Service: v[2], Parent: v[1]}, "save"); err != nil {
		t.Fatal(err)
	}
	var count atomic.Int32
	up := false
	d.dial = func(_ context.Context, p int) bool {
		if p == v[1].Port {
			count.Add(1)
			return up
		}
		return false
	}
	now := time.Now()
	tick := func() { s.healthTick(t.Context(), now); now = now.Add(15 * time.Second) }
	tick()
	tick()
	tick()
	if count.Load() != 3 || d.allowed(id, v[0], s.config) {
		t.Fatal("shared dependency probed twice or recovery authorized")
	}
	up = true
	tick()
	if d.readings[id].Streak != 1 {
		t.Fatal("dependency outage counted as direct failures")
	}
	tick()
	attempts := 0
	d.recover = func(Action) error { attempts++; return nil }
	tick()
	if attempts != 1 || !d.allowed(id, v[0], s.config) {
		t.Fatal("healthy dependency did not enable recovery")
	}
	s.config.Services = slices.Clone(v)
	s.config.Services[1].Name = "replaced"
	if d.allowed(id, v[0], s.config) {
		t.Fatal("recovery authorized against replaced dependency")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	before := d.readings[id]
	s.healthTick(ctx, now)
	if d.readings[id] != before {
		t.Fatal("cancel counted as failed probe")
	}
}

func TestHealthPauseDuringEvidence(t *testing.T) {
	s, v := watchEnv(t)
	c := connection{ID: "target", Kind: "ntfy", Label: "alerts"}
	s.hub.items = []connection{c}
	s.hub.execute = func(context.Context, connection, bool, string) appReport {
		t.Fatal("sent stale notification")
		return appReport{}
	}
	id, err := s.changeRule(watchRule{Service: v[0], Notify: c.ID}, "save")
	if err != nil {
		t.Fatal(err)
	}
	s.health.evidence = func(context.Context, string, time.Time) []string {
		if _, err := s.changeRule(watchRule{ID: id}, "pause"); err != nil {
			t.Fatal(err)
		}
		return nil
	}
	now := time.Now()
	s.healthTick(t.Context(), now)
	s.healthTick(t.Context(), now.Add(time.Minute))
	if !s.health.book.Rules[0].Paused {
		t.Fatal("missing pause")
	}
}

func TestHealthResources(t *testing.T) {
	s, v := watchEnv(t)
	for _, r := range []watchRule{{Resource: "memory", Limit: 0}, {Resource: "other", Limit: 1}, {Resource: "disk", Limit: 90, Heal: true}, {Resource: "cpu", Limit: 95, Parent: v[0]}} {
		if _, err := s.changeRule(r, "save"); err == nil {
			t.Fatal("invalid resource accepted")
		}
	}
	d := &s.health
	d.dial = func(context.Context, int) bool { t.Error("resource used network"); return false }
	for _, k := range []string{"memory", "cpu", "disk"} {
		if _, err := s.changeRule(watchRule{Resource: k, Limit: 90}, "save"); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	calls := 0
	d.stats = func() Metrics { calls++; return Metrics{Memory: 90, CPU: 97, Disk: 12} }
	tick := func() { s.healthTick(t.Context(), now); now = now.Add(15 * time.Second) }
	tick()
	if len(d.book.Cases) != 0 {
		t.Fatal("transient warning")
	}
	tick()
	if calls != 2 || len(d.book.Cases) != 2 {
		t.Fatal("wrong sample or incident count", calls, len(d.book.Cases))
	}
	d.stats = func() Metrics { return Metrics{CPU: 32, Memory: 55} }
	tick()
	for _, v := range d.book.Cases {
		if v.End == 0 || v.Port != 0 || v.Closed != "已恢复" || strings.Contains(anonymized(v), "端口连续") {
			t.Fatal(v)
		}
	}
}

func BenchmarkResourceChecks(b *testing.B) {
	s, _ := watchEnv(b)
	rules := []watchRule{{Resource: "cpu", Limit: 90}, {Resource: "memory", Limit: 90}, {Resource: "disk", Limit: 90}}
	p := vitalPoint{CPU: 27, Memory: 53, Disk: 21}
	b.ReportAllocs()
	for b.Loop() {
		if len(s.health.checkAll(b.Context(), rules, s.config, p)) != 3 {
			b.Fatal("checks")
		}
	}
}
