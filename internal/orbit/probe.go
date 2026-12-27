package orbit

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type ProbeResult struct {
	State   string `json:"state"`
	Code    int    `json:"code"`
	Message string `json:"message"`
}

const (
	probeTimeout   = 5 * time.Second
	probeBodyLimit = 8 << 10
	probeJSONLimit = 256 << 10
)

var (
	tailProbeIPv4 = netip.MustParsePrefix("100.64.0.0/10")
	tailProbeIPv6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

func probeRoute(t Tail, r Route) ProbeResult {
	return probeRoutePath(t, r, "")
}

func probeRoutePath(t Tail, r Route, path string) ProbeResult {
	dialer := net.Dialer{Timeout: probeTimeout}
	return probeWithPath(t, r, path, dialer.DialContext, nil)
}

func probeWith(t Tail, r Route, dial func(context.Context, string, string) (net.Conn, error), roots *x509.CertPool) ProbeResult {
	return probeWithPath(t, r, "", dial, roots)
}

// Use only a registered origin-relative path. A browser fragment never goes
// over the wire; a saved query might carry credentials or trigger an action.
func probePath(raw string) (string, bool) {
	if raw == "" {
		return "/", false
	}
	if !validPath(raw) {
		return "", false
	}
	path, _, fragment := strings.Cut(raw, "#")
	path, _, query := strings.Cut(path, "?")
	decoded, err := url.PathUnescape(path)
	if err != nil || !validPath(decoded) || strings.ContainsAny(decoded, "%?#") {
		return "", false
	}
	for part := range strings.SplitSeq(decoded, "/") {
		if part == "." || part == ".." {
			return "", false
		}
	}
	return path, fragment || query
}

// Keep TLS identity and the HTTP Host header tied to the node's DNS name,
// but always connect to its literal Tailscale address, never to a resolved IP.
// Tests can substitute a local TLS listener and certificate pool.
func probeWithPath(t Tail, r Route, path string, dial func(context.Context, string, string) (net.Conn, error), roots *x509.CertPool) ProbeResult {
	if !t.Online || t.Error != "" {
		return ProbeResult{"error", 0, "无法确认 Tailscale 状态，请刷新后重试"}
	}
	if !validPort(r.Remote) {
		return ProbeResult{"error", 0, "共享端口无效"}
	}
	if !r.Simple {
		entry, ok := externalProbeRoute(t, r.Local, r.Remote)
		if !ok || entry != r || path != "" {
			return ProbeResult{"error", 0, "未能核实外部 HTTPS 入口"}
		}
	}
	if r.TCP {
		return ProbeResult{"tcp", 0, "已确认 TCP 规则，未测试服务连通性"}
	}
	path, omitted := probePath(path)
	if path == "" {
		return ProbeResult{"error", 0, "网页路径不安全，未发送请求"}
	}
	ip, err := netip.ParseAddr(t.IP)
	if err != nil || ip.Zone() != "" || !(tailProbeIPv4.Contains(ip) || tailProbeIPv6.Contains(ip)) {
		return ProbeResult{"error", 0, "节点的 Tailscale 地址无效"}
	}
	if !tailHostname.MatchString(t.DNS) || len(t.DNS) > 253 || net.ParseIP(t.DNS) != nil {
		return ProbeResult{"error", 0, "节点域名无效"}
	}
	for _, label := range strings.Split(t.DNS, ".") {
		if len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return ProbeResult{"error", 0, "节点域名无效"}
		}
	}
	port := strconv.Itoa(r.Remote)
	address := net.JoinHostPort(ip.String(), port)
	host := t.DNS
	if r.Remote != 443 {
		host = net.JoinHostPort(host, port)
	}
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+host+path, nil)
	if err != nil {
		return ProbeResult{"error", 0, "无法构造 HTTPS 请求"}
	}

	// One round trip only. Ignore r.URL, proxy environment, cookies and redirects.
	transport := &http.Transport{
		DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
			return dial(ctx, "tcp", address)
		},
		TLSClientConfig:        &tls.Config{ServerName: t.DNS, RootCAs: roots, MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:    probeTimeout,
		DisableCompression:     true,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 32 << 10,
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		var certificate *tls.CertificateVerificationError
		switch {
		case errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil:
			return ProbeResult{"error", 0, "HTTPS 检查超时，请稍后重试"}
		case errors.As(err, &certificate):
			return ProbeResult{"error", 0, "HTTPS 证书校验失败"}
		default:
			return ProbeResult{"error", 0, "HTTPS 连接失败，请检查 Serve 和本机服务"}
		}
	}
	defer resp.Body.Close()
	result := probeHTTP(resp, cancel)
	if omitted {
		if result.State == "ok" {
			result.State = "partial"
		}
		result.Message += "，未核验查询参数或页面片段"
	}
	return result
}

func redirectPort(u *url.URL) int {
	if raw := u.Port(); raw != "" {
		port, _ := strconv.Atoi(raw)
		return port
	}
	if u.Scheme == "https" {
		return 443
	}
	return 80
}

