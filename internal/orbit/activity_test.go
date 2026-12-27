package orbit

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestActivity(t *testing.T) {
	s := sampleHub(t)
	a := &s.activity
	a.record(connection{Kind: "ntfy", Label: "My app", Secret: "credential", Param: "private"}, appReport{State: "error", Detail: "private"})
	s.health.book.Cases = []incident{{At: 3, End: 4, Label: "demo", Cause: "absent", Note: "private", Evidence: []string{"private"}}}
	s.jobs.book.History = []jobEvent{{Name: "job", At: 1, State: "error", Note: "private"}}
	s.network.data.Sites = []netResult{{At: 8000, OK: true, Target: "Hub"}, {At: 7000, OK: false, Target: "Hub"}, {At: 6000, OK: false, Target: "Hub"}}
	s.fleet.data.Events = []Event{{Time: time.Unix(11, 0), Text: "offline"}}
	req := httptest.NewRequest("GET", "http://127.0.0.1:9780/api/activity", nil)
	req.Header.Set("X-Orbit", "1")
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatal("activity access")
	}
	req.Header.Set("X-Orbit-Key", s.operator)
	w = httptest.NewRecorder()
	s.handler().ServeHTTP(w, req)
	var v struct{ Events []deskEvent }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &v) != nil || strings.Contains(w.Body.String(), "private") || strings.Contains(w.Body.String(), "credential") || len(v.Events) != 7 {
		t.Fatal(w.Body)
	}
	for i, e := range v.Events {
		if i > 0 && e.Time.After(v.Events[i-1].Time) {
			t.Fatal("ordering")
		}
	}
	var restored activityLog
	restored.load(a.file)
	if len(restored.events) != 1 || restored.events[0].Error == "" {
		t.Fatal("missing tool audit")
	}
}
func BenchmarkActivity(b *testing.B) {
	s := sampleHub(b)
	for i := range 120 {
		s.jobs.book.History = append(s.jobs.book.History, jobEvent{Name: "job", At: int64(i), State: "ok"})
		s.fleet.data.Events = append(s.fleet.data.Events, Event{Time: time.Unix(int64(i), 0), Text: "device"})
	}
	for i := range 1344 {
		s.network.data.Sites = append(s.network.data.Sites, netResult{At: int64(300000 - i), OK: (i/4)%6 != 0, Target: fmt.Sprint(i % 4)})
	}
	req := httptest.NewRequest("GET", "http://127.0.0.1:9780/api/activity", nil)
	req.Header.Set("X-Orbit-Key", s.operator)
	b.ReportAllocs()
	for b.Loop() {
		w := httptest.NewRecorder()
		s.activityAPI(w, req)
		if w.Code != 200 || w.Body.Len() < 10000 {
			b.Fatal("incomplete feed")
		}
	}
}
