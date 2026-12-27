package orbit

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

type jobTask struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Target  string `json:"target,omitempty"`
	Notify  string `json:"notify,omitempty"`
	Days    int    `json:"days,omitempty"`
	Repeat  string `json:"repeat"`
	At      string `json:"at,omitempty"`
	Weekday int    `json:"weekday,omitempty"`
	Minutes int    `json:"minutes,omitempty"`
	Enabled bool   `json:"enabled"`
	Next    int64  `json:"next"`
	Last    int64  `json:"last,omitempty"`
	// Kept on disk only. Never include either value in the status projection.
	Message string `json:"message,omitempty"`
	PingURL string `json:"pingUrl,omitempty"`
}

type jobEvent struct {
	ID     string `json:"id"`
	Task   string `json:"task"`
	Name   string `json:"name"`
	At     int64  `json:"at"`
	Manual bool   `json:"manual"`
	State  string `json:"state"`
	Note   string `json:"note"`
}

type jobBook struct {
	Tasks   []jobTask  `json:"tasks"`
	History []jobEvent `json:"history"`
}

type jobManager struct {
	mu       sync.Mutex
	path     string
	book     jobBook
	archives []jobArchive
	warning  string
	active   map[string]bool
	cached   []byte
	wake     chan struct{}
	ctx      context.Context
	workers  sync.WaitGroup
}

type jobAction struct {
	ID       string  `json:"id"`
	Job      jobTask `json:"job"`
	Enable   bool    `json:"enable"`
	Confirm  bool    `json:"confirm"`
	Revision string  `json:"revision"`
}

func (t jobTask) nextTime(now time.Time) time.Time {
	if t.Repeat == "interval" {
		if t.Minutes < 1 || t.Minutes > 43200 {
			return time.Time{}
		}
		return now.Add(time.Duration(t.Minutes) * time.Minute)
	}
	if t.Repeat != "daily" && t.Repeat != "weekly" || t.Weekday < 0 || t.Weekday > 6 {
		return time.Time{}
	}
	clock, err := time.Parse("15:04", t.At)
	if err != nil {
		return time.Time{}
	}
	for i := 0; i <= 8; i++ {
		date := now.AddDate(0, 0, i)
		if t.Repeat == "weekly" && int(date.Weekday()) != t.Weekday {
			continue
		}
		next := time.Date(date.Year(), date.Month(), date.Day(), clock.Hour(), clock.Minute(), 0, 0, now.Location())
		if next.After(now) && next.Hour() == clock.Hour() {
			return next
		}
	}
	return time.Time{}
}

func (s *Server) startJobs() func() {
	m := &s.jobs
	m.path = s.file + ".jobs"
	m.active = map[string]bool{}
	m.wake = make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	m.ctx = ctx
	if readPrivate(m.path, &m.book) != nil || readPrivate(s.file+".snapshots", &m.archives) != nil {
		m.warning = "无法读取自动化配置，已暂停任务和写入"
	}
	now := time.Now()
	seen := map[string]bool{}
	for i, t := range m.book.Tasks {
		if t.ID == "" || seen[t.ID] || t.nextTime(now).IsZero() || !validJobKind(t.Kind) {
			m.warning = "任务配置无效，已暂停任务和写入"
			break
		}
		seen[t.ID] = true
		if t.Enabled && t.Next <= now.Unix() {
			m.book.Tasks[i].Next = t.nextTime(now).Unix()
		}
	}
	for i, e := range m.book.History {
		if e.State == "running" {
			m.book.History[i].State = "unknown"
			m.book.History[i].Note = "上次进程退出，未确认执行结果"
		}
	}
	done := make(chan struct{})
	go func() { defer close(done); s.jobSchedule() }()
	return func() {
		m.mu.Lock()
		cancel()
		m.mu.Unlock()
		<-done
		m.workers.Wait()
	}
}

func (m *jobManager) signal() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *jobManager) save(next jobBook) error {
	m.cached = nil
	if err := storePrivate(m.path, next); err != nil {
		m.warning = "任务配置保存失败，已停止自动执行，请检查磁盘和权限"
		m.signal()
		return errors.New(m.warning)
	}
	m.book = next
	m.signal()
	return nil
}

func jobIndex(tasks []jobTask, id string) int {
	return slices.IndexFunc(tasks, func(t jobTask) bool { return t.ID == id })
}

// Sleep until the nearest deadline, or indefinitely if all schedules are off.
func (s *Server) jobSchedule() {
	m := &s.jobs
	for {
		m.mu.Lock()
		var next jobTask
		if m.warning == "" && len(m.active) < 3 {
			for _, t := range m.book.Tasks {
				if t.Enabled && !m.active[t.ID] && (next.ID == "" || t.Next < next.Next) {
					next = t
				}
			}
		}
		m.mu.Unlock()
		var deadline <-chan time.Time
		var timer *time.Timer
		if next.ID != "" {
			timer = time.NewTimer(time.Until(time.Unix(next.Next, 0)))
			deadline = timer.C
		}
		select {
		case <-m.ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return
		case <-m.wake:
			if timer != nil {
				timer.Stop()
			}
		case <-deadline:
			_ = s.startTask(next.ID, false)
		}
	}
}

