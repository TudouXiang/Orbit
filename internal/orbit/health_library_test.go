package orbit

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHealthMilestones(t *testing.T) {
	s, services := watchEnv(t)
	d := &s.health
	if _, err := s.changeRule(watchRule{Service: services[0]}, "save"); err != nil {
		t.Fatal(err)
	}
	start := time.Unix(1800000000, 0)
	for i := range 6 {
		up := i == 0 || i == 5
		d.dial = func(context.Context, int) bool { return up }
		d.stats = func() Metrics { return Metrics{CPU: float64(i + 1)} }
		now := start.Add(time.Duration(i) * 15 * time.Second)
		// A nearby dashboard sample should not displace the probe's own reading.
		d.record(vitalPoint{At: now.Unix() - 1, CPU: 88})
		s.healthTick(t.Context(), now)
	}
	var saved healthBook
	if err := readPrivate(d.file, &saved); err != nil {
		t.Fatal(err)
	}
	c := saved.Cases[0]
	stages := []string{"异常前", "首次异常", "确认异常", "持续异常", "恢复正常"}
	if len(c.Milestones) != len(stages) {
		t.Fatal(c.Milestones)
	}
	for i, idx := range []int{0, 1, 2, 4, 5} {
		m := c.Milestones[i]
		if m.Stage != stages[i] || m.At != start.Unix()+int64(idx)*15 || m.CPU != float64(idx+1) {
			t.Fatal(i, m)
		}
	}
	// On restart, the first green reading must reconcile a persisted open case.
	d.readings = map[string]healthReading{}
	d.book.Cases[0].End = 0
	d.book.Cases[0].Closed = ""
	s.healthTick(t.Context(), start.Add(5*time.Minute))
	if d.book.Cases[0].Closed != "已恢复" {
		t.Fatal("open case left behind")
	}
}

func TestHealthGuideRetention(t *testing.T) {
	s, _ := watchEnv(t)
	d := &s.health
	c := incident{ID: "a", Label: "service", Port: 1234, Cause: portUnreachable}
	d.book.Cases = []incident{c}
	cmd := diagCommand{Op: "guide", ID: c.ID, Text: "  fixed  ", Confirm: true}
	if d.changeGuide(cmd) == nil {
		t.Fatal("accepted active case")
	}
	d.book.Cases[0].End = 123
	d.book.Cases[0].Closed = "已手动停止"
	if d.changeGuide(cmd) == nil {
		t.Fatal("accepted manual stop")
	}
	d.book.Cases[0].Closed = "已恢复"
	for _, bad := range []diagCommand{
		{Op: "guide", ID: c.ID, Text: "no confirmation"},
		{Op: "guide", ID: c.ID, Confirm: true, Text: " "},
		{Op: "guide", ID: c.ID, Confirm: true, Text: strings.Repeat("文", 5001)},
	} {
		if d.changeGuide(bad) == nil {
			t.Fatal("invalid guide accepted")
		}
	}
	if err := d.changeGuide(cmd); err != nil {
		t.Fatal(err)
	}
	if err := d.clear(c.ID); err != nil {
		t.Fatal(err)
	}
	var saved healthBook
	if err := readPrivate(d.file, &saved); err != nil || len(saved.Guides) != 1 || len(saved.Cases) != 0 || saved.Guides[0].Text != "fixed" {
		t.Fatal("guide did not outlive its source", err)
	}
	c.ID = "next"
	if own, m := d.guidesFor(c); own != nil || len(m) != 1 || m[0].Text != "fixed" {
		t.Fatal(own, m)
	}
	for _, other := range []incident{{Label: c.Label, Port: 12, Cause: c.Cause}, {Label: "other", Port: c.Port, Cause: c.Cause}, {Label: c.Label, Port: c.Port, Cause: "config"}} {
		if _, m := d.guidesFor(other); len(m) != 0 {
			t.Fatal("unrelated guide", m)
		}
	}
	cmd.Text = "second"
	if err := d.changeGuide(cmd); err != nil || len(d.book.Guides) != 1 {
		t.Fatal("update", err)
	}
	oldPath := d.file
	d.file = filepath.Join(d.file, "invalid")
	cmd.Op = "remove-guide"
	if d.changeGuide(cmd) == nil || len(d.book.Guides) != 1 || d.book.Guides[0].Text != "second" {
		t.Fatal("no rollback on failure")
	}
	d.file = oldPath
	if err := d.changeGuide(cmd); err != nil || len(d.book.Guides) != 0 {
		t.Fatal("remove", err)
	}
	if d.changeGuide(cmd) == nil {
		t.Fatal("accepted stale remove")
	}
}

func TestHealthGuideAPI(t *testing.T) {
	s, _ := watchEnv(t)
	d := &s.health
	d.book.Cases = []incident{{ID: "a", Label: "service", Port: 9000, Cause: portUnreachable, End: 4, Closed: "已恢复", Note: "private note", Evidence: []string{"private logs"}}, {ID: "b", Label: "service", Port: 9000, Cause: portUnreachable}}
	h := s.handler()
	call := func(path, body string, auth bool, want int) string {
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, "http://127.0.0.1:9780/api/health"+path, strings.NewReader(body))
		req.Header.Set("X-Orbit", "1")
		if auth {
			req.Header.Set("X-Orbit-Key", s.operator)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s %d %s", method, path, w.Code, w.Body)
		}
		return w.Body.String()
	}
	cmd := `{"op":"guide","id":"a","text":"private guide","confirm":true}`
	call("/library", "", false, 403)
	call("", cmd, false, 403)
	call("/library", "", true, 200)
	call("", cmd, true, 200)
	list := call("/library", "", true, 200)
	if !strings.Contains(list, "private guide") || strings.Contains(list, "private logs") || strings.Contains(list, "private note") {
		t.Fatal(list)
	}
	if strings.Contains(call("", "", false, 200), "private") {
		t.Fatal("overview leaked guide")
	}
	var details struct {
		Prompt      string
		Suggestions []healthGuide
		Similar     []map[string]string
	}
	if err := json.Unmarshal([]byte(call("/case?id=b", "", true, 200)), &details); err != nil || len(details.Suggestions) != 1 || len(details.Similar) != 0 || strings.Contains(details.Prompt, "private") {
		t.Fatal(details, err)
	}
	call("", `{"op":"remove-guide","id":"a","confirm":true}`, true, 200)
	if strings.Contains(call("/library", "", true, 200), "private guide") {
		t.Fatal("stale cache")
	}
}
