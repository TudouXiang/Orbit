package orbit

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// A policy is tied to the exact saved service and dependency, never a
// port number alone. Saving a replacement disables the old policy.
var resourceNames = map[string]string{"cpu": "CPU 使用率", "memory": "内存使用率", "disk": "系统盘使用率"}

type watchRule struct {
	Resource string  `json:"resource,omitempty"`
	Limit    int     `json:"limit,omitempty"`
	ID       string  `json:"id"`
	Service  Service `json:"service"`
	Parent   Service `json:"parent"`
	Heal     bool    `json:"heal"`
	Notify   string  `json:"notify"`
	Paused   bool    `json:"paused"`
	Attempts []int64 `json:"attempts,omitempty"`
}
type vitalPoint struct {
	At     int64   `json:"at"`
	CPU    float64 `json:"cpu"`
	Memory float64 `json:"memory"`
	Disk   float64 `json:"disk"`
}
type healthReading struct {
	At      int64  `json:"at"`
	State   string `json:"state"`
	Trouble string `json:"trouble,omitempty"`
	Streak  int    `json:"streak"`
	// Keep these only in memory until two consecutive checks agree.
	point  vitalPoint
	before vitalPoint
}
type incident struct {
	ID         string            `json:"id"`
	Rule       string            `json:"rule"`
	Label      string            `json:"label"`
	Port       int               `json:"port"`
	At         int64             `json:"at"`
	End        int64             `json:"end,omitempty"`
	Closed     string            `json:"closed,omitempty"`
	Cause      string            `json:"cause"`
	Hints      []string          `json:"hints"`
	Samples    []vitalPoint      `json:"samples"`
	Milestones []healthMilestone `json:"milestones,omitempty"`
	Evidence   []string          `json:"evidence,omitempty"`
	Actions    []string          `json:"actions,omitempty"`
	Note       string            `json:"note,omitempty"`
	Analysis   string            `json:"analysis,omitempty"`
}
type healthBook struct {
	Rules  []watchRule   `json:"rules"`
	Cases  []incident    `json:"cases"`
	Guides []healthGuide `json:"guides,omitempty"`
}
type healthMonitor struct {
	mu       sync.Mutex
	cycle    sync.Mutex
	file     string
	book     healthBook
	warning  string
	disabled bool
	samples  []vitalPoint
	readings map[string]healthReading
	summary  snapshotCache
	library  snapshotCache
	recover  func(Action) error
	evidence func(context.Context, string, time.Time) []string
	dial     func(context.Context, int) bool
	stats    func() Metrics
	state    func(Service) string
}

func freshPoint(m Metrics, now time.Time) vitalPoint {
	return vitalPoint{now.Unix(), m.CPU, m.Memory, m.Disk}
}
func (s *Server) startHealth() func() {
	d := &s.health
	d.file = s.file + ".health"
	d.readings = map[string]healthReading{}
	if err := readPrivate(d.file, &d.book); err != nil {
		d.disabled = true
		d.warning = "诊断数据读取失败，已暂停监测，请检查 .health 文件"
		d.book = healthBook{}
	}
	d.evidence = systemEvidence
	d.recover = s.mutate
	d.stats = metrics
	d.state = func(svc Service) string {
		if svc.Managed != "" {
			return s.processes.Status(svc.Port).State
		}
		if svc.Unit != "" {
			return unitStates([]string{svc.Unit})[svc.Unit]
		}
		return "monitor"
	}
	d.dial = healthDial
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				s.healthTick(ctx, now)
			}
		}
	}()
	return func() { cancel(); <-done }
}
func healthDial(ctx context.Context, port int) bool {
	d := net.Dialer{Timeout: 600 * time.Millisecond}
	c, e := d.DialContext(ctx, "tcp4", serveLoopback(port))
	if e != nil {
		return false
	}
	c.Close()
	return true
}
func (d *healthMonitor) record(p vitalPoint) {
	if l := len(d.samples); l > 0 && d.samples[l-1].At >= p.At-4 {
		return
	}
	d.samples = append(d.samples, p)
	if len(d.samples) > 24 {
		d.samples = d.samples[len(d.samples)-24:]
	}
}
func (d *healthMonitor) observe(stats Metrics) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.record(freshPoint(stats, time.Now()))
}
func (d *healthMonitor) save() error {
	d.summary.invalidate()
	if d.disabled || storePrivate(d.file, d.book) != nil {
		d.warning = "诊断记录保存失败，自愈已暂停，请检查配置目录"
		return errors.New(d.warning)
	}
	d.warning = ""
	return nil
}
func (d *healthMonitor) rule(id string) int {
	for i := range d.book.Rules {
		if d.book.Rules[i].ID == id {
			return i
		}
	}
	return -1
}
func (d *healthMonitor) findCase(id string) int {
	for i := range d.book.Cases {
		if d.book.Cases[i].ID == id {
			return i
		}
	}
	return -1
}
func (d *healthMonitor) closeCase(id string, now int64, why string) bool {
	for i := range d.book.Cases {
		c := &d.book.Cases[i]
		if c.Rule == id && c.End == 0 {
			c.End = now
			c.Closed = why
			return true
		}
	}
	return false
}
func (s *Server) stillWatching(ctx context.Context, r watchRule) bool {
	if ctx.Err() != nil || !ruleBound(r, s.currentConfig()) {
		return false
	}
	d := &s.health
	d.mu.Lock()
	defer d.mu.Unlock()
	i := d.rule(r.ID)
	return i >= 0 && !d.book.Rules[i].Paused && !d.disabled && d.warning == ""
}
func (d *healthMonitor) allowed(id string, svc Service, cfg Config) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	i := d.rule(id)
	if i < 0 || d.disabled || d.warning != "" {
		return false
	}
	r := d.book.Rules[i]
	reading := d.readings[id]
	return r.Service == svc && ruleBound(r, cfg) && !r.Paused && r.Heal && reading.State == "down" && reading.Streak >= 3 && reading.Trouble == portUnreachable
}