func probeHTTP(resp *http.Response, cancel context.CancelFunc) ProbeResult {
	code := resp.StatusCode
	if code >= 300 && code < 400 {
		u, err := resp.Location()
		if err != nil || resp.Request == nil || resp.Request.URL == nil ||
			(code != 301 && code != 302 && code != 303 && code != 307 && code != 308) ||
			u.User != nil || u.Hostname() == "" || u.Scheme != "https" && u.Scheme != "http" ||
			!validPort(redirectPort(u)) || strings.Contains(resp.Header.Get("Location"), "\\") {
			return ProbeResult{"error", code, "服务返回无效跳转地址"}
		}
		name := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
		ip, _ := netip.ParseAddr(name)
		if name == "localhost" || strings.HasSuffix(name, ".localhost") || ip.IsLoopback() || ip.IsUnspecified() {
			return ProbeResult{"error", code, "跳转指向本机地址，其他设备无法直接访问"}
		}
		from := resp.Request.URL
		if strings.EqualFold(from.Hostname(), name) && redirectPort(from) == redirectPort(u) &&
			from.Scheme == u.Scheme && from.RequestURI() == u.RequestURI() {
			return ProbeResult{"error", code, "服务跳转回原地址，请检查反向代理配置"}
		}
	}
	if code >= 200 && code < 300 || code == http.StatusBadRequest || code == http.StatusUnauthorized || code == http.StatusForbidden || code == http.StatusMisdirectedRequest {
		if strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
			if code < 300 {
				return ProbeResult{"partial", code, "已收到流式响应头，未核验内容"}
			}
			return probeResponse(code, http.NoBody)
		}
		// Chunked endpoints may never reach EOF. Keep the body sniff separate
		// from the connection/TLS budget and don't leak a background reader.
		timer := time.AfterFunc(250*time.Millisecond, cancel)
		defer timer.Stop()
	}
	mediaType, _, _ := strings.Cut(strings.ToLower(resp.Header.Get("Content-Type")), ";")
	return probePayload(code, resp.Body, strings.TrimSpace(mediaType))
}

func probeResponse(code int, body io.Reader) ProbeResult {
	return probePayload(code, body, "")
}

func probePayload(code int, body io.Reader, mediaType string) ProbeResult {
	// Only inspect a bounded prefix. Never echo application content,
	// headers, redirect destinations or raw transport errors in the response.
	if code >= 200 && code < 300 {
		limit := probeBodyLimit
		isJSON := mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
		if isJSON {
			limit = probeJSONLimit
		}
		data, err := io.ReadAll(io.LimitReader(body, int64(limit)))
		if hostErrorBody(data) {
			return ProbeResult{"host", code, "服务拒绝了 Host，请将节点域名加入允许列表"}
		}
		if err != nil {
			return ProbeResult{"partial", code, "已收到 HTTPS 响应头，未能核验内容"}
		}
		if len(bytes.TrimSpace(data)) == 0 {
			return ProbeResult{"partial", code, "HTTPS 已响应，但没有收到有效内容"}
		}
		switch {
		case isJSON:
			if !json.Valid(data) {
				if len(data) == limit {
					return ProbeResult{"partial", code, "已收到接口数据，内容较长，未核验完整 JSON"}
				}
				return ProbeResult{"error", code, "返回的 JSON 格式无效"}
			}
			return ProbeResult{"ok", code, "已收到有效 JSON 数据"}
		case mediaType == "text/html":
			return ProbeResult{"ok", code, "已收到网页内容，请打开检查界面和操作"}
		}
		return ProbeResult{"ok", code, "已收到 HTTPS 响应内容"}
	}
	if code == http.StatusBadRequest || code == http.StatusUnauthorized || code == http.StatusForbidden || code == http.StatusMisdirectedRequest {
		data, _ := io.ReadAll(io.LimitReader(body, probeBodyLimit))
		text := strings.ToLower(string(data))
		if code == 401 {
			if strings.Contains(text, "magpie gateway key") {
				return ProbeResult{"auth", code, "Magpie 需要网关密钥。请在 API 客户端使用 Bearer 认证，直接打开网页不会携带密钥"}
			}
			return ProbeResult{"auth", code, "服务要求登录或授权"}
		}
		if code == 403 && strings.Contains(text, "magpie") && strings.Contains(text, "gateway key") && strings.Contains(text, "proxy or tunnel") {
			return ProbeResult{"auth", code, "Magpie 要求启用本机隧道接入，并在客户端提供网关密钥"}
		}
		denied := strings.Contains(text, "this host") && strings.Contains(text, "is not allowed")
		for _, pattern := range []string{"invalid host header", "invalid http_host", "host not allowed",
			"host is not allowed", "host header not allowed", "blocked hosts:", "disallowedhost"} {
			denied = denied || strings.Contains(text, pattern)
		}
		if denied {
			return ProbeResult{"host", code, "服务拒绝了 Host，请将节点域名加入允许列表"}
		}
	}
	switch {
	case code >= 300 && code < 400:
		return ProbeResult{"redirect", code, "服务返回跳转，未跟随"}
	case code == http.StatusForbidden:
		return ProbeResult{"auth", code, "服务要求登录或授权"}
	default:
		return ProbeResult{"error", code, "服务返回异常状态，请检查本机服务"}
	}
}

// Several development servers return HTTP 200 with a bare or JSON error.
// Do not treat an ordinary page discussing Host validation as an error.
func hostErrorBody(data []byte) bool {
	data = bytes.TrimSpace(data)
	if bytes.EqualFold(data, []byte("invalid host header")) {
		return true
	}
	if len(data) == 0 || data[0] != '{' || data[len(data)-1] != '}' {
		return false
	}
	var payload struct{ Error, Message string }
	return json.Unmarshal(data, &payload) == nil &&
		(strings.EqualFold(strings.TrimSpace(payload.Error), "invalid host header") ||
			strings.EqualFold(strings.TrimSpace(payload.Message), "invalid host header"))
}
