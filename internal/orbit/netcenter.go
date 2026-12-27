package orbit

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

type netData struct {
	Controller netController `json:"controller"`
	Watch      bool          `json:"watch"`
	Sites      []netResult   `json:"sites,omitempty"`
	Ranks      []netResult   `json:"ranks,omitempty"`
	Rule       *netAutoRule  `json:"rule,omitempty"`
	Note       string        `json:"note,omitempty"`
}

type networkCenter struct {
	mihomo         *mihomoCache
	pluginHub      *appHub
	mu             sync.RWMutex
	op             sync.Mutex
	path           string
	data           netData
	warning        string
	readOnly       bool
	traffic        netTraffic
	probeTransport http.RoundTripper
	runTail        func(context.Context, ...string) ([]byte, error)
}

type netAction struct {
	Port    int      `json:"port"`
	Secret  string   `json:"secret"`
	Reuse   bool     `json:"reuse"`
	Enable  bool     `json:"enable"`
	Confirm bool     `json:"confirm"`
	Group   string   `json:"group"`
	Current string   `json:"current"`
	Nodes   []string `json:"nodes"`
	Target  string   `json:"target"`
	IP      string   `json:"ip"`
}

func (s *Server) startNetwork() func() {
	n := &s.network
	n.path = s.file + ".network"
	data, err := os.ReadFile(n.path)
	if err == nil {
		var loaded *netData
		if json.Unmarshal(data, &loaded) != nil || loaded == nil || !loaded.valid(s.port) {
			n.warning = "网络配置损坏或控制端口冲突，已进入只读模式。请检查 .network 文件并重启。"
		} else {
			n.data = *loaded
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		n.warning = "无法读取网络配置，已进入只读模式。请检查文件权限并重启。"
	}
	n.readOnly = n.warning != ""
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				n.tick(ctx, now)
			}
		}
	}()
	return func() { cancel(); <-done }
}

func (d netData) valid(management int) bool {
	c := d.Controller
	if c.Port == 0 {
		return c.Secret == "" && d.Rule == nil
	}
	if c.Port == management || (!validPort(c.Port) && (c.Port != vergeController || c.Secret != "")) || len(c.Secret) > 2048 || strings.IndexFunc(c.Secret, unicode.IsControl) >= 0 {
		return false
	}
	if rule := d.Rule; rule != nil {
		if _, ok := netTargetByID(rule.Target); !ok || !netValidName(rule.Group) || len(rule.Nodes) < 2 || len(rule.Nodes) > 8 || !slices.Contains(rule.Nodes, rule.Current) {
			return false
		}
		for i, node := range rule.Nodes {
			if !netValidName(node) || slices.Contains(rule.Nodes[:i], node) {
				return false
			}
		}
	}
	return true
}

// Published slices and rules are immutable. Slow probes and atomic saves
// run outside the snapshot lock so a reader never waits on a remote host.
func (n *networkCenter) snapshot() (netData, string) {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.data, n.warning
}

