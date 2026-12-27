package orbit

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net"
	"net/http"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type netTarget struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
	Auth bool   `json:"auth"`
}

// Neither the web client nor persisted rules can supply request URLs.
var netTargets = []netTarget{
	{"openai", "OpenAI", "https://api.openai.com/v1/models", true},
	{"claude", "Claude", "https://api.anthropic.com/v1/models", true},
	{"github", "GitHub", "https://api.github.com/", false},
	{"docker", "Docker Hub", "https://registry-1.docker.io/v2/", true},
}

func netTargetByID(id string) (netTarget, bool) {
	for _, t := range netTargets {
		if t.ID == id {
			return t, true
		}
	}
	return netTarget{}, false
}

type netResult struct {
	At     int64  `json:"at"`
	Target string `json:"target"`
	Group  string `json:"group,omitempty"`
	Node   string `json:"node,omitempty"`
	MS     int    `json:"ms"`
	OK     bool   `json:"ok"`
	Code   int    `json:"code,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// A fresh connection measures DNS, TCP, TLS and time to response headers.
// RoundTrip does not follow redirects. Never forward the operator's credential,
// browser cookies, environment proxy settings or a response body.
func probeNetTarget(ctx context.Context, t netTarget, transport http.RoundTripper) netResult {
	if transport == nil {
		transport = &http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 32768}
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	start := time.Now()
	result := netResult{At: start.UnixMilli(), Target: t.ID}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.URL, nil)
	if err != nil {
		result.Detail = "地址无效"
		return result
	}
	req.Header.Set("User-Agent", "Orbit-Connectivity/1")
	resp, err := transport.RoundTrip(req)
	if err != nil {
		var dns *net.DNSError
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			result.Detail = "连接超时"
		case errors.As(err, &dns):
			result.Detail = "解析失败"
		default:
			result.Detail = "连接失败"
		}
		return result
	}
	defer resp.Body.Close()
	result.MS = max(1, int(time.Since(start).Milliseconds()))
	result.Code = resp.StatusCode
	result.OK = resp.StatusCode >= 200 && resp.StatusCode < 300 || t.Auth && resp.StatusCode == 401
	return result
}

func (n *networkCenter) checkSites(ctx context.Context) []netResult {
	results := make([]netResult, len(netTargets))
	var wg sync.WaitGroup
	for i, t := range netTargets {
		wg.Go(func() { results[i] = probeNetTarget(ctx, t, n.probeTransport) })
	}
	wg.Wait()
	return results
}

type netPeer struct {
	Name   string `json:"name"`
	IP     string `json:"ip"`
	Online bool   `json:"online"`
}

func (n *networkCenter) tail(ctx context.Context, args ...string) ([]byte, error) {
	if n.runTail != nil {
		return n.runTail(ctx, args...)
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "tailscale", args...)
	hideWindow(cmd)
	return cmd.Output()
}

func (n *networkCenter) peers(ctx context.Context) ([]netPeer, error) {
	b, err := n.tail(ctx, "status", "--json")
	var data struct {
		BackendState string
		Peer         map[string]struct {
			HostName     string
			Online       bool
			TailscaleIPs []string
		}
	}
	if err != nil || json.Unmarshal(b, &data) != nil || data.BackendState != "Running" {
		return nil, errors.New("无法读取设备，请确认 Tailscale 已启动并登录")
	}
	peers := []netPeer{}
	for _, p := range data.Peer {
		addr := ""
		for _, a := range p.TailscaleIPs {
			if ip := net.ParseIP(a); ip != nil {
				addr = ip.String()
				if ip.To4() != nil {
					break
				}
			}
		}
		if addr != "" {
			peers = append(peers, netPeer{p.HostName, addr, p.Online})
		}
	}
	sort.Slice(peers, func(i, j int) bool {
		if peers[i].Online != peers[j].Online {
			return peers[i].Online
		}
		return peers[i].Name < peers[j].Name
	})
	return peers, nil
}

type netPing struct {
	Mode     string `json:"mode"`
	Sent     int    `json:"sent"`
	Received int    `json:"received"`
	MS       int    `json:"ms"`
}

var netPong = regexp.MustCompile(`(?m)^pong from .*? via (.+?) in ([0-9.]+(?:ms|µs|s))\s*$`)

func (n *networkCenter) ping(ctx context.Context, addr string) (netPing, error) {
	peers, err := n.peers(ctx)
	if err != nil {
		return netPing{}, err
	}
	valid := false
	for _, p := range peers {
		if p.IP == addr && p.Online {
			valid = true
			break
		}
	}
	if !valid {
		return netPing{}, errors.New("请重新选择在线的 Tailscale 设备")
	}
	b, err := n.tail(ctx, "ping", "--c=2", "--timeout=2s", "--until-direct=false", addr)
	hits := netPong.FindAllStringSubmatch(string(b), 2)
	if len(hits) == 0 && err != nil {
		return netPing{}, errors.New("未收到响应，请检查设备状态和访问权限")
	}
	if len(hits) == 0 {
		return netPing{}, errors.New("未能识别 Tailscale 的响应格式")
	}
	res := netPing{Sent: 2, Received: len(hits), Mode: "未知路径"}
	var elapsed time.Duration
	for _, hit := range hits {
		d, _ := time.ParseDuration(hit[2])
		elapsed += d
		// An initial DERP hop can be followed by a successful direct path.
		route := strings.ToLower(hit[1])
		switch {
		case strings.Contains(route, "derp"):
			res.Mode = "DERP 中继"
		case strings.Contains(route, "relay"):
			res.Mode = "设备中继"
		default:
			if host, _, err := net.SplitHostPort(route); err == nil && net.ParseIP(host) != nil {
				res.Mode = "直连"
			} else {
				res.Mode = "未知路径"
			}
		}
	}
	res.MS = max(1, int(math.Round(float64(elapsed)/float64(time.Millisecond)/float64(len(hits)))))
	return res, nil
}