// The normal write lock serializes a deliberate stop with the last recovery
// check. A stop from either a service row or system manager pauses the rule.
func (d *healthMonitor) manual(a Action) {
	if d.file == "" || a.Recovery != "" || a.Action != "stop" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	dirty := false
	for i, r := range d.book.Rules {
		if r.Service == a.Service || r.Service.Unit != "" && r.Service.Unit == a.Service.Unit {
			d.book.Rules[i].Paused = true
			d.closeCase(r.ID, time.Now().Unix(), "已手动停止")
			delete(d.readings, r.ID)
			dirty = true
		}
	}
	if dirty {
		d.save()
	}
}
func ruleBound(r watchRule, cfg Config) bool {
	if r.Resource != "" {
		name, ok := resourceNames[r.Resource]
		return ok && r.Service == (Service{Name: name}) && r.Parent == (Service{}) && !r.Heal && r.Limit >= 1 && r.Limit <= 100
	}
	return slices.Contains(cfg.Services, r.Service) && (r.Parent.Port == 0 || slices.Contains(cfg.Services, r.Parent))
}
func (s *Server) changeRule(r watchRule, op string) (string, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	d := &s.health
	cfg := s.currentConfig()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.disabled {
		return "", errors.New(d.warning)
	}
	idx := d.rule(r.ID)
	if idx < 0 && (r.ID != "" || op != "save") {
		return "", errors.New("监测规则已变更，请刷新")
	}
	if op == "save" {
		if r.Resource != "" {
			r.Service = Service{Name: resourceNames[r.Resource]}
			if !ruleBound(r, cfg) {
				return "", errors.New("资源监测只允许记录与提醒，阈值为 1 到 100")
			}
		} else if !validPort(r.Service.Port) || r.Service.Port == s.port || r.Service.Port == r.Parent.Port || !ruleBound(r, cfg) {
			return "", errors.New("服务已改变，请重新选择服务和依赖")
		}
		if r.Heal && (r.Service.Unit == localPaseo || strings.EqualFold(r.Service.Unit, "clash_verge_service")) {
			return "", errors.New("当前控制通道仅允许手动启停")
		}
		if r.Heal && r.Service.Unit == "" && r.Service.Managed == "" {
			return "", errors.New("仅监测的服务无法自动重启")
		}
		if r.Notify != "" {
			if c, ok := s.hub.find(r.Notify); !ok || c.Kind != "ntfy" {
				return "", errors.New("推送连接已变化")
			}
		}
		deps := map[int]int{r.Service.Port: r.Parent.Port}
		for j, other := range d.book.Rules {
			if j != idx {
				if other.Service.Port == r.Service.Port && other.Resource == r.Resource {
					return "", errors.New("此项已有监测规则")
				}
				if r.Heal && other.Heal && r.Service.Unit != "" && r.Service.Unit == other.Service.Unit {
					return "", errors.New("同一系统服务只允许一个端口启用自愈")
				}
				deps[other.Service.Port] = other.Parent.Port
			}
		}
		seen := map[int]bool{r.Service.Port: true}
		for p := r.Parent.Port; p != 0; p = deps[p] {
			if seen[p] {
				return "", errors.New("服务不能循环依赖")
			}
			seen[p] = true
		}
		if idx < 0 && len(d.book.Rules) >= 48 {
			return "", errors.New("最多监测 48 个服务")
		}
		r.ID = rand.Text()
		r.Attempts = nil
		r.Paused = false
	}
	old := healthBook{Rules: slices.Clone(d.book.Rules), Cases: slices.Clone(d.book.Cases), Guides: d.book.Guides}
	if idx >= 0 {
		prev := d.book.Rules[idx]
		delete(d.readings, prev.ID)
		d.closeCase(prev.ID, time.Now().Unix(), "规则已调整")
		switch op {
		case "remove":
			d.book.Rules = slices.Delete(d.book.Rules, idx, idx+1)
		case "pause", "resume":
			prev.Paused = op == "pause"
			prev.ID = rand.Text()
			d.book.Rules[idx] = prev
			r = prev
		default:
			if prev.Service == r.Service {
				r.Attempts = prev.Attempts
			}
			d.book.Rules[idx] = r
		}
	} else {
		d.book.Rules = append(d.book.Rules, r)
	}
	if err := d.save(); err != nil {
		d.book = old
		return "", err
	}
	return r.ID, nil
}

