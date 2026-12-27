package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Launch templates are opt-in. Discovery never runs a binary, reads service
// configurations or probes a port. Only expose these paths to an operator.
type toolRuntime struct {
	ID         string `json:"id"`
	Port       int    `json:"port"`
	Mode       string `json:"mode"`
	Executable string `json:"executable,omitempty"`
	Hint       string `json:"hint"`
	Base       string `json:"base"`
}

type toolSpec struct {
	id, binary string
	port       int
	hint       string
}

// Empty binary means a separate server or a configuration owned by another
// application is required. Never try to take over an existing process.
var launchTools = []toolSpec{
	{"ntfy", "ntfy", 18081, "独立本机通知服务。手机订阅需另设安全入口和主题权限。"},
	{"gatus", "gatus", 18080, "初始监测 Orbit 的本机端口，可在 config/config.yaml 添加目标。"},
	{"olivetin", "OliveTin", 1337, "独立空白动作库。请在 config.yaml 添加可信动作，再绑定动作 ID。"},
	{"backrest", "backrest", 9898, "独立备份配置。首次启动可能下载 restic，需在工具内建立仓库和计划。"},
	{"syncthing", "syncthing", 8384, "独立同步实例，默认不共享目录。请配对设备并设置同步地址。"},
	{"beszel", "beszel", 8090, "启动独立 Hub。请先在本机创建管理员，再配对受监控设备的 Agent。"},
	{"filebrowser", "filebrowser", 18082, "仅开放独立的 files 目录。首次登录密码请在托管日志中查看并及时更换。"},
	{"ai", "ollama", 11434, "本机 Ollama 的兼容接口。需要已安装的模型，不自动下载模型。"},
	{"mihomo", "", 9090, "请在网络质量中使用 Clash Verge 管道或本机控制端口，复用已有代理核心。"},
	{"healthchecks", "", 8000, "使用独立的 Healthchecks 服务和 API 密钥，心跳在自动化中配置。"},
}

func launchSpec(id string) (toolSpec, bool) {
	for _, spec := range launchTools {
		if spec.id == id {
			return spec, true
		}
	}
	return toolSpec{}, false
}

func toolFilename(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func (s *Server) toolsRoot() string {
	if s.file == "" {
		return ""
	}
	root, err := filepath.Abs(filepath.Join(filepath.Dir(s.file), "tools"))
	if err != nil || !programPath(root) {
		return ""
	}
	return root
}

func toolPathDirs() []string {
	var dirs []string
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !programPath(dir) {
			continue
		}
		dir = filepath.Clean(dir)
		if !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
		if len(dirs) == 64 {
			break
		}
	}
	return dirs
}

func findInstalledTool(root string, spec toolSpec) string {
	return findToolIn(root, spec, toolPathDirs())
}

// Ignore relative paths, UNC shares, implicit current-directory search and
// shell shims. Never resolve an executable through a user's shell.
func findToolIn(root string, spec toolSpec, pathDirs []string) string {
	if spec.binary == "" || root == "" {
		return ""
	}
	dirs := []string{filepath.Join(root, "bin", spec.id)}
	if spec.id == "ai" && runtime.GOOS == "linux" {
		dirs = append([]string{filepath.Join(root, "bin", "ai", "bin")}, dirs...)
	}
	if runtime.GOOS == "windows" {
		for _, dir := range []string{os.Getenv("ProgramFiles"), filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs")} {
			if programPath(dir) {
				dirs = append(dirs, filepath.Join(dir, spec.binary))
			}
		}
	} else {
		dirs = append(dirs, "/usr/local/bin", "/usr/bin", filepath.Join("/opt", spec.id))
	}
	for _, dir := range append(dirs, pathDirs...) {
		path := filepath.Join(dir, toolFilename(spec.binary))
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			continue
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err == nil && programPath(resolved) && validateProgram(Program{Executable: resolved}) == nil {
			return resolved
		}
	}
	return ""
}

