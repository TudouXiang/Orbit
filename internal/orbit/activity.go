package orbit

import (
	"encoding/json"
	"net/http"
	"slices"
	"sync"
	"time"
)

// Tool actions have a separate bounded journal. Never persist request text,
// returned data, credentials, or the target URL in the activity feed.
type activityLog struct {
	panel   snapshotCache
	mu      sync.Mutex
	file    string
	events  []Event
	warning string
}

type deskEvent struct {
	Event
	Source string `json:"source"`
}

func (a *activityLog) load(file string) {
	a.file = file
	if readPrivate(file, &a.events) != nil {
		a.events = nil
		a.warning = "工具操作记录无法读取，已保留原文件"
		a.file = ""
	}
}

func (a *activityLog) record(c connection, result appReport) {
	e := Event{Time: time.Now(), Text: c.Label + " · " + appTypes[c.Kind].Action}
	if result.State != "ok" {
		e.Error = "未确认成功，请检查工具状态"
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.panel.invalidate()
	a.events = append([]Event{e}, a.events[:min(len(a.events), 119)]...)
	if a.file != "" {
		if storePrivate(a.file, a.events) != nil {
			a.warning = "工具操作记录仅保留在本次运行中"
		} else {
			a.warning = ""
		}
	}
}

func (s *Server) activityJSON() ([]byte, error) {
	rows := make([]deskEvent, 0)
	add := func(source string, e Event) { rows = append(rows, deskEvent{e, source}) }
	a := &s.activity
	a.mu.Lock()
	warning := a.warning
	for _, e := range a.events {
		add("integrations", e)
	}
	a.mu.Unlock()
	d := &s.health
	d.mu.Lock()
	for _, v := range d.book.Cases {
		add("diagnosis", Event{Time: time.Unix(v.At, 0), Text: v.Label + " · 发现异常", Error: v.Cause})
		if v.End != 0 {
			add("diagnosis", Event{Time: time.Unix(v.End, 0), Text: v.Label + " · " + v.Closed})
		}
	}
	d.mu.Unlock()
	j := &s.jobs
	j.mu.Lock()
	for _, v := range j.book.History {
		e := Event{Time: time.Unix(v.At, 0), Text: v.Name}
		switch v.State {
		case "running":
			e.Text += " · 执行中"
		case "ok":
			e.Text += " · 已完成"
		case "error":
			e.Error = "任务失败，查看自动化记录"
		default:
			e.Error = "结果待确认"
		}
		add("automation", e)
	}
	j.mu.Unlock()
	f := &s.fleet
	f.mu.Lock()
	for _, e := range f.data.Events {
		add("devices", e)
	}
	f.mu.Unlock()
	n, _ := s.network.snapshot()
	if n.Rule != nil && n.Rule.LastSwitch > 0 {
		add("network", Event{Time: time.UnixMilli(n.Rule.LastSwitch), Text: "Mihomo · 最近一次自动切换节点"})
	}
	// Keep transitions, not a row per sample. Sites are stored newest first.
	previous := map[string]bool{}
	for i := len(n.Sites) - 1; i >= 0; i-- {
		p := n.Sites[i]
		ok, seen := previous[p.Target]
		previous[p.Target] = p.OK
		if ok == p.OK && seen || !seen && p.OK {
			continue
		}
		e := Event{Time: time.UnixMilli(p.At), Text: p.Target + " · 探测恢复"}
		if !p.OK {
			e.Text = p.Target + " · 探测未通过"
			e.Error = "查看网络质量了解详情"
		}
		add("network", e)
	}
	slices.SortStableFunc(rows, func(a, b deskEvent) int { return b.Time.Compare(a.Time) })
	return json.Marshal(map[string]any{"events": rows[:min(len(rows), 500)], "warning": warning})
}

func (s *Server) activityAPI(w http.ResponseWriter, r *http.Request) {
	if !s.operatorOnly(w, r) {
		return
	}
	s.activity.panel.serve(w, r, 2*time.Second, s.activityJSON)
}
