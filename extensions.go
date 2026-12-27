package main

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

//go:embed examples/ollama.json
var exampleExtension []byte

// Validate a manifest without initializing any host, network or storage.
func checkExtensionFile(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (32<<10)+1))
	if err != nil {
		return err
	}
	if len(data) > 32<<10 {
		return errors.New("插件清单大于 32 KiB")
	}
	var p extensionPackage
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF || !p.valid() {
		return errors.New("清单无效，请核对标识、版本、展示字段和检查规则")
	}
	fmt.Printf("%s v%s · %s · GET %s\n", p.ID, p.Version, p.Probe.Adapter, p.Probe.Path)
	return nil
}

// Declarative extensions are data. No code, HTML, request headers, credentials,
// hosts or process arguments can cross this boundary. Connections are local.
type extensionPackage struct {
	Schema  int            `json:"schema"`
	ID      string         `json:"id"`
	Version string         `json:"version"`
	Name    string         `json:"name"`
	Group   string         `json:"group"`
	Mark    string         `json:"mark"`
	Port    int            `json:"port"`
	Help    string         `json:"help"`
	Probe   extensionProbe `json:"probe"`
}
type extensionProbe struct {
	Path    string `json:"path"`
	Adapter string `json:"adapter"`
	Field   string `json:"field,omitempty"`
	Equals  string `json:"equals,omitempty"`
}
type extensionRecord struct {
	Current  extensionPackage  `json:"current"`
	Previous *extensionPackage `json:"previous,omitempty"`
}
type extensionInstall struct {
	Package  extensionPackage `json:"package"`
	Expected string           `json:"expected"`
	Confirm  bool             `json:"confirm"`
}
type extensionRollback struct {
	ID       string `json:"id"`
	Expected string `json:"expected"`
	Confirm  bool   `json:"confirm"`
}
type pluginEvent struct {
	At      int64  `json:"at"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Action  string `json:"action"`
	Version string `json:"version,omitempty"`
}

const pluginHistoryLimit = 50

var (
	extensionSlug    = regexp.MustCompile(`^[a-z][a-z0-9-]*(\.[a-z][a-z0-9-]*){1,7}$`)
	extensionVersion = regexp.MustCompile(`^(0|[1-9][0-9]{0,5})(\.(0|[1-9][0-9]{0,5})){2}$`)
	extensionPathRE  = regexp.MustCompile(`^(/[a-zA-Z0-9_~-][a-zA-Z0-9_.~-]*)*/?$`)
	probeField       = regexp.MustCompile(`^[a-zA-Z0-9_-]+(\.[a-zA-Z0-9_-]+){0,7}$`)
)

func (p extensionPackage) manifest() pluginManifest {
	hash := sha256.Sum256([]byte(p.ID))
	return pluginManifest{ID: "web-" + hex.EncodeToString(hash[:16]), Name: p.Name, Group: p.Group, Mark: p.Mark, Port: p.Port, Help: p.Help}
}
func (p extensionPackage) valid() bool {
	return p.Schema == 1 && len(p.ID) <= 96 && extensionSlug.MatchString(p.ID) && extensionVersion.MatchString(p.Version) &&
		p.manifest().valid() && p.Probe.valid()
}
func (p extensionProbe) valid() bool {
	if len(p.Path) < 1 || len(p.Path) > 256 || !extensionPathRE.MatchString(p.Path) {
		return false
	}
	if p.Adapter == "http" {
		return p.Field == "" && p.Equals == ""
	}
	if len(p.Field) > 128 || !probeField.MatchString(p.Field) {
		return false
	}
	switch p.Adapter {
	case "json-count":
		return p.Equals == ""
	case "json-equals":
		return p.Equals != "" && utf8.RuneCountInString(p.Equals) <= 80 && strings.IndexFunc(p.Equals, unicode.IsControl) < 0
	}
	return false
}

// Versions have three validated, bounded integer components.
func newerVersion(a, b string) bool {
	lhs, rhs := strings.Split(a, "."), strings.Split(b, ".")
	for i, x := range lhs {
		n, _ := strconv.Atoi(x)
		m, _ := strconv.Atoi(rhs[i])
		if n != m {
			return n > m
		}
	}
	return false
}

func (c pluginConfig) validPackages() bool {
	if len(c.Events) > pluginHistoryLimit || len(c.Packages) > len(c.Custom) {
		return false
	}
	matched := 0
	for _, m := range c.Custom {
		r, ok := c.Packages[m.ID]
		if !ok {
			continue
		}
		if !r.Current.valid() || r.Current.manifest() != m {
			return false
		}
		if old := r.Previous; old != nil && (!old.valid() || old.ID != r.Current.ID || !newerVersion(r.Current.Version, old.Version)) {
			return false
		}
		matched++
	}
	return matched == len(c.Packages)
}

func (c *pluginConfig) install(a extensionInstall) (string, string, error) {
	pkg := a.Package
	if !a.Confirm || !pkg.valid() {
		return "", "", errors.New("请核对插件标识、三段版本号、展示信息和只读检查规则")
	}
	m := pkg.manifest()
	old, exists := c.Packages[m.ID]
	if old.Current.Version != a.Expected {
		return "", "", errors.New("插件版本已变化，请重新加载后核对")
	}
	record := extensionRecord{Current: pkg}
	action := "安装"
	if exists {
		if old.Current.ID != pkg.ID || !newerVersion(pkg.Version, old.Current.Version) {
			return "", "", errors.New("升级需要更高的版本号")
		}
		record.Previous = &old.Current
		c.replaceManifest(m)
		action = "升级"
	} else {
		if len(c.Custom) >= 64 {
			return "", "", errors.New("最多添加 64 个自定义插件")
		}
		c.Custom = append(c.Custom, m)
	}
	if c.Packages == nil {
		c.Packages = make(map[string]extensionRecord)
	}
	c.Packages[m.ID] = record
	return m.ID, action, nil
}

func (c *pluginConfig) replaceManifest(m pluginManifest) {
	for i, t := range c.Custom {
		if t.ID == m.ID {
			c.Custom[i] = m
			return
		}
	}
}

func (c *pluginConfig) rollback(a extensionRollback) error {
	r := c.Packages[a.ID]
	if !a.Confirm || r.Previous == nil || r.Current.Version != a.Expected {
		return errors.New("找不到可回退的版本，请刷新后核对")
	}
	c.replaceManifest(r.Previous.manifest())
	c.Packages[a.ID] = extensionRecord{Current: *r.Previous}
	return nil
}
func (c *pluginConfig) record(id, action, name, version string) {
	if b, ok := builtinPlugins[id]; ok {
		name = b.Name
	}
	for _, m := range c.Custom {
		if m.ID == id {
			name = m.Name
			version = c.Packages[id].Current.Version
			break
		}
	}
	event := pluginEvent{At: time.Now().Unix(), ID: id, Name: name, Action: action, Version: version}
	c.Events = append([]pluginEvent{event}, c.Events[:min(len(c.Events), pluginHistoryLimit-1)]...)
}

func pluginCapabilities(b appPlugin) []string {
	caps := []string{"web"}
	if b.native {
		caps = []string{"native"}
	}
	if b.Read != "" {
		caps = append(caps, "probe")
	}
	if b.Auth != "" {
		caps = append(caps, "credential")
	}
	if b.build != nil {
		caps = append(caps, "action")
	}
	if rt := b.local; rt != nil && rt.binary != "" {
		caps = append(caps, "process", "logs", "startup")
		if rt.accounts != nil {
			caps = append(caps, "accounts", rt.accountKind)
		}
	}
	return caps
}

// Expose only a count or the result of a comparison. Never retain the body.
func (p extensionProbe) summarize(r *appReport, data []byte) {
	r.Detail = "接口返回内容不匹配，请核对字段和服务版本"
	var field json.RawMessage = data
	for key := range strings.SplitSeq(p.Field, ".") {
		var obj map[string]json.RawMessage
		if json.Unmarshal(field, &obj) != nil {
			return
		}
		field = obj[key]
		if field == nil {
			return
		}
	}
	switch p.Adapter {
	case "json-count":
		// The parent object unmarshal has already validated every child.
		if len(field) > 1 && field[0] == '[' {
			r.ok("共 %d 项", countJSONItems(field))
		}
	case "json-equals":
		var value string
		if json.Unmarshal(field, &value) != nil {
			value = string(bytes.TrimSpace(field))
			if !slices.Contains([]string{"true", "false"}, value) && (len(value) == 0 || !strings.ContainsRune("-0123456789", rune(value[0]))) {
				return
			}
		}
		if value == p.Equals {
			r.ok("检查通过")
		} else {
			r.Detail = "检查结果与预期不符"
		}
	}
}

// Count top-level separators in a validated JSON array. Skip quoted content,
// nested arrays and objects without allocating one RawMessage per item.
func countJSONItems(array []byte) int {
	body := bytes.TrimSpace(array[1 : len(array)-1])
	if len(body) == 0 {
		return 0
	}
	depth, count := 0, 1
	for i := 0; i < len(body); i++ {
		switch body[i] {
		case '"':
			for i++; i < len(body) && body[i] != '"'; i++ {
				if body[i] == '\\' {
					i++
				}
			}
		case '[', '{':
			depth++
		case ']', '}':
			depth--
		case ',':
			if depth == 0 {
				count++
			}
		}
	}
	return count
}
