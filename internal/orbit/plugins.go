package orbit

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log"
	"maps"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"orbit/examples"
)

// A user manifest can only customize a web launcher. No code, request
// handlers, credentials or URLs are accepted here. Actual URLs still pass
// through editApp and the normal restricted HTTP transport.
type pluginManifest struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Group string `json:"group"`
	Mark  string `json:"mark"`
	Port  int    `json:"port"`
	Help  string `json:"help"`
}

type pluginConfig struct {
	Packages map[string]extensionRecord `json:"packages,omitempty"`
	Events   []pluginEvent              `json:"events,omitempty"`
	Version  int                        `json:"version"`
	Disabled map[string]bool            `json:"disabled"`
	Custom   []pluginManifest           `json:"custom"`
}

type pluginEntry struct {
	Capabilities []string          `json:"capabilities"`
	Package      *extensionPackage `json:"package,omitempty"`
	Previous     *extensionPackage `json:"previous,omitempty"`
	appType
	Enabled     bool `json:"enabled"`
	Recommended bool `json:"recommended"`
	Native      bool `json:"native"`
	Custom      bool `json:"custom"`
	Connections int  `json:"connections"`
}

type pluginView struct {
	Events   []pluginEvent `json:"events,omitempty"`
	Plugins  []pluginEntry `json:"plugins"`
	ReadOnly bool          `json:"readOnly"`
	ID       string        `json:"id,omitempty"`
}

type pluginState struct {
	inputs       map[string]pluginInputs
	file         string
	config       pluginConfig
	custom       map[string]appType
	catalog      []appType
	builtinCount int
	readOnly     bool
	running      map[string]int
}

var customPluginID = regexp.MustCompile(`^web-[a-z0-9]{24,56}$`)

func (m pluginManifest) descriptor() appType {
	return appType{ID: m.ID, Name: m.Name, Group: m.Group, Mark: m.Mark, Port: m.Port, Help: m.Help}
}

func (m pluginManifest) valid() bool {
	return customPluginID.MatchString(m.ID) && validPort(m.Port) && m.Name != "" &&
		utf8.RuneCountInString(m.Name) <= 48 && utf8.RuneCountInString(m.Help) <= 256 &&
		strings.TrimSpace(m.Name) == m.Name &&
		strings.IndexFunc(m.Name+m.Help, unicode.IsControl) < 0 && !strings.ContainsAny(m.Name+m.Help, "<>") &&
		slices.Contains([]string{"监测", "通知", "自动化", "数据", "设备", "网络", "开发", "其他"}, m.Group) &&
		slices.Contains([]string{"monitor", "bolt", "play", "history", "power", "check", "globe", "list", "refresh", "cpu", "folder", "code", "cube", "database", "lock", "link", "discover", "orbit"}, m.Mark)
}

func (c pluginConfig) valid() bool {
	if c.Version != 1 || len(c.Custom) > 64 || c.Disabled == nil {
		return false
	}
	names := make(map[string]bool, len(builtinPlugins)+len(c.Custom))
	for _, p := range builtinPlugins {
		names[strings.ToLower(p.Name)] = true
	}
	ids := make(map[string]bool, len(c.Custom))
	for _, m := range c.Custom {
		name := strings.ToLower(m.Name)
		if !m.valid() || ids[m.ID] || names[name] {
			return false
		}
		ids[m.ID], names[name] = true, true
	}
	return c.validPackages()
}

func (p *pluginState) load(file string) {
	*p = pluginState{file: file, running: make(map[string]int)}
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		p.publish(pluginConfig{Version: 1, Disabled: map[string]bool{}})
		return
	}
	var cfg pluginConfig
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err != nil || dec.Decode(&cfg) != nil || dec.Decode(new(any)) != io.EOF || !cfg.valid() {
		// Never fall back to "all enabled" when the saved policy cannot be read.
		p.readOnly = true
		p.catalog = []appType{}
		log.Print("插件配置无法读取，已暂停所有插件。请检查 .plugins 文件并重启")
		return
	}
	p.publish(cfg)
}

// Build the immutable catalog only when the policy changes.
func (p *pluginState) publish(c pluginConfig) {
	p.config = c
	p.custom = make(map[string]appType, len(c.Custom))
	p.inputs = make(map[string]pluginInputs)
	active := make([]appType, 0, len(catalog)+len(c.Custom))
	for _, t := range catalog {
		if !c.Disabled[t.ID] {
			active = append(active, t)
			if form := builtinPlugins[t.ID].inputs; form != (pluginInputs{}) {
				p.inputs[t.ID] = form
			}
		}
	}
	p.builtinCount = len(active)
	for _, m := range c.Custom {
		t := m.descriptor()
		if r, ok := c.Packages[m.ID]; ok {
			t.Read = r.Current.Probe.Path
		}
		p.custom[m.ID] = t
		if !c.Disabled[m.ID] {
			active = append(active, t)
		}
	}
	p.catalog = active
}

