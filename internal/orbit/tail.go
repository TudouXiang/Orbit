package orbit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Tail struct {
	login  string
	Online bool    `json:"online"`
	DNS    string  `json:"dns"`
	IP     string  `json:"ip"`
	Error  string  `json:"error"`
	Routes []Route `json:"routes"`
}

type Route struct {
	Gateway bool   `json:"gateway,omitempty"`
	Local   int    `json:"local"`
	Remote  int    `json:"remote"`
	URL     string `json:"url"`
	Simple  bool   `json:"simple"`
	TCP     bool   `json:"tcp"`
}

// Keep raw command output private. Serve may contain access tokens in URLs,
// local file names and arbitrary text handlers.
type tailRunner func(args ...string) ([]byte, error)

func tailCommand(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "tailscale", args...)
	hideWindow(cmd)
	out, err := cmd.Output()
	switch {
	case ctx.Err() != nil:
		return nil, errors.New("Tailscale 响应超时，请检查连接和 HTTPS 设置后刷新")
	case errors.Is(err, exec.ErrNotFound):
		return nil, errors.New("未找到 tailscale 命令，请检查安装和 PATH")
	case err != nil:
		return nil, errors.New("Tailscale 命令执行失败，请检查守护进程、操作权限及 HTTPS 设置")
	}
	return out, nil
}

func readTail() Tail {
	return tailRunner(tailCommand).read()
}

// The dashboard can fetch independent command output concurrently. Keep
// the ordered read/validate/write/read sequence for every Serve mutation.
func readTailSnapshot() Tail {
	return tailRunner(tailCommand).snapshot()
}

func (run tailRunner) snapshot() Tail {
	type result struct {
		data []byte
		err  error
	}
	serve := make(chan result, 1)
	go func() {
		data, err := run("serve", "status", "--json")
		serve <- result{data, err}
	}()
	return run.parseTail(func() ([]byte, error) {
		r := <-serve
		return r.data, r.err
	})
}

var tailHostname = regexp.MustCompile(`^[a-zA-Z0-9-]+(\.[a-zA-Z0-9-]+)*$`)

func (run tailRunner) read() Tail {
	return run.parseTail(func() ([]byte, error) {
		return run("serve", "status", "--json")
	})
}

func (run tailRunner) parseTail(serve func() ([]byte, error)) Tail {
	t := Tail{Routes: []Route{}}
	data, err := run("status", "--json", "--peers=false")
	if err != nil {
		t.Error = err.Error()
		return t
	}
	var status struct {
		BackendState string
		User         map[string]struct{ LoginName string }
		Self         struct {
			UserID       uint64
			Tags         []string
			Online       bool
			DNSName      string
			TailscaleIPs []string
		}
	}
	if json.Unmarshal(data, &status) != nil {
		t.Error = "无法解析 Tailscale 状态"
		return t
	}
	if len(status.Self.Tags) == 0 && status.Self.UserID != 0 {
		t.login = status.User[strconv.FormatUint(status.Self.UserID, 10)].LoginName
	}
	t.Online = status.BackendState == "Running" && status.Self.Online
	for _, ip := range status.Self.TailscaleIPs {
		t.IP = ip
		if net.ParseIP(ip).To4() != nil {
			break
		}
	}
	t.DNS = strings.TrimSuffix(status.Self.DNSName, ".")
	if !t.Online {
		t.Error = "Tailscale 未连接，请先登录并连接网络"
		return t
	}
	if !tailHostname.MatchString(t.DNS) {
		t.DNS = ""
		t.Error = "未获取到有效的 Tailscale 节点域名，请检查 MagicDNS 设置"
		return t
	}
	data, err = serve()
	if err != nil {
		t.Error = err.Error()
		return t
	}
	var cfg serveConfig
	byPort := make(map[int]Route)
	if json.Unmarshal(data, &cfg) != nil || cfg.collect(t.DNS, byPort, false) != nil {
		t.Error = "无法解析 Tailscale Serve 配置，已暂停端口操作"
		return t
	}
	for _, r := range byPort {
		t.Routes = append(t.Routes, r)
	}
	sort.Slice(t.Routes, func(i, j int) bool { return t.Routes[i].Remote < t.Routes[j].Remote })
	return t
}

type serveConfig struct {
	TCP map[uint16]map[string]json.RawMessage
	Web map[string]struct {
		Handlers map[string]map[string]json.RawMessage
	}
	AllowFunnel map[string]bool
	Foreground  map[string]serveConfig
	Services    map[string]serveConfig
}

func servePort(key string) (int, error) {
	_, raw, err := net.SplitHostPort(key)
	p, parseErr := strconv.ParseUint(raw, 10, 16)
	if err != nil || parseErr != nil || p == 0 {
		return 0, errors.New("无效的 Serve 端口")
	}
	return int(p), nil
}

func serveProxyPort(proxy string) int {
	u, err := url.Parse(proxy)
	if err != nil || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1") {
		return 0
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil {
		return 0
	}
	return int(port)
}