func (s *Server) changeTask(path string, a jobAction) error {
	m := &s.jobs
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.warning != "" {
		return errors.New(m.warning)
	}
	b := m.book
	b.Tasks = slices.Clone(b.Tasks)
	i := jobIndex(b.Tasks, a.ID)
	if i < 0 && (a.ID != "" || path != "save") {
		return errors.New("任务已变更，请刷新")
	}
	if m.active[a.ID] {
		return errors.New("执行期间不能编辑任务")
	}
	if path == "remove" {
		if !a.Confirm {
			return errors.New("请确认删除任务")
		}
		b.Tasks = slices.Delete(b.Tasks, i, i+1)
		return m.save(b)
	}
	t := a.Job
	if path == "toggle" {
		t = b.Tasks[i]
		t.Enabled = a.Enable
	}
	if t.Enabled && !a.Confirm {
		return errors.New("请确认启用计划")
	}
	now := time.Now()
	t.Name = strings.TrimSpace(t.Name)
	if t.Name == "" || len(t.Name) > 128 || strings.IndexFunc(t.Name, unicode.IsControl) >= 0 || t.nextTime(now).IsZero() {
		return errors.New("请检查任务名称和执行时间")
	}
	if i >= 0 && t.Kind == b.Tasks[i].Kind && t.Target == b.Tasks[i].Target {
		prior := b.Tasks[i]
		if t.Message == "" {
			t.Message = prior.Message
		}
		if t.PingURL == "" {
			t.PingURL = prior.PingURL
		}
	}
	if path != "toggle" || t.Enabled {
		if err := s.validateTask(t); err != nil {
			return err
		}
	}
	for j, other := range b.Tasks {
		if i != j && strings.EqualFold(t.Name, other.Name) {
			return errors.New("此任务名称已存在")
		}
	}
	t.ID = rand.Text()
	t.Next = 0
	t.Last = 0
	if t.Enabled {
		t.Next = t.nextTime(now).Unix()
	}
	if i >= 0 {
		t.Last = b.Tasks[i].Last
		b.Tasks[i] = t
	} else {
		if len(b.Tasks) >= 80 {
			return errors.New("最多保存 80 个任务")
		}
		b.Tasks = append(b.Tasks, t)
	}
	return m.save(b)
}

// Reserve the next occurrence and record the pending operation durably before
// any side effect. Restarting Orbit does not replay an interrupted action.
func (s *Server) startTask(id string, manual bool) error {
	m := &s.jobs
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil || m.warning != "" {
		return errors.New("自动化任务已暂停")
	}
	b := m.book
	i := jobIndex(b.Tasks, id)
	if i < 0 {
		return errors.New("任务已变更，请刷新")
	}
	t := b.Tasks[i]
	now := time.Now()
	if m.active[id] || len(m.active) >= 3 {
		return errors.New("已有任务执行中，请稍后再试")
	}
	if !manual && (!t.Enabled || t.Next > now.Unix()) {
		return errors.New("还未到计划时间")
	}
	if manual && t.Last > 0 && now.Unix()-t.Last < 10 {
		return errors.New("刚刚已运行，请勿重复提交")
	}
	if t.Enabled && t.Next <= now.Add(10*time.Second).Unix() {
		t.Next = t.nextTime(now).Unix()
		if t.Next <= now.Add(10*time.Second).Unix() {
			t.Next = t.nextTime(time.Unix(t.Next, 0)).Unix()
		}
	}
	t.Last = now.Unix()
	b.Tasks = slices.Clone(b.Tasks)
	b.Tasks[i] = t
	e := jobEvent{ID: rand.Text(), Task: t.ID, Name: t.Name, At: t.Last, Manual: manual, State: "running", Note: "执行中"}
	b.History = append([]jobEvent{e}, b.History[:min(len(b.History), 119)]...)
	if err := m.save(b); err != nil {
		return err
	}
	m.active[id] = true
	m.workers.Go(func() {
		ctx, cancel := context.WithTimeout(m.ctx, 3*time.Minute)
		defer cancel()
		note, err := s.executeTask(ctx, t)
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.active, id)
		b := m.book
		b.History = slices.Clone(b.History)
		for index, event := range b.History {
			if event.ID == e.ID {
				event.State, event.Note = "ok", note
				if err != nil {
					event.State, event.Note = "error", err.Error()
				}
				b.History[index] = event
				break
			}
		}
		if m.save(b) != nil {
			m.book = b
		}
	})
	return nil
}

func (m *jobManager) overview() []byte {
	m.mu.Lock()
	defer m.mu.Unlock()
	// The summary is immutable until a job or archive changes. Keep only
	// the redacted projection in this shared response cache.
	if m.cached != nil {
		return m.cached
	}
	tasks := slices.Clone(m.book.Tasks)
	for i := range tasks {
		tasks[i].Message = ""
		tasks[i].PingURL = ""
	}
	snaps := make([]jobArchiveInfo, 0, len(m.archives))
	for _, snap := range m.archives {
		snaps = append(snaps, snap.jobArchiveInfo)
	}
	data, _ := json.Marshal(map[string]any{"tasks": tasks, "history": m.book.History, "snapshots": snaps, "active": m.active, "warning": m.warning})
	m.cached = data
	return data
}

func (s *Server) jobsAPI(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/jobs")
	if r.Method == http.MethodGet && path == "" {
		w.Write(s.jobs.overview())
		return
	}
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	if !s.operatorOnly(w, r) {
		return
	}
	var a jobAction
	if !orbitBody(w, r, &a) {
		return
	}
	var err error
	var out any = struct{}{}
	switch path {
	case "/save", "/toggle", "/remove":
		err = s.changeTask(path[1:], a)
	case "/run":
		if !a.Confirm {
			err = errors.New("请确认本次执行")
		} else {
			err = s.startTask(a.ID, true)
		}
	case "/capture":
		err = s.captureJobs("手动保存")
	case "/preview", "/restore":
		if path == "/restore" && !a.Confirm {
			err = errors.New("请确认恢复配置")
		} else {
			out, err = s.restoreJobs(a.ID, a.Revision, path == "/restore")
		}
	default:
		http.NotFound(w, r)
		return
	}
	orbitReply(w, out, err)
}