func (n *networkCenter) save(next netData) error {
	if n.readOnly {
		return errors.New(n.warning)
	}
	f, err := os.CreateTemp(filepath.Dir(n.path), ".orbit-network-")
	if err == nil {
		defer os.Remove(f.Name())
		err = json.NewEncoder(f).Encode(next)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err == nil {
			err = os.Rename(f.Name(), n.path)
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if err != nil {
		n.warning = "网络数据保存失败，已暂停自动任务。请检查磁盘和权限。"
		return errors.New(n.warning)
	}
	n.warning = ""
	if n.pluginHub != nil && n.data.Controller.Port != next.Controller.Port {
		n.pluginHub.pluginPanel.invalidate()
	}
	if n.data.Controller != next.Controller {
		n.mihomo = nil
	} else if n.mihomo != nil {
		n.mihomo.groups.invalidate()
	}
	n.data = next
	return nil
}

func addNetHistory(old, rows []netResult, limit int) []netResult {
	cutoff := time.Now().AddDate(0, 0, -7).UnixMilli()
	out := make([]netResult, 0, min(len(old)+len(rows), limit))
	out = append(out, rows...)
	for _, r := range old {
		if len(out) >= limit || r.At < cutoff {
			break
		}
		out = append(out, r)
	}
	return out
}

func (n *networkCenter) tick(ctx context.Context, now time.Time) {
	if !n.op.TryLock() {
		return
	}
	defer n.op.Unlock()
	data, warning := n.snapshot()
	if warning != "" {
		return
	}
	changed := false
	if data.Watch && (len(data.Sites) == 0 || now.Sub(time.UnixMilli(data.Sites[0].At)) >= 30*time.Minute) {
		data.Sites = addNetHistory(data.Sites, n.checkSites(ctx), 4*48*7)
		changed = true
	}
	if n.mihomoEnabled() && data.Rule != nil && now.Sub(time.UnixMilli(data.Rule.LastCheck)) >= netAutoInterval {
		n.autoRound(ctx, &data, now)
		changed = true
	}
	if changed && ctx.Err() == nil {
		n.save(data)
	}
}

func (n *networkCenter) autoRound(ctx context.Context, d *netData, now time.Time) {
	rule := *d.Rule
	d.Rule = &rule
	target, ok := netTargetByID(rule.Target)
	if !ok || len(rule.Nodes) < 2 || !slices.Contains(rule.Nodes, rule.Current) {
		d.Rule = nil
		d.Note = "候选配置无效，自动切换已关闭"
		return
	}
	group, err := d.Controller.group(ctx, rule.Group, rule.Nodes)
	if err != nil {
		rule.LastCheck = now.UnixMilli()
		rule.Candidate = ""
		rule.Note = err.Error()
		return
	}
	if group.Current != rule.Current {
		d.Rule = nil
		d.Note = "检测到其他客户端切换线路，已关闭自动选择"
		return
	}
	rows := d.Controller.measure(ctx, rule.Group, target, rule.Nodes)
	d.Ranks = addNetHistory(d.Ranks, rows, 1536)
	if next := rule.decide(rows, now); next != "" {
		if err := d.Controller.selectNode(ctx, rule.Group, rule.Current, next); err != nil {
			rule.Note = err.Error()
			return
		}
		rule.Current = next
		rule.LastSwitch = now.UnixMilli()
		rule.Note = "已切换到 " + next
		d.Note = now.Format("01-02 15:04") + " · " + rule.Group + " → " + next
	}
}

func (n *networkCenter) mihomoEnabled() bool {
	return n.pluginHub == nil || n.pluginHub.pluginEnabled("mihomo")
}
func (n *networkCenter) summary(authorized bool) map[string]any {
	d, warning := n.snapshot()
	out := map[string]any{"targets": netTargets, "sites": d.Sites, "watch": d.Watch, "connected": d.Controller.Port != 0, "automatic": d.Rule != nil, "warning": warning, "authorized": authorized}
	out["readOnly"] = n.readOnly
	if !n.mihomoEnabled() {
		out["connected"] = false
		out["automatic"] = false
		out["mihomoDisabled"] = true
		return out
	}
	if authorized {
		out["port"] = d.Controller.Port
		out["verge"] = vergePipe() != ""
		out["hasSecret"] = d.Controller.Secret != ""
		out["ranks"] = d.Ranks
		out["rule"] = d.Rule
		out["note"] = d.Note
	}
	return out
}

func (s *Server) networkAPI(w http.ResponseWriter, r *http.Request) {
	n := &s.network
	path := strings.TrimPrefix(r.URL.Path, "/api/network")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet {
		switch path {
		case "", "/":
			json.NewEncoder(w).Encode(n.summary(s.authorized(r)))
		case "/traffic":
			payload, err := n.traffic.sample()
			if err != nil {
				http.Error(w, "读取网卡统计失败", 503)
				return
			}
			w.Write(payload)
		default:
			http.NotFound(w, r)
		}
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "操作不支持", 405)
		return
	}
	if !s.authorized(r) {
		http.Error(w, "请先验证本机权限", 403)
		return
	}
	var a netAction
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&a) != nil {
		http.Error(w, "请检查请求内容", 400)
		return
	}
	if !n.op.TryLock() {
		http.Error(w, "上一次网络操作仍在进行，请稍后再试", 409)
		return
	}
	defer n.op.Unlock()
	out, err := n.execute(r.Context(), path, a, s.port)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	json.NewEncoder(w).Encode(out)
}

