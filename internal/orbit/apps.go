package orbit

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

func storePrivate(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".orbit-private-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	err = enc.Encode(value)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
func readPrivate(path string, target any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, target)
}
func orbitReply(w http.ResponseWriter, v any, err error) {
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	json.NewEncoder(w).Encode(v)
}
func orbitBody(w http.ResponseWriter, r *http.Request, target any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	d.DisallowUnknownFields()
	if d.Decode(target) != nil || d.Decode(new(any)) != io.EOF {
		http.Error(w, "请检查提交的字段和内容长度", 400)
		return false
	}
	return true
}
func (s *Server) operatorOnly(w http.ResponseWriter, r *http.Request) bool {
	if s.authorized(r) {
		return true
	}
	http.Error(w, "请验证本机操作密钥", 403)
	return false
}

type connection struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Label  string `json:"label"`
	Base   string `json:"base"`
	Param  string `json:"param,omitempty"`
	Secret string `json:"secret,omitempty"`
}
type appReport struct {
	At      int64       `json:"at"`
	State   string      `json:"state"`
	Code    int         `json:"code,omitempty"`
	Detail  string      `json:"detail"`
	Info    [][2]string `json:"info,omitempty"`
	Elapsed int64       `json:"elapsed"`
	Expires int64       `json:"expires,omitempty"`
}
type appListing struct {
	connection
	Secured bool       `json:"secured"`
	Last    *appReport `json:"last,omitempty"`
}
type appCommand struct {
	ID      string     `json:"id"`
	Item    connection `json:"item"`
	Clear   bool       `json:"clear"`
	Text    string     `json:"text"`
	Confirm bool       `json:"confirm"`
}
type appRead struct {
	done    chan struct{}
	expires time.Time
	result  appReport
}
type appHub struct {
	plugins     pluginState
	pluginPanel snapshotCache
	publicPanel snapshotCache
	panel       snapshotCache
	reads       map[string]*appRead
	mu          sync.RWMutex
	items       []connection
	reports     map[string]*appReport
	file        string
	readOnly    bool
	execute     func(context.Context, connection, bool, string) appReport
}

func (s *Server) startApps() {
	h := &s.hub
	s.activity.load(s.file + ".activity")
	h.file = s.file + ".apps"
	h.plugins.load(s.file + ".plugins")
	h.invalidateCatalog()
	s.network.pluginHub = h
	h.reads = make(map[string]*appRead)
	h.readOnly = false
	h.items = nil
	h.execute = func(ctx context.Context, c connection, execute bool, body string) appReport {
		if strings.HasPrefix(c.Kind, "web-") {
			h.mu.RLock()
			pkg, ok := h.plugins.config.Packages[c.Kind]
			h.mu.RUnlock()
			if ok {
				return checkAppProbe(ctx, s.port, c, execute, body, &pkg.Current.Probe)
			}
		}
		return checkApp(ctx, s.port, c, execute, body)
	}
	h.reports = make(map[string]*appReport)
	var items []connection
	if err := readPrivate(h.file, &items); err != nil {
		log.Print("工具连接配置无法读取，保留原文件")
		h.readOnly = true
		return
	}
	for _, c := range items {
		// Keep orphaned records inert if a built-in is removed between versions.
		// Restoring the original plugin can reattach its saved connection.
		if (h.plugins.known(c.Kind) && !okApp(c, s.port)) || c.ID == "" {
			h.readOnly = true
			return
		}
	}
	h.items = items
}
func (h *appHub) find(id string) (connection, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, c := range h.items {
		if c.ID == id && h.plugins.enabled(c.Kind) {
			return c, true
		}
	}
	return connection{}, false
}
func (h *appHub) list() []appListing {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.listLocked()
}
func (h *appHub) listLocked() []appListing {
	out := make([]appListing, 0, len(h.items))
	for _, c := range h.items {
		if !h.plugins.enabled(c.Kind) {
			continue
		}
		secret := c.Secret != ""
		c.Secret = ""
		out = append(out, appListing{c, secret, h.reports[c.ID]})
	}
	return out
}

var appParamRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.:-]{0,127}$`)
var appTopicRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
var appCGN = netip.MustParsePrefix("100.64.0.0/10")
var appULA = netip.MustParsePrefix("fd7a:115c:a1e0::/48")

func appHostAllowed(ip netip.Addr, scheme string, secret bool) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || ip.Zone() != "" || ip.IsLinkLocalUnicast() || ip.IsMulticast() || ip.IsUnspecified() || ip.String() == "255.255.255.255" {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	if scheme == "http" {
		return (ip.IsPrivate() || appCGN.Contains(ip) || appULA.Contains(ip)) && !secret
	}
	return scheme == "https" && ip.IsGlobalUnicast()
}
func okApp(c connection, management int) bool {
	t, exists := appTypes[c.Kind]
	// A local manifest can only use the credential-free GET policy. The
	// per-server registry checks that the exact ID is actually installed.
	if !exists && customPluginID.MatchString(c.Kind) {
		exists = true
	}
	u, e := url.Parse(c.Base)
	if !exists || e != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(c.Base, "\\?#\r\n") || len(c.Base) > 1500 || u.Scheme != "http" && u.Scheme != "https" || strings.Contains(u.Hostname(), "%") {
		return false
	}
	p := 80
	if u.Scheme == "https" {
		p = 443
	}
	if u.Port() != "" {
		p, _ = strconv.Atoi(u.Port())
	}
	if !validPort(p) || p == management || strings.HasSuffix(u.Host, ":") {
		return false
	}
	sensitive := c.Secret != "" || t.Action != "" || builtinPlugins[c.Kind].sensitive
	ip, ipErr := netip.ParseAddr(u.Hostname())
	if sensitive && u.Scheme != "https" && !ip.Unmap().IsLoopback() && !strings.EqualFold(u.Hostname(), "localhost") {
		return false
	}
	if ipErr == nil && !appHostAllowed(ip, u.Scheme, sensitive) {
		return false
	}
	if c.Label == "" || len(c.Label) > 128 || len(c.Param) > 256 || len(c.Secret) > 4096 || strings.IndexFunc(c.Label+c.Param+c.Secret, unicode.IsControl) >= 0 {
		return false
	}
	if t.Auth == "" && c.Secret != "" || t.Auth == "basic" && c.Secret != "" && !strings.Contains(c.Secret, ":") {
		return false
	}
	if validate := builtinPlugins[c.Kind].validate; validate != nil {
		return validate(c.Param)
	}
	return c.Param == ""
}
func (s *Server) editApp(a appCommand, drop bool) (string, error) {
	h := &s.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.readOnly {
		return "", errors.New("工具配置无法读取，已暂停写入")
	}
	items := slices.Clone(h.items)
	i := slices.IndexFunc(items, func(x connection) bool { return x.ID == a.ID })
	if (a.ID != "" || drop) && i < 0 {
		return "", errors.New("连接已变更，请重新打开")
	}
	c := a.Item
	if (i >= 0 && !h.plugins.enabled(items[i].Kind)) || (!drop && !h.plugins.enabled(c.Kind)) {
		return "", errors.New("插件未启用，请在插件管理中启用")
	}
	c.Label = strings.TrimSpace(c.Label)
	c.Base = strings.TrimRight(strings.TrimSpace(c.Base), "/")
	c.Param = strings.TrimSpace(c.Param)
	c.Secret = strings.TrimSpace(c.Secret)
	if drop {
		items = slices.Delete(items, i, i+1)
	} else {
		if i >= 0 && c.Secret == "" && !a.Clear {
			if (items[i].Base != c.Base || items[i].Kind != c.Kind) && items[i].Secret != "" {
				return "", errors.New("目标已改变，请重新输入凭据或勾选清除")
			}
			c.Secret = items[i].Secret
		}
		if !okApp(c, s.port) {
			return "", errors.New("请检查名称、地址和必填参数。带凭据或可操作的连接仅可使用 HTTPS 或本机回环地址")
		}
		for j, other := range items {
			if i != j && strings.EqualFold(other.Label, c.Label) {
				return "", errors.New("连接名称已存在")
			}
		}
		c.ID = rand.Text()
		if i >= 0 {
			items[i] = c
		} else if len(items) < 100 {
			items = append(items, c)
		} else {
			return "", errors.New("最多接入 100 个工具")
		}
	}
	if err := storePrivate(h.file, items); err != nil {
		return "", errors.New("无法保存工具配置，请检查磁盘权限")
	}
	h.items = items
	delete(h.reports, a.ID)
	delete(h.reads, a.ID)
	h.invalidateCatalog()
	return c.ID, nil
}

// Public catalogs never share cached bytes with operator-only connections
// and manifests. Checking a tool only invalidates the operator view.
func (h *appHub) invalidateCatalog() {
	h.panel.invalidate()
	h.publicPanel.invalidate()
	h.pluginPanel.invalidate()
}

type appView struct {
	Inputs          map[string]pluginInputs `json:"inputs,omitempty"`
	Catalog         []appType               `json:"catalog"`
	Items           []appListing            `json:"items"`
	Locked          *int                    `json:"locked,omitempty"`
	ReadOnly        bool                    `json:"readOnly"`
	PluginsReadOnly bool                    `json:"pluginsReadOnly,omitempty"`
}

func (h *appHub) appView(authorized bool) appView {
	h.mu.RLock()
	defer h.mu.RUnlock()
	p := &h.plugins
	v := appView{Inputs: p.inputs, Catalog: p.catalog, ReadOnly: h.readOnly || p.readOnly, PluginsReadOnly: p.readOnly}
	if p.catalog == nil {
		v.Catalog = catalog
	}
	if authorized {
		v.Items = h.listLocked()
		return v
	}
	if p.catalog != nil {
		v.Catalog = p.catalog[:p.builtinCount]
	}
	v.Items = []appListing{}
	count := 0
	for _, c := range h.items {
		if p.enabled(c.Kind) {
			count++
		}
	}
	v.Locked = &count
	return v
}

func (s *Server) appsAPI(w http.ResponseWriter, r *http.Request) {
	h := &s.hub
	if r.URL.Path == "/api/apps" && r.Method == "GET" {
		authorized := s.authorized(r)
		panel := &h.publicPanel
		if authorized {
			panel = &h.panel
		}
		panel.serve(w, r, 10*time.Minute, func() ([]byte, error) { return json.Marshal(h.appView(authorized)) })
		return
	}
	if r.Method != "POST" {
		http.NotFound(w, r)
		return
	}
	var cmd appCommand
	if !orbitBody(w, r, &cmd) {
		return
	}
	path := r.URL.Path
	if !s.operatorOnly(w, r) {
		return
	}
	switch path {
	case "/api/apps/save", "/api/apps/remove":
		id, e := s.editApp(cmd, path == "/api/apps/remove")
		orbitReply(w, map[string]string{"id": id}, e)
	case "/api/apps/check", "/api/apps/run":
		c, ok := h.find(cmd.ID)
		if !ok {
			http.Error(w, "连接已改变，请刷新", 409)
			return
		}
		run := path == "/api/apps/run"
		if run && (!cmd.Confirm || appTypes[c.Kind].Action == "") {
			http.Error(w, "该操作需要确认", 400)
			return
		}
		v := h.invoke(r.Context(), c, run, cmd.Text)
		if run {
			s.activity.record(c, v)
		}
		orbitReply(w, v, nil)
	default:
		http.NotFound(w, r)
	}
}
func (h *appHub) invoke(ctx context.Context, c connection, run bool, text string) appReport {
	// Never cache or deduplicate writes, even if two submits have the same text.
	if run {
		if !h.pinPlugin(c.Kind) {
			return appReport{State: "error", Detail: "插件已停用"}
		}
		defer h.unpinPlugin(c.Kind)
		if actual, ok := h.find(c.ID); !ok || c != actual {
			return appReport{State: "error", Detail: "连接已改变"}
		}
		v := h.execute(ctx, c, true, text)
		h.mu.Lock()
		delete(h.reads, c.ID)
		delete(h.reports, c.ID)
		h.panel.invalidate()
		h.mu.Unlock()
		return v
	}
	h.mu.Lock()
	if !h.plugins.enabled(c.Kind) {
		h.mu.Unlock()
		return appReport{State: "error", Detail: "插件已停用"}
	}
	read := h.reads[c.ID]
	if read != nil && !read.expires.IsZero() && time.Now().Before(read.expires) {
		// Published reads never change. Avoid selecting on an already closed
		// channel while several browser tabs request the same status.
		h.mu.Unlock()
		return read.result
	}
	if read != nil && read.expires.IsZero() {
		h.mu.Unlock()
		select {
		case <-read.done:
			return read.result
		case <-ctx.Done():
			return appReport{State: "error", Detail: "已取消"}
		}
	}
	if !slices.Contains(h.items, c) {
		h.mu.Unlock()
		return appReport{State: "error", Detail: "连接已改变"}
	}
	read = &appRead{done: make(chan struct{})}
	h.reads[c.ID] = read
	h.plugins.running[c.Kind]++
	h.mu.Unlock()
	// Each read has its own six second deadline. One closing tab must not
	// cancel a check joined by other tabs.
	result := h.execute(context.WithoutCancel(ctx), c, false, "")
	h.mu.Lock()
	h.plugins.running[c.Kind]--
	if h.reads[c.ID] != read {
		result = appReport{State: "error", Detail: "连接或状态已变化，请刷新"}
	}
	read.result = result
	read.expires = time.Now().Add(2 * time.Second)
	if h.reads[c.ID] == read {
		h.reports[c.ID] = &read.result
		h.panel.invalidate()
	}
	close(read.done)
	h.mu.Unlock()
	return result
}

// Resolve once, connect to that numeric address and leave TLS/SNI validation
// enabled. Redirects and environment proxies never receive app credentials.
func appClient(management int, secret bool, timeout time.Duration) *http.Client {
	tr := &http.Transport{MaxResponseHeaderBytes: 48 << 10, DisableKeepAlives: true, TLSHandshakeTimeout: 5 * time.Second}
	tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		// Transport may keep dialing after the original request is cancelled.
		ctx, cancel := context.WithTimeout(ctx, min(timeout, 6*time.Second))
		defer cancel()
		host, port, e := net.SplitHostPort(address)
		if e != nil || port == strconv.Itoa(management) {
			return nil, errors.New("目标被拒绝")
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		scheme, _ := ctx.Value(appScheme{}).(string)
		var d net.Dialer
		for _, ip := range ips {
			if appHostAllowed(ip, scheme, secret) {
				c, e := d.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), port))
				if e == nil {
					return c, nil
				}
			}
		}
		return nil, errors.New("目标不可达")
	}
	return &http.Client{Timeout: timeout, Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

type appScheme struct{}