func (p *pluginState) known(id string) bool {
	_, built := builtinPlugins[id]
	if built {
		return true
	}
	_, custom := p.custom[id]
	return custom
}

func (p *pluginState) enabled(id string) bool {
	return !p.readOnly && !p.config.Disabled[id] && p.known(id)
}

func (h *appHub) pluginEnabled(id string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.plugins.enabled(id)
}

// Only built-in names and descriptions are shown before verification.
func (h *appHub) activeCatalog() []appType {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.plugins.catalog == nil {
		return catalog
	}
	return h.plugins.catalog[:h.plugins.builtinCount]
}

// Deny deactivation while a real upstream operation is in progress. Holding
// this counter must never hold the configuration lock over a network call.
func (h *appHub) pinPlugin(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.plugins.enabled(id) {
		return false
	}
	if h.plugins.running == nil {
		h.plugins.running = make(map[string]int)
	}
	h.plugins.running[id]++
	return true
}
func (h *appHub) unpinPlugin(id string) {
	h.mu.Lock()
	h.plugins.running[id]--
	h.mu.Unlock()
}

func (s *Server) pluginView(id string) pluginView {
	h := &s.hub
	data, _ := s.network.snapshot()
	h.mu.RLock()
	defer h.mu.RUnlock()
	p := &h.plugins
	counts := make(map[string]int)
	for _, c := range h.items {
		counts[c.Kind]++
	}
	if data.Controller.Port != 0 {
		counts["mihomo"] = 1
	}
	view := pluginView{Events: p.config.Events, Plugins: make([]pluginEntry, 0, len(pluginOrder)+len(p.custom)), ReadOnly: p.readOnly, ID: id}
	for _, key := range pluginOrder {
		b := builtinPlugins[key]
		view.Plugins = append(view.Plugins, pluginEntry{appType: b.appType, Capabilities: pluginCapabilities(b), Enabled: p.enabled(key), Recommended: b.recommended, Native: b.native, Connections: counts[key]})
	}
	for _, m := range p.config.Custom {
		entry := pluginEntry{appType: p.custom[m.ID], Capabilities: []string{"web"}, Enabled: p.enabled(m.ID), Custom: true, Connections: counts[m.ID]}
		if r, ok := p.config.Packages[m.ID]; ok {
			entry.Package = &r.Current
			entry.Previous = r.Previous
			entry.Capabilities = append(entry.Capabilities, "probe")
		}
		view.Plugins = append(view.Plugins, entry)
	}
	return view
}

type pluginToggle struct {
	ID      string `json:"id"`
	Enabled *bool  `json:"enabled"`
}
type pluginDelete struct {
	ID      string `json:"id"`
	Confirm bool   `json:"confirm"`
}

