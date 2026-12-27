package orbit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

type diagCommand struct {
	Op      string    `json:"op"`
	ID      string    `json:"id"`
	Rule    watchRule `json:"rule"`
	Text    string    `json:"text"`
	Client  string    `json:"client"`
	Confirm bool      `json:"confirm"`
}

type caseIndex struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Port        int    `json:"port"`
	At          int64  `json:"at"`
	End         int64  `json:"end"`
	Closed      string `json:"closed"`
	Cause       string `json:"cause"`
	HasNote     bool   `json:"hasNote"`
	HasAnalysis bool   `json:"hasAnalysis"`
}

func (d *healthMonitor) overview() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	cases := make([]caseIndex, 0, len(d.book.Cases))
	for i := range d.book.Cases {
		c := &d.book.Cases[i]
		cases = append(cases, caseIndex{c.ID, c.Label, c.Port, c.At, c.End, c.Closed, c.Cause, c.Note != "", c.Analysis != ""})
	}
	return json.Marshal(map[string]any{"rules": d.book.Rules, "checks": d.readings, "cases": cases, "warning": d.warning, "samples": d.samples})
}
func (d *healthMonitor) lookup(id string) (incident, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	i := d.findCase(id)
	if i < 0 {
		return incident{}, errors.New("找不到该故障记录")
	}
	c := d.book.Cases[i]
	// Append-only buffers may grow during evidence collection.
	c.Samples = slices.Clone(c.Samples)
	c.Milestones = slices.Clone(c.Milestones)
	c.Actions = slices.Clone(c.Actions)
	c.Evidence = slices.Clone(c.Evidence)
	return c, nil
}
func (d *healthMonitor) annotate(id, note string, ai bool) error {
	if len([]rune(note)) > 5000 {
		return errors.New("记录最多 5000 字")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.disabled {
		return errors.New("诊断存储没有就绪")
	}
	i := d.findCase(id)
	if i < 0 {
		return errors.New("该记录已不存在")
	}
	prev := d.book.Cases[i]
	if ai {
		d.book.Cases[i].Analysis = note
	} else {
		d.book.Cases[i].Note = note
	}
	if err := d.save(); err != nil {
		d.book.Cases[i] = prev
		return err
	}
	return nil
}
func (d *healthMonitor) clear(id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	i := d.findCase(id)
	if i < 0 || d.book.Cases[i].End == 0 || d.disabled {
		return errors.New("只能删除已结束的故障记录")
	}
	orig := d.book.Cases
	d.book.Cases = slices.Delete(slices.Clone(orig), i, i+1)
	if err := d.save(); err != nil {
		d.book.Cases = orig
		return err
	}
	return nil
}
func (d *healthMonitor) similar(c incident) []map[string]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []map[string]string
	for i := range d.book.Cases {
		v := &d.book.Cases[i]
		if v.ID != c.ID && v.Note != "" && v.Port == c.Port && v.Label == c.Label && !d.hasGuide(v.ID) {
			out = append(out, map[string]string{"note": v.Note, "when": time.Unix(v.At, 0).Local().Format("2006-01-02 15:04")})
			if len(out) == 3 {
				break
			}
		}
	}
	return out
}