// Reserve every declared port, including rules not managed by Orbit. A port
// is removable only if its entire configuration matches what we create.
func (c serveConfig) collect(dns string, routes map[int]Route, nested bool) error {
	ports := make(map[int]int) // number of web listeners and Funnel entries per port
	for p := range c.TCP {
		ports[int(p)] = 0
	}
	for key := range c.Web {
		port, err := servePort(key)
		if err != nil {
			return err
		}
		ports[port]++
	}
	for key := range c.AllowFunnel {
		port, err := servePort(key)
		if err != nil {
			return err
		}
		ports[port]++
	}
	for port, entries := range ports {
		if prior, found := routes[port]; found {
			prior.Simple = false
			routes[port] = prior
			continue
		}
		r := Route{Remote: port}
		tcp := c.TCP[uint16(port)]
		addr := net.JoinHostPort(dns, strconv.Itoa(port))
		web, found := c.Web[addr]
		var forward string
		if !nested && json.Unmarshal(tcp["TCPForward"], &forward) == nil && forward != "" && tcp["TerminateTLS"] == nil {
			r.TCP = true
			r.Local = serveProxyPort("tcp://" + forward)
			r.Simple = entries == 0 && len(tcp) == 1 && r.Local != 0 && forward == serveLoopback(r.Local)
		} else if !nested && found && string(tcp["HTTPS"]) == "true" {
			r.URL = "https://" + addr
			if port == 443 {
				r.URL = "https://" + dns
			}
			root := web.Handlers["/"]
			var proxy string
			if json.Unmarshal(root["Proxy"], &proxy) == nil {
				r.Local = serveProxyPort(proxy)
				r.Simple = entries == 1 && len(tcp) == 1 && len(web.Handlers) == 1 &&
					len(root) == 1 && r.Local != 0 && proxy == "http://"+serveLoopback(r.Local)
			}
		}
		routes[port] = r
	}
	for _, group := range []map[string]serveConfig{c.Foreground, c.Services} {
		for _, sub := range group {
			if err := sub.collect(dns, routes, true); err != nil {
				return err
			}
		}
	}
	return nil
}

func serveLoopback(port int) string {
	return "127.0.0.1:" + strconv.Itoa(port)
}

func (t Tail) routeAt(remote int, expectedDNS string) (Route, error) {
	if t.Error != "" {
		return Route{}, errors.New(t.Error)
	}
	if !t.Online || expectedDNS != t.DNS {
		return Route{}, errors.New("Tailscale 节点已变化，请刷新后重试")
	}
	for _, r := range t.Routes {
		if r.Remote == remote {
			return r, nil
		}
	}
	return Route{}, nil
}

func changeTail(local, remote int, enable bool, expectedDNS string, tcp bool) error {
	return tailRunner(tailCommand).change(local, remote, enable, expectedDNS, tcp)
}

func (run tailRunner) change(local, remote int, enable bool, expectedDNS string, tcp bool) error {
	return run.replace(local, remote, enable, expectedDNS, tcp, 0, nil)
}
func (run tailRunner) replace(local, remote int, enable bool, expectedDNS string, tcp bool, previous int, before func() error) error {
	if local < 1 || local > 65535 || remote < 1 || remote > 65535 {
		return errors.New("端口范围为 1 至 65535")
	}
	current, err := run.read().routeAt(remote, expectedDNS)
	if err != nil {
		return err
	}
	args := []string{"serve", "--bg"}
	target := "http://" + serveLoopback(local)
	if tcp {
		args = append(args, "--tcp="+strconv.Itoa(remote))
		target = "tcp://" + serveLoopback(local)
	} else {
		// An unqualified HTTPS "off" could remove every mount on this port.
		args = append(args, "--https="+strconv.Itoa(remote), "--set-path=/")
	}
	if enable {
		if previous != 0 {
			if !current.Simple || current.TCP || current.Local != previous || tcp {
				return errors.New("原共享已变化，无法修复")
			}
		} else if current.Remote != 0 {
			return fmt.Errorf("Tailscale 端口 %d 已占用，请选择其他端口", remote)
		}
		args = append(args, target)
	} else {
		if !current.Simple || current.Local != local || current.TCP != tcp {
			return errors.New("现有规则与原挂载不符，已取消卸载")
		}
		args = append(args, "off")
	}
	if before != nil {
		if e := before(); e != nil {
			return e
		}
	}
	_, cmdErr := run(args...)
	after, err := run.read().routeAt(remote, expectedDNS)
	if err != nil {
		if enable {
			return fmt.Errorf("%w：%v", errServeUnconfirmed, err)
		}
		return err
	}
	if enable && (!after.Simple || after.Local != local || after.TCP != tcp) || !enable && after.Remote != 0 {
		if cmdErr != nil {
			return cmdErr
		}
		return errors.New("Tailscale 未确认预期变更，请刷新并检查 Serve 配置")
	}
	return nil
}

// Before a Serve write, durably record the intended destination. If the CLI
// commits but readback times out, the expiry worker still has the exact tuple.
// A proven failure rolls the intent back in mutate's normal save.
var errServeUnconfirmed = errors.New("可能已共享，无法确认状态，请刷新核对")

func (s *Server) publish(m Mount, previous int) error {
	return tailRunner(tailCommand).replace(m.target(), m.Remote, true, m.DNS, m.TCP, previous, func() error {
		cfg := s.currentConfig()
		cfg.Mounts = append([]Mount(nil), cfg.Mounts...)
		found := false
		for i, old := range cfg.Mounts {
			if old.Local == m.Local {
				cfg.Mounts[i] = m
				found = true
			}
		}
		if !found {
			cfg.Mounts = append(cfg.Mounts, m)
		}
		if err := s.save(cfg); err != nil {
			return errors.New("无法保存共享配置，未更改 Serve")
		}
		return nil
	})
}
