package orbit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// -1 identifies the local Windows pipe. Never use it as a TCP port.
const vergeController = -1

type netController struct {
	Port   int    `json:"port"`
	Secret string `json:"secret,omitempty"`
}

type netGroup struct {
	Name    string   `json:"name"`
	Current string   `json:"current"`
	Nodes   []string `json:"nodes"`
}

type netAutoRule struct {
	Group      string   `json:"group"`
	Target     string   `json:"target"`
	Nodes      []string `json:"nodes"`
	Current    string   `json:"current"`
	Candidate  string   `json:"candidate,omitempty"`
	LastCheck  int64    `json:"lastCheck,omitempty"`
	LastSwitch int64    `json:"lastSwitch,omitempty"`
	Note       string   `json:"note,omitempty"`
}

func netValidName(s string) bool {
	return s != "" && s != "." && s != ".." && len(s) <= 256 && strings.IndexFunc(s, unicode.IsControl) < 0
}

var netControllerHTTP = &http.Transport{
	MaxIdleConnsPerHost: 4, MaxIdleConns: 8, IdleConnTimeout: 30 * time.Second,
	MaxResponseHeaderBytes: 32 << 10,
}

// Controller address is never an arbitrary URL. An HTTP redirect must not
// send the bearer secret to a different local application or the Internet.
func (c netController) request(ctx context.Context, endpoint string, body, result any) error {
	method := http.MethodGet
	if body != nil {
		method = http.MethodPut
	}
	return c.mihomoRequest(ctx, method, endpoint, body, result)
}

// Only typed adapters choose a method and relative controller route. Never
// proxy a browser-supplied URL or forward the Secret to redirects.
func (c netController) mihomoRequest(ctx context.Context, method, endpoint string, body, result any) error {
	if !validPort(c.Port) && (c.Port != vergeController || c.Secret != "") {
		return errors.New("请先连接本机 Mihomo 控制器")
	}
	if !strings.HasPrefix(endpoint, "/") || strings.HasPrefix(endpoint, "//") || strings.ContainsAny(endpoint, "#\\\r\n") {
		return errors.New("控制器路径无效")
	}
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return errors.New("无法编码控制器参数")
		}
		reader = bytes.NewReader(data)
	}
	timeout := 6 * time.Second
	// Refreshing a provider may itself need to download a remote list.
	if method == http.MethodPut && strings.HasPrefix(endpoint, "/providers/") {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	base := "http://127.0.0.1:" + strconv.Itoa(c.Port)
	roundTrip := netControllerHTTP.RoundTrip
	if c.Port == vergeController {
		base = "http://localhost"
		roundTrip = vergeRequest
	}
	req, err := http.NewRequestWithContext(ctx, method, base+endpoint, reader)
	if err != nil {
		return errors.New("控制器请求无效")
	}
	if c.Secret != "" {
		req.Header.Set("Authorization", "Bearer "+c.Secret)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := roundTrip(req)
	if err != nil {
		if c.Port == vergeController {
			return errors.New("无法连接 Clash Verge 本机管道，请检查其运行状态")
		}
		return errors.New("无法连接 Mihomo，请检查本机控制端口和运行状态")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return errors.New("控制器拒绝访问，请检查密钥")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return errors.New("控制器返回 HTTP " + strconv.Itoa(resp.StatusCode))
	}
	if result == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 12<<20)).Decode(result); err != nil {
		return errors.New("响应格式不符，请确认这是 Mihomo 的控制端口")
	}
	return nil
}

func (c netController) list(ctx context.Context) ([]netGroup, error) {
	var data struct {
		Proxies map[string]struct {
			Type string
			Now  string
			All  []string
		}
	}
	if err := c.request(ctx, "/proxies", nil, &data); err != nil {
		return nil, err
	}
	if data.Proxies == nil {
		return nil, errors.New("未找到 Mihomo 节点信息，请确认控制端口")
	}
	groups := []netGroup{}
	for name, p := range data.Proxies {
		if !strings.EqualFold(p.Type, "selector") || !netValidName(name) {
			continue
		}
		group := netGroup{Name: name, Current: p.Now, Nodes: []string{}}
		for _, member := range p.All {
			node, ok := data.Proxies[member]
			// Do not recurse into nested groups or test DIRECT/REJECT routes.
			if !ok || node.All != nil || !netValidName(member) || member == name {
				continue
			}
			switch strings.ToLower(node.Type) {
			case "", "selector", "fallback", "urltest", "loadbalance", "direct", "reject", "rejectdrop", "pass", "compatible":
				continue
			}
			group.Nodes = append(group.Nodes, member)
		}
		if len(group.Nodes) > 0 {
			groups = append(groups, group)
		}
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].Name < groups[j].Name })
	return groups, nil
}