type watchCheck struct {
	rule    watchRule
	reason  string
	blocked bool
}

func (s *Server) probeRule(ctx context.Context, r watchRule, cfg Config) watchCheck {
	return checkPortRule(ctx, r, cfg, s.health.dial)
}

const portUnreachable = "本机端口无法连接"

func checkPortRule(ctx context.Context, r watchRule, cfg Config, dial func(context.Context, int) bool) watchCheck {
	result := watchCheck{rule: r}
	switch {
	case !ruleBound(r, cfg):
		result.reason = "服务或依赖配置已改变，请重新确认"
		result.blocked = true
	case r.Parent.Port != 0 && !dial(ctx, r.Parent.Port):
		result.reason = "依赖服务未就绪 · " + r.Parent.Name
		result.blocked = true
	case !dial(ctx, r.Service.Port):
		result.reason = portUnreachable
	}
	return result
}

type watchTask struct {
	id                           string
	rule                         watchRule
	open, after, heal, recovered bool
}

func (d *healthMonitor) evaluate(check watchCheck, point vitalPoint) (watchTask, bool) {
	r := check.rule
	task := watchTask{rule: r}
	idx := d.rule(r.ID)
	if idx < 0 || d.book.Rules[idx].Paused {
		return task, false
	}
	current := &d.book.Rules[idx]
	at := point.At
	prior := d.readings[r.ID]
	next := healthReading{At: at, State: "ok", point: point}
	if check.reason == "" {
		d.readings[r.ID] = next
		// An earlier green probe already reconciled any open case. An empty
		// prior reading after a restart must still reconcile persisted cases.
		if prior.State == "ok" {
			return task, false
		}
		for i := range d.book.Cases {
			c := &d.book.Cases[i]
			if c.Rule == r.ID && c.End == 0 {
				c.End = at
				c.Closed = "已恢复"
				task.recovered = true
				task.after = true
				task.id = c.ID
				c.Samples = append(c.Samples, next.point)
				c.capture("恢复正常", next.point)
				return task, true
			}
		}
		return task, false
	}
	if prior.State == "ok" {
		next.before = prior.point
	}
	next.Streak = 1
	if prior.Trouble == check.reason || prior.State == "cooldown" && check.reason == portUnreachable {
		next.Streak += prior.Streak
	}
	next.State = "suspect"
	next.Trouble = check.reason
	if next.Streak >= 2 {
		next.State = "down"
	}
	d.readings[r.ID] = next
	if next.Streak < 2 {
		return task, false
	}
	dirty := false
	i := -1
	for j := range d.book.Cases {
		if d.book.Cases[j].Rule == r.ID && d.book.Cases[j].End == 0 {
			i = j
			break
		}
	}
	if i >= 0 && d.book.Cases[i].Cause != check.reason {
		d.closeCase(r.ID, at, "故障原因已改变")
		i = -1
	}
	if i < 0 {
		hints := []string{"查看进程与端口归属，核对启动时使用的端口和协议。"}
		switch {
		case r.Resource != "":
			hints[0] = "先查看资源曲线及系统日志，对照近期任务和程序负载。此规则不会重启或关闭程序。"
		case check.blocked:
			hints[0] = "先确认依赖服务和本机配置，已暂停本次自动恢复。"
		case r.Service.Managed != "":
			hints[0] = "查看托管日志中的退出码、启动参数和端口冲突。"
		case r.Service.Unit != "":
			hints[0] = "核对系统服务是否已经启动，并检查系统错误日志。"
		}
		if p := next.point; p.Disk >= 90 || p.Memory >= 90 {
			hints = append(hints, "磁盘或内存使用率已达到 90%，请核对剩余空间和近期资源变化。")
		}
		c := incident{ID: rand.Text(), Rule: r.ID, Port: r.Service.Port, Label: r.Service.Name, At: at, Cause: check.reason, Hints: hints, Samples: slices.Clone(d.samples)}
		c.capture("异常前", prior.before)
		c.capture("首次异常", prior.point)
		c.capture("确认异常", next.point)
		d.book.Cases = append([]incident{c}, d.book.Cases...)
		if len(d.book.Cases) > 80 {
			for j := len(d.book.Cases) - 1; j >= 0; j-- {
				if d.book.Cases[j].End != 0 {
					d.book.Cases = slices.Delete(d.book.Cases, j, j+1)
					break
				}
			}
		}
		i = 0
		task.open = true
		dirty = true
	}
	c := &d.book.Cases[i]
	task.id = c.ID
	if next.Streak == 4 && !task.open && !slices.ContainsFunc(c.Milestones, func(m healthMilestone) bool { return m.Stage == "持续异常" }) {
		task.after = true
		dirty = true
		c.Samples = append(c.Samples, next.point)
		c.capture("持续异常", next.point)
	}
	if r.Resource != "" || next.Streak < 3 || check.blocked || !current.Heal || d.warning != "" {
		return task, dirty
	}
	current.Attempts = slices.DeleteFunc(current.Attempts, func(t int64) bool { return at-t >= 1800 })
	a := current.Attempts
	if len(a) >= 2 {
		next.State = "cooldown"
		next.Trouble = "半小时内已尝试两次，暂停自愈"
		d.readings[r.ID] = next
		return task, dirty
	}
	if len(a) > 0 && at-a[len(a)-1] < 180 {
		return task, dirty
	}
	task.heal = true
	current.Attempts = append(a, at)
	c.Actions = append(c.Actions, time.Unix(at, 0).Format("15:04:05")+" · 已安排恢复")
	return task, true
}