func (n *networkCenter) execute(ctx context.Context, path string, a netAction, serverPort int) (any, error) {
	if n.readOnly {
		return nil, errors.New(n.warning)
	}
	if !n.mihomoEnabled() {
		switch path {
		case "/peers", "/ping", "/watch", "/check":
		default:
			return nil, errors.New("Mihomo 插件已停用")
		}
	}
	d, _ := n.snapshot()
	c := d.Controller
	empty := struct{}{}
	switch path {
	case "/peers":
		return n.peers(ctx)
	case "/ping":
		return n.ping(ctx, a.IP)
	case "/watch":
		d.Watch = a.Enable
		return empty, n.save(d)
	case "/check":
		rows := n.checkSites(ctx)
		if ctx.Err() != nil {
			return nil, errors.New("已取消检测")
		}
		d.Sites = addNetHistory(d.Sites, rows, 4*48*7)
		return rows, n.save(d)
	case "/connect":
		if (!validPort(a.Port) && (a.Port != vergeController || a.Secret != "" || a.Reuse || vergePipe() == "")) || a.Port == serverPort || len(a.Secret) > 2048 || strings.IndexFunc(a.Secret, unicode.IsControl) >= 0 {
			return nil, errors.New("请检查控制端口和密钥")
		}
		if a.Reuse {
			if a.Port != c.Port {
				return nil, errors.New("更换控制端口后请重新输入密钥")
			}
			a.Secret = c.Secret
		}
		next := netController{a.Port, a.Secret}
		groups, err := next.list(ctx)
		if err != nil {
			return nil, err
		}
		if c != next {
			d.Rule = nil
			d.Note = ""
			d.Ranks = nil
		}
		d.Controller = next
		return groups, n.save(d)
	case "/disconnect":
		d.Controller = netController{}
		d.Rule = nil
		d.Ranks = nil
		d.Note = ""
		return empty, n.save(d)
	case "/groups":
		return c.list(ctx)
	case "/auto", "/measure", "/switch":
		if a.Port != c.Port || (!validPort(a.Port) && a.Port != vergeController) {
			return nil, errors.New("控制端口已变化，请刷新")
		}
		if path == "/auto" && !a.Enable {
			d.Rule = nil
			d.Note = "已关闭自动切换"
			return empty, n.save(d)
		}
		if path == "/switch" {
			if len(a.Nodes) != 1 || !a.Confirm {
				return nil, errors.New("请选择要切换的节点并确认")
			}
			if err := c.selectNode(ctx, a.Group, a.Current, a.Nodes[0]); err != nil {
				return nil, err
			}
			if d.Rule != nil {
				d.Rule = nil
				d.Note = "手动选择已关闭自动切换"
				if err := n.save(d); err != nil {
					return nil, errors.New("节点已切换，但自动设置未能保存。已暂停自动任务，请检查磁盘权限")
				}
			}
			return empty, nil
		}
		target, ok := netTargetByID(a.Target)
		if !ok {
			return nil, errors.New("请选择检测业务")
		}
		group, err := c.group(ctx, a.Group, a.Nodes)
		if err != nil {
			return nil, err
		}
		if path == "/auto" {
			if !a.Confirm || len(a.Nodes) < 2 || a.Current != group.Current || !slices.Contains(a.Nodes, a.Current) {
				return nil, errors.New("请勾选当前节点和至少一个备选，再确认授权")
			}
			d.Rule = &netAutoRule{Group: a.Group, Nodes: a.Nodes, Target: a.Target, Current: a.Current, Note: "等待首次定时检测"}
			d.Note = ""
			return empty, n.save(d)
		}
		rows := c.measure(ctx, a.Group, target, a.Nodes)
		if ctx.Err() != nil {
			return nil, errors.New("已取消测速")
		}
		d.Ranks = addNetHistory(d.Ranks, rows, 1536)
		return rows, n.save(d)
	default:
		return nil, errors.New("未知的网络操作")
	}
}