func (s *Server) healthAPI(w http.ResponseWriter, r *http.Request) {
	d := &s.health
	path := strings.TrimPrefix(r.URL.Path, "/api/health")
	if r.Method == "GET" && path == "" {
		d.summary.serve(w, r, 5*time.Second, d.overview)
		return
	}
	if !s.operatorOnly(w, r) {
		return
	}
	if r.Method == "GET" {
		switch path {
		case "/host":
			ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
			defer cancel()
			vitals := make(chan [][2]string, 1)
			go func() { vitals <- readVitals(ctx) }()
			evidence := d.evidence(ctx, "", time.Now().Add(-time.Hour))
			orbitReply(w, map[string]any{"facts": <-vitals, "logs": evidence}, nil)
		case "/library":
			d.library.serve(w, r, 30*time.Second, d.guideJSON)
		case "/case":
			c, e := d.lookup(r.URL.Query().Get("id"))
			if e != nil {
				orbitReply(w, nil, e)
				return
			}
			saved, suggestions := d.guidesFor(c)
			orbitReply(w, map[string]any{"item": c, "similar": d.similar(c), "prompt": anonymized(c), "guide": saved, "suggestions": suggestions}, nil)
		case "/inspect":
			port, _ := strconv.Atoi(r.URL.Query().Get("port"))
			s.inspectPort(w, r, port)
		default:
			http.NotFound(w, r)
		}
		return
	}
	if r.Method != "POST" || path != "" {
		http.NotFound(w, r)
		return
	}
	var a diagCommand
	if !orbitBody(w, r, &a) {
		return
	}
	switch a.Op {
	case "save", "pause", "resume", "remove":
		id, err := s.changeRule(a.Rule, a.Op)
		orbitReply(w, map[string]string{"id": id}, err)
	case "guide", "remove-guide":
		orbitReply(w, true, d.changeGuide(a))
	case "note":
		orbitReply(w, true, d.annotate(a.ID, strings.TrimSpace(a.Text), false))
	case "delete":
		if !a.Confirm {
			http.Error(w, "删除记录需要确认", 400)
			return
		}
		orbitReply(w, true, d.clear(a.ID))
	case "analyze":
		if _, e := d.lookup(a.ID); e != nil {
			orbitReply(w, nil, e)
			return
		}
		c, ok := s.hub.find(a.Client)
		if !ok || c.Kind != "ai" || !a.Confirm {
			http.Error(w, "请确认发送范围，并选择已配置的分析接口", 400)
			return
		}
		if !s.hub.pinPlugin("ai") {
			http.Error(w, "AI 插件已停用", 409)
			return
		}
		defer s.hub.unpinPlugin("ai")
		text, err := askForDiagnosis(r.Context(), s.port, c, a.Text)
		if err == nil {
			err = d.annotate(a.ID, text, true)
		}
		orbitReply(w, map[string]string{"answer": text}, err)
	default:
		http.NotFound(w, r)
	}
}
func (s *Server) inspectPort(w http.ResponseWriter, r *http.Request, port int) {
	cfg := s.currentConfig()
	i := slices.IndexFunc(cfg.Services, func(v Service) bool { return v.Port == port })
	if i < 0 || !validPort(port) || port == s.port {
		http.Error(w, "请选择已保存的服务", 400)
		return
	}
	v := cfg.Services[i]
	d := &s.health
	d.mu.Lock()
	rule := watchRule{Service: v}
	for _, p := range d.book.Rules {
		if p.Service == v {
			rule = p
			break
		}
	}
	d.mu.Unlock()
	p := s.probeRule(r.Context(), rule, cfg)
	status := d.state(v)
	problems := []string{}
	if p.reason != "" {
		problems = append(problems, p.reason)
	}
	switch {
	case status == "stopped" && p.reason == "":
		problems = append(problems, "程序已停止，但端口仍有响应。请打开端口详情核对进程。")
	case status == "running" && p.reason != "":
		problems = append(problems, "系统报告正在运行，请核对应用绑定地址及启动日志。")
	case status == "stopped":
		problems = append(problems, "程序处于停止状态。确认启动配置和端口后再启动。")
	case status == "monitor" && p.reason != "":
		problems = append(problems, "此服务仅监测，请检查独立进程是否已开启。")
	}
	var report *ProbeResult
	for _, m := range cfg.Mounts {
		if m.Local == port {
			t := readTailSnapshot()
			r, e := t.routeAt(m.Remote, m.DNS)
			if e != nil || !m.matches(r) {
				problems = append(problems, "未能匹配本机 Serve 规则，请核对节点和共享端口。")
			} else {
				res := probeRoutePath(t, r, v.Path)
				report = &res
				if res.State == "host" || res.State == "error" {
					problems = append(problems, res.Message)
				}
			}
			break
		}
	}
	orbitReply(w, map[string]any{"reachable": p.reason == "", "state": status, "issues": problems, "shared": report, "paused": rule.Paused, "watching": rule.ID != ""}, nil)
}

// Only the user-reviewed text is sent. The automatic draft contains no URLs,
// service names, logs, notes, process arguments, addresses or identifiers.
func anonymized(c incident) string {
	state := "未恢复"
	if c.End > 0 {
		state = "已结束"
	}
	category := "本机 TCP 端口连续不可达"
	if c.Port == 0 {
		category = "本机资源连续达到告警线"
	} else if strings.Contains(c.Cause, "依赖") {
		category = "依赖项未就绪或已更改"
	}
	lines := []string{"请用中文分析原因，分别给出证据、尚不能确定的地方和低风险排查步骤。不要输出可执行脚本。", category + "，" + state, "以下为故障前后的资源读数。"}
	for _, p := range c.Samples {
		lines = append(lines, pointString(p))
	}
	return strings.Join(lines, "\n")
}
func askForDiagnosis(ctx context.Context, management int, c connection, prompt string) (string, error) {
	if !okApp(c, management) || c.Kind != "ai" || len(prompt) > 16000 || strings.TrimSpace(prompt) == "" {
		return "", errors.New("请检查接口和待发送内容")
	}
	data, _ := json.Marshal(map[string]any{"model": c.Param, "messages": []map[string]string{{"role": "user", "content": prompt}}})
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, c.Base+"/chat/completions", bytes.NewReader(data))
	if e != nil {
		return "", errors.New("接口地址无效")
	}
	req = req.WithContext(context.WithValue(ctx, appScheme{}, req.URL.Scheme))
	req.Header.Set("Content-Type", "application/json")
	if c.Secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.Secret)
	}
	res, e := appClient(management, true, 45*time.Second).Do(req)
	if e != nil {
		return "", errors.New("模型请求未完成，请核对连接")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", fmt.Errorf("分析接口返回 HTTP %d", res.StatusCode)
	}
	var out struct {
		Choices []struct{ Message struct{ Content string } }
	}
	if json.NewDecoder(io.LimitReader(res.Body, 512<<10)).Decode(&out) != nil || len(out.Choices) == 0 || strings.TrimSpace(out.Choices[0].Message.Content) == "" {
		return "", errors.New("无法读取回复，请确认接口兼容 Chat Completions")
	}
	answer := []rune(out.Choices[0].Message.Content)
	if len(answer) > 5000 {
		return string(answer[:4998]) + "…", nil
	}
	return string(answer), nil
}
