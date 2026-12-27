// Package feed imports subscription data without trusting supplied core settings.
package feed

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Node contains the private proxy definition. Only public metadata should be
// projected into a browser response, never the Proxy map or a subscription URL.
type Node struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Source string         `json:"source"`
	Region string         `json:"region"`
	City   string         `json:"city"`
	Type   string         `json:"type"`
	UDP    bool           `json:"udp"`
	Rate   float64        `json:"rate"`
	Proxy  map[string]any `json:"proxy"`
}

// Debugging a subscription must not dump credentials. Persistence uses JSON
// while browser handlers project only public metadata.
func (n Node) String() string   { return "node " + n.ID }
func (n Node) GoString() string { return n.String() }

type Quota struct {
	Used   int64 `json:"used"`
	Total  int64 `json:"total"`
	Expire int64 `json:"expire"`
}

const MaxBytes = 4 << 20
const MaxNodes = 4096

var (
	errAddress = errors.New("请使用公网 HTTPS 订阅地址")
	errFetch   = errors.New("订阅下载失败，请检查网址、证书或网络")
	errSize    = errors.New("订阅过大，最多 4 MiB、4096 条节点")
	errEmpty   = errors.New("没有找到支持的有效节点，请确认订阅格式或套餐是否过期")
)

// Exclude non-public address space, including CGNAT (used by Tailscale),
// documentation/benchmark ranges and IPv4 transition mechanisms.
var reserved = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" ||
		ip.Is6() && ip.As16()[0]>>5 != 1 {
		return false
	}
	for _, p := range reserved {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

func publicHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return publicIP(ip)
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if len(host) > 253 || !strings.Contains(host, ".") {
		return false
	}
	for _, s := range []string{".localhost", ".local", ".internal", ".lan", ".home.arpa", ".ts.net", ".onion"} {
		if strings.HasSuffix(host, s) {
			return false
		}
	}
	for _, part := range strings.Split(host, ".") {
		if len(part) == 0 || len(part) > 63 || part[0] == '-' || part[len(part)-1] == '-' {
			return false
		}
		for i := range len(part) {
			c := part[i]
			if c != '-' && !(c >= 'a' && c <= 'z') && !(c >= '0' && c <= '9') {
				return false
			}
		}
	}
	_, err := strconv.ParseUint(host[strings.LastIndexByte(host, '.')+1:], 10, 64)
	return err != nil
}

// ValidateURL does not perform DNS lookups. The transport must additionally
// validate and pin the exact IP for every new connection and redirect.
func ValidateURL(raw string) error {
	if len(raw) > 8192 || strings.ContainsAny(raw, "\\\r\n\t ") {
		return errAddress
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || !publicHost(u.Hostname()) || strings.HasSuffix(u.Host, ":") {
		return errAddress
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return errAddress
		}
	}
	return nil
}

func dialPublic(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || !publicHost(host) {
		return nil, errAddress
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addresses) == 0 {
		return nil, errFetch
	}
	for _, ip := range addresses {
		if !publicIP(ip) {
			return nil, errAddress
		}
	}
	dialer := net.Dialer{Timeout: 4 * time.Second}
	for _, ip := range addresses {
		// Pass a validated literal, not the hostname, to avoid a second lookup.
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil {
			break
		}
	}
	return nil, errFetch
}

var subscriptionHTTP = &http.Transport{
	DialContext:            dialPublic,
	TLSHandshakeTimeout:    6 * time.Second,
	ResponseHeaderTimeout:  12 * time.Second,
	MaxResponseHeaderBytes: 64 << 10,
	DisableKeepAlives:      true,
}

func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 4 || ValidateURL(req.URL.String()) != nil {
		return errAddress
	}
	req.Header.Del("Referer")
	return nil
}

func Fetch(ctx context.Context, rawURL, source string) ([]Node, Quota, error) {
	return fetch(ctx, rawURL, source, subscriptionHTTP)
}

func fetch(ctx context.Context, rawURL, source string, transport http.RoundTripper) ([]Node, Quota, error) {
	if ValidateURL(rawURL) != nil {
		return nil, Quota{}, errAddress
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, Quota{}, errAddress
	}
	req.Header.Set("User-Agent", "Clash.Meta/1.19 SmartClash")
	client := http.Client{Transport: transport, Timeout: 20 * time.Second, CheckRedirect: checkRedirect}
	resp, err := client.Do(req)
	if err != nil {
		// url.Error embeds query credentials. Never send it to the UI or logs.
		if errors.Is(err, errAddress) {
			return nil, Quota{}, errAddress
		}
		if ctx.Err() != nil {
			return nil, Quota{}, ctx.Err()
		}
		return nil, Quota{}, errFetch
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, Quota{}, fmt.Errorf("订阅服务返回 HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > MaxBytes {
		return nil, Quota{}, errSize
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxBytes+1))
	if err != nil {
		return nil, Quota{}, errFetch
	}
	nodes, err := Parse(data, source)
	if err != nil {
		return nil, Quota{}, err
	}
	// Some providers include a complete account URL or access key in a
	// decorative node label. Don't project a reflected token to the UI.
	urls := []*url.URL{req.URL}
	if resp.Request != nil && resp.Request.URL != nil && resp.Request.URL != req.URL {
		urls = append(urls, resp.Request.URL)
	}
	for _, u := range urls {
		var credentials []string
		for _, values := range u.Query() {
			for _, v := range values {
				if len(v) >= 6 {
					credentials = append(credentials, v)
				}
			}
		}
		for part := range strings.SplitSeq(u.Path, "/") {
			if len(part) >= 12 {
				credentials = append(credentials, part)
			}
		}
		for i := range nodes {
			for _, key := range credentials {
				if strings.Contains(nodes[i].Name, key) {
					nodes[i].Name = "节点 " + nodes[i].ID[:6]
					nodes[i].Proxy["name"] = nodes[i].Name
					break
				}
			}
		}
	}
	return nodes, parseQuota(resp.Header.Get("Subscription-Userinfo")), nil
}

func parseQuota(s string) Quota {
	var q Quota
	var up, down int64
	for item := range strings.SplitSeq(s, ";") {
		k, v, ok := strings.Cut(item, "=")
		if !ok {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil || n < 0 {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "upload":
			up = n
		case "download":
			down = n
		case "total":
			q.Total = n
		case "expire":
			q.Expire = n
		}
	}
	if up <= math.MaxInt64-down {
		q.Used = up + down
	}
	return q
}