// One installation per process. Cache immutable metadata only. Refreshes
// that overlap a scan share it; registration always rechecks the filesystem.
var toolInventory struct {
	sync.Mutex
	file      string
	completed time.Time
	items     []toolRuntime
}

func (s *Server) toolRuntimes(fresh bool) []toolRuntime {
	start := time.Now()
	c := &toolInventory
	c.Lock()
	defer c.Unlock()
	if c.file != s.file || start.Sub(c.completed) >= 30*time.Second || fresh && !start.Before(c.completed) {
		c.items = scanToolRuntimes(s.toolsRoot())
		c.file, c.completed = s.file, time.Now()
	}
	return slices.Clone(c.items)
}

func scanToolRuntimes(root string) []toolRuntime {
	dirs := toolPathDirs()
	out := make([]toolRuntime, 0, len(launchTools))
	for _, spec := range launchTools {
		base := "http://127.0.0.1:" + strconv.Itoa(spec.port)
		if spec.id == "ai" {
			base += "/v1"
		}
		item := toolRuntime{ID: spec.id, Port: spec.port, Mode: "external", Hint: spec.hint, Base: base}
		if spec.binary != "" {
			item.Executable = findToolIn(root, spec, dirs)
			if item.Executable == "" {
				item.Mode = "missing"
				item.Hint = "将可信的 " + toolFilename(spec.binary) + " 放入配置目录下的 tools/bin/" + spec.id + "，或连接已有服务。"
			} else {
				item.Mode = "ready"
			}
		}
		out = append(out, item)
	}
	return out
}

func toolArgs(id, dir string, port int) []string {
	address := "127.0.0.1:" + strconv.Itoa(port)
	switch id {
	case "ntfy":
		return []string{"serve", "--config", filepath.Join(dir, "server.yml"), "--listen-http", address}
	case "olivetin":
		return []string{"--configdir", dir}
	case "syncthing":
		return []string{"serve", "--home=" + dir, "--gui-address=" + address, "--no-browser", "--no-restart", "--no-upgrade"}
	case "beszel":
		return []string{"serve", "--http", address}
	case "filebrowser":
		return []string{"--config", filepath.Join(dir, "filebrowser.json"), "--database", filepath.Join(dir, "filebrowser.db"),
			"--root", filepath.Join(dir, "files"), "--address", "127.0.0.1", "--port", strconv.Itoa(port), "--disableExec"}
	case "ai":
		return []string{"serve"}
	default:
		return []string{}
	}
}

// Use a separate data directory per tool and port. Do not overwrite an
// existing installation, even when a managed service is removed and readded.
func (s *Server) toolProgram(id string, port int) (Program, error) {
	spec, ok := launchSpec(id)
	if !ok || spec.binary == "" {
		return Program{}, errors.New("该工具需要连接已有服务")
	}
	if !s.hub.pluginEnabled(id) {
		return Program{}, errors.New("工具插件已停用，请先启用")
	}
	if port == 0 {
		port = spec.port
	}
	if port < 1024 || !validPort(port) || port == s.port || id == "olivetin" && (port == 1338 || port == 1340 || port == 1341) {
		return Program{}, errors.New("请选择空闲的非保留端口（1024 至 65535）")
	}
	root := s.toolsRoot()
	exe := findInstalledTool(root, spec)
	if exe == "" {
		return Program{}, errors.New("未找到可托管的程序，请安装后刷新")
	}
	dir := filepath.Join(root, "data", id, strconv.Itoa(port))
	p := Program{Executable: exe, Args: toolArgs(id, dir, port), Dir: dir}
	if err := prepareToolData(root, p, id, port, s.port); err != nil {
		return Program{}, err
	}
	return p, validateProgram(p)
}

func executableNameMatches(name, expected string) bool {
	return name == expected || runtime.GOOS == "windows" && strings.EqualFold(name, expected)
}