// Each round has its own immutable port map. Shared dependencies are checked
// once, but recovery always gets a fresh, uncached probe. The fixed worker
// limit keeps local service and socket load bounded on small ARM boards.
func (d *healthMonitor) checkAll(ctx context.Context, rules []watchRule, cfg Config, point vitalPoint) []watchCheck {
	check := func(r watchRule, dial func(context.Context, int) bool) watchCheck {
		if r.Resource == "" {
			return checkPortRule(ctx, r, cfg, dial)
		}
		val := point.CPU
		if r.Resource == "memory" {
			val = point.Memory
		}
		if r.Resource == "disk" {
			val = point.Disk
		}
		w := watchCheck{rule: r}
		if val >= float64(r.Limit) {
			w.reason = fmt.Sprintf("%s达到 %d%% 告警线", resourceNames[r.Resource], r.Limit)
		}
		return w
	}
	// Thresholds share this round's metrics sample. With at most one network
	// rule there is no independent I/O to overlap.
	count := 0
	for _, r := range rules {
		if r.Resource == "" {
			count++
		}
	}
	out := make([]watchCheck, len(rules))
	if count < 2 {
		for i, r := range rules {
			out[i] = check(r, d.dial)
		}
		return out
	}
	calls := make(map[int]func() bool)
	for _, r := range rules {
		if port := r.Parent.Port; port != 0 && calls[port] == nil {
			calls[port] = sync.OnceValue(func() bool { return d.dial(ctx, port) })
		}
	}
	dial := d.dial
	if len(calls) > 0 {
		dial = func(ctx context.Context, port int) bool {
			if once := calls[port]; once != nil {
				return once()
			}
			return d.dial(ctx, port)
		}
	}
	var cursor atomic.Uint32
	var workers sync.WaitGroup
	worker := func() {
		for ctx.Err() == nil {
			n := int(cursor.Add(1)) - 1
			if n >= len(rules) {
				return
			}
			out[n] = check(rules[n], dial)
		}
	}
	for i := 1; i < min(8, count); i++ {
		workers.Go(worker)
	}
	worker()
	workers.Wait()
	return out
}