func (s *Server) updatePlugins(change any) (string, error) {
	// Use the same exclusion as the native panel's commands and timed decisions.
	if t, ok := change.(pluginToggle); ok && t.ID == "mihomo" {
		if !s.network.op.TryLock() {
			return "", errors.New("网络操作正在进行，请稍后再试")
		}
		defer s.network.op.Unlock()
	}
	h := &s.hub
	h.mu.Lock()
	defer h.mu.Unlock()
	p := &h.plugins
	if p.readOnly || p.file == "" {
		return "", errors.New("插件配置不可用，请检查 .plugins 文件并重启")
	}
	next := p.config
	next.Disabled = maps.Clone(next.Disabled)
	next.Custom = slices.Clone(next.Custom)
	next.Packages = maps.Clone(next.Packages)
	var id, action, name, version string
	switch a := change.(type) {
	case extensionInstall:
		var err error
		id, action, err = next.install(a)
		if err != nil {
			return "", err
		}
	case extensionRollback:
		id, action = a.ID, "回退"
		if err := next.rollback(a); err != nil {
			return "", err
		}
	case pluginToggle:
		id = a.ID
		if a.Enabled == nil || !p.known(id) {
			return "", errors.New("请选择有效插件和启停状态")
		}
		if p.enabled(id) == *a.Enabled {
			return id, nil
		}
		if *a.Enabled {
			action = "启用"
			delete(next.Disabled, id)
		} else {
			if p.running[id] != 0 {
				return "", errors.New("插件正在执行操作，请稍后再试")
			}
			action = "停用"
			next.Disabled[id] = true
		}
	case pluginManifest:
		a.Name = strings.TrimSpace(a.Name)
		a.Help = strings.TrimSpace(a.Help)
		if a.Mark == "" {
			a.Mark = "globe"
		}
		if a.Group == "" {
			a.Group = "其他"
		}
		if a.ID == "" {
			if len(next.Custom) >= 64 {
				return "", errors.New("最多添加 64 个自定义插件")
			}
			action = "新建"
			a.ID = "web-" + strings.ToLower(rand.Text())
			next.Custom = append(next.Custom, a)
		} else {
			i := slices.IndexFunc(next.Custom, func(m pluginManifest) bool { return m.ID == a.ID })
			if i < 0 {
				return "", errors.New("仅可修改现有自定义插件")
			}
			if _, packaged := next.Packages[a.ID]; packaged {
				return "", errors.New("请用新版本清单更新插件")
			}
			action = "编辑"
			next.Custom[i] = a
		}
		id = a.ID
	case pluginDelete:
		id = a.ID
		i := slices.IndexFunc(next.Custom, func(m pluginManifest) bool { return m.ID == id })
		if i < 0 || !a.Confirm {
			return "", errors.New("请确认删除自定义插件")
		}
		if h.readOnly || p.running[id] != 0 || slices.ContainsFunc(h.items, func(c connection) bool { return c.Kind == id }) {
			return "", errors.New("请先检查工具配置并移除该插件的连接")
		}
		action, name, version = "删除", next.Custom[i].Name, next.Packages[id].Current.Version
		delete(next.Packages, id)
		next.Custom = slices.Delete(next.Custom, i, i+1)
		delete(next.Disabled, id)
	default:
		return "", errors.New("无效插件操作")
	}
	if p.running[id] != 0 {
		return "", errors.New("插件正在执行操作，请稍后再试")
	}
	next.record(id, action, name, version)
	if !next.valid() {
		return "", errors.New("请检查插件名称、图标、分类和端口，名称不能重复")
	}
	if storePrivate(p.file, next) != nil {
		return "", errors.New("无法保存插件设置，请检查配置目录权限")
	}
	p.publish(next)
	if id == "smartclash" {
		s.configureSmartClash(p.enabled(id))
	}
	for _, c := range h.items {
		if c.Kind == id {
			delete(h.reads, c.ID)
			delete(h.reports, c.ID)
		}
	}
	h.invalidateCatalog()
	return id, nil
}

func (s *Server) pluginsAPI(w http.ResponseWriter, r *http.Request) {
	if !s.operatorOnly(w, r) {
		return
	}
	if r.URL.Path == "/api/plugins/example" && r.Method == http.MethodGet {
		w.Header().Set("Content-Type", "application/json")
		w.Write(examples.Ollama)
		return
	}
	if r.URL.Path == "/api/plugins" && r.Method == http.MethodGet {
		s.hub.pluginPanel.serve(w, r, 10*time.Minute, func() ([]byte, error) { return json.Marshal(s.pluginView("")) })
		return
	}
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	var change any
	switch r.URL.Path {
	case "/api/plugins/preview":
		var a extensionPackage
		if !orbitBody(w, r, &a) {
			return
		}
		if !a.valid() {
			http.Error(w, "请检查清单版本、标识、展示信息和只读规则", 400)
			return
		}
		orbitReply(w, a, nil)
		return
	case "/api/plugins/install":
		var a extensionInstall
		if !orbitBody(w, r, &a) {
			return
		}
		change = a
	case "/api/plugins/rollback":
		var a extensionRollback
		if !orbitBody(w, r, &a) {
			return
		}
		change = a
	case "/api/plugins/toggle":
		var a pluginToggle
		if !orbitBody(w, r, &a) {
			return
		}
		change = a
	case "/api/plugins/manifest":
		var a pluginManifest
		if !orbitBody(w, r, &a) {
			return
		}
		change = a
	case "/api/plugins/delete":
		var a pluginDelete
		if !orbitBody(w, r, &a) {
			return
		}
		change = a
	default:
		http.NotFound(w, r)
		return
	}
	id, err := s.updatePlugins(change)
	if err != nil {
		orbitReply(w, nil, err)
		return
	}
	orbitReply(w, s.pluginView(id), nil)
}