func (c netController) group(ctx context.Context, name string, nodes []string) (netGroup, error) {
	if !netValidName(name) || len(nodes) == 0 || len(nodes) > 8 {
		return netGroup{}, errors.New("请选择策略组及 1 至 8 个节点")
	}
	groups, err := c.list(ctx)
	if err != nil {
		return netGroup{}, err
	}
	for _, g := range groups {
		if g.Name != name {
			continue
		}
		for i, node := range nodes {
			if !slices.Contains(g.Nodes, node) || slices.Contains(nodes[:i], node) {
				return netGroup{}, errors.New("候选节点已变化或重复，请刷新策略组")
			}
		}
		return g, nil
	}
	return netGroup{}, errors.New("找不到指定策略组，请重新读取节点")
}

func (c netController) selectNode(ctx context.Context, group, previous, node string) error {
	g, err := c.group(ctx, group, []string{node})
	if err != nil {
		return err
	}
	if g.Current != previous {
		return errors.New("当前选择已变化，请刷新节点后再切换")
	}
	if node == g.Current {
		return nil
	}
	return c.request(ctx, "/proxies/"+url.PathEscape(group), map[string]string{"name": node}, nil)
}

// Deliberately never call /group/.../delay. That endpoint resets manual
// selections on automatic groups. Four independent leaf checks at most.
func (c netController) measure(ctx context.Context, group string, t netTarget, nodes []string) []netResult {
	query := mihomoDelayQuery(t)
	rows := make([]netResult, len(nodes))
	limit := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, node := range nodes {
		wg.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			var reply struct{ Delay uint16 }
			row := netResult{At: time.Now().UnixMilli(), Target: t.ID, Group: group, Node: node}
			err := c.request(ctx, "/proxies/"+url.PathEscape(node)+"/delay?"+query, nil, &reply)
			if err != nil {
				row.Detail = err.Error()
			} else if reply.Delay == 0 {
				row.Detail = "未返回有效延迟"
			} else {
				row.MS = int(reply.Delay)
				row.OK = true
			}
			rows[i] = row
		})
	}
	wg.Wait()
	return rows
}

const netAutoInterval = 10 * time.Minute
const netSwitchCooldown = 30 * time.Minute

// Two *consecutive scheduled* rounds must independently prefer the same
// node. Ad-hoc measurements cannot advance the streak or trigger a switch.
func (rule *netAutoRule) decide(rows []netResult, now time.Time) string {
	prior := rule.Candidate
	last := rule.LastCheck
	rule.LastCheck = now.UnixMilli()
	rule.Candidate = ""
	if rule.LastSwitch != 0 && now.Sub(time.UnixMilli(rule.LastSwitch)) < netSwitchCooldown {
		rule.Note = "切换冷却中"
		return ""
	}
	current := 0
	var best netResult
	for _, r := range rows {
		if !r.OK {
			continue
		}
		if r.Node == rule.Current {
			current = r.MS
		}
		if best.MS == 0 || r.MS < best.MS {
			best = r
		}
	}
	if best.MS == 0 {
		rule.Note = "全部探测失败，保留当前选择"
		return ""
	}
	if best.Node == rule.Current || current > 0 && (current-best.MS < 50 || best.MS*5 > current*4) {
		rule.Note = "保留当前节点"
		return ""
	}
	if prior == best.Node && now.Sub(time.UnixMilli(last)) <= netAutoInterval*2 {
		return best.Node
	}
	rule.Candidate = best.Node
	rule.Note = "下一轮再确认 · " + best.Node
	return ""
}