func (s *Server) healthTick(ctx context.Context, now time.Time) {
	d := &s.health
	if !d.cycle.TryLock() {
		return
	}
	defer d.cycle.Unlock()
	d.mu.Lock()
	active := slices.DeleteFunc(slices.Clone(d.book.Rules), func(r watchRule) bool { return r.Paused })
	d.mu.Unlock()
	if len(active) == 0 {
		return
	}
	cfg := s.currentConfig()
	p := freshPoint(d.stats(), now)
	checks := d.checkAll(ctx, active, cfg, p)
	if ctx.Err() != nil {
		return
	}
	var tasks []watchTask
	d.mu.Lock()
	d.record(p)
	for _, check := range checks {
		if t, changed := d.evaluate(check, p); changed {
			tasks = append(tasks, t)
		}
	}
	dirty := len(tasks) > 0
	d.summary.invalidate()
	if dirty && d.save() != nil {
		d.mu.Unlock()
		return
	}
	d.mu.Unlock()
	if !dirty {
		return
	}
	evidence := map[string][]string{}
	for _, task := range tasks {
		if ctx.Err() != nil {
			break
		}
		s.respondToIncident(ctx, task, evidence)
	}
	d.mu.Lock()
	d.save()
	d.mu.Unlock()
}
func (s *Server) respondToIncident(ctx context.Context, t watchTask, evidence map[string][]string) {
	d := &s.health
	v := t.rule.Service
	var lines, actions []string
	if t.heal && d.allowed(t.rule.ID, v, s.currentConfig()) {
		state := d.state(v)
		switch {
		case d.dial(ctx, v.Port):
			actions = append(actions, "端口已恢复，取消操作")
		case t.rule.Parent.Port != 0 && !d.dial(ctx, t.rule.Parent.Port):
			actions = append(actions, "依赖未就绪，取消操作")
		case ctx.Err() != nil:
			return
		case state == "running" || state == "stopped":
			act := "restart"
			if state == "stopped" {
				act = "start"
			}
			err := d.recover(Action{Action: act, Port: v.Port, Service: v, Privileged: true, Recovery: t.rule.ID})
			if err != nil {
				actions = append(actions, "恢复失败 · "+err.Error())
			} else {
				actions = append(actions, "已发送恢复命令，等待端口复检")
			}
		default:
			actions = append(actions, "程序状态不明确或正在变更，本次未操作")
		}
	}
	if (t.open || t.after) && s.stillWatching(ctx, t.rule) {
		prefix := "故障时"
		if t.after {
			prefix = "后续"
		}
		lines = append(lines, prefix+" · "+time.Now().Format("15:04:05"))
		if v.Managed != "" {
			logs := s.processes.Logs(v.Port)
			lines = append(lines, logs[max(0, len(logs)-10):]...)
		}
		if _, ok := evidence[v.Unit]; !ok {
			limited, cancel := context.WithTimeout(ctx, 5*time.Second)
			evidence[v.Unit] = d.evidence(limited, v.Unit, time.Now().Add(-4*time.Minute))
			cancel()
		}
		lines = append(lines, evidence[v.Unit]...)
	}
	if (t.open || t.recovered) && t.rule.Notify != "" && s.stillWatching(ctx, t.rule) {
		if c, ok := s.hub.find(t.rule.Notify); ok && c.Kind == "ntfy" {
			title := "端口连续检查失败"
			if t.recovered {
				title = "服务已恢复"
			}
			message := fmt.Sprintf("%s · %s :%d", title, v.Name, v.Port)
			if t.rule.Resource != "" {
				status := "连续达到告警线"
				if t.recovered {
					status = "已回落"
				}
				message = fmt.Sprintf("%s · %s（阈值 %d%%）", v.Name, status, t.rule.Limit)
			}
			out := s.hub.invoke(ctx, c, true, message)
			if out.State == "ok" {
				actions = append(actions, "提醒已送达 ntfy")
			} else {
				actions = append(actions, "推送失败 · "+out.Detail)
			}
		} else {
			actions = append(actions, "通知连接已变化，请重新配置")
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	i := d.findCase(t.id)
	if i < 0 {
		return
	}
	c := &d.book.Cases[i]
	for _, l := range lines[:min(len(lines), 24)] {
		l = evidenceLine(l)
		if l != "" {
			c.Evidence = append(c.Evidence, l)
		}
	}
	for _, a := range actions {
		c.Actions = append(c.Actions, time.Now().Format("15:04:05")+" · "+a)
	}
}
func pointString(p vitalPoint) string {
	return fmt.Sprintf("%s CPU %.0f%%，内存 %.0f%%，磁盘 %.0f%%", time.Unix(p.At, 0).Format("15:04:05"), p.CPU, p.Memory, p.Disk)
}
