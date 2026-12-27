package orbit

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Process definitions are privileged. Never include their working directories,
// argument lists, logs or the operator credential in the general state response.
func (s *Server) initOperator() {
	if s.password != "" {
		return
	}
	s.keyFile = filepath.Join(filepath.Dir(s.file), "operator.key")
	key, err := os.ReadFile(s.keyFile)
	if errors.Is(err, os.ErrNotExist) {
		key = []byte(rand.Text())
		f, e := os.OpenFile(s.keyFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			log.Print("创建托管密钥失败：", e)
			return
		}
		_, err = f.Write(key)
		if e = f.Close(); e != nil {
			err = e
		}
	}
	if err != nil || len(strings.TrimSpace(string(key))) < 24 {
		log.Print("托管密钥不可用，请检查文件权限")
		return
	}
	s.operator = strings.TrimSpace(string(key))
}

func (s *Server) authorized(r *http.Request) bool {
	// Basic authentication, when configured, has already been verified by handler.
	return s.password != "" || panelIdentity(r) != nil || tailOwner(r) || s.operator != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Orbit-Key")), []byte(s.operator)) == 1
}

func validPath(path string) bool {
	if path == "" {
		return true
	}
	if len(path) > 1024 || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.Contains(path, "\\") || strings.IndexFunc(path, unicode.IsControl) >= 0 {
		return false
	}
	u, e := url.Parse(path)
	return e == nil && u.Host == "" && !u.IsAbs() && u.User == nil
}

func (s *Server) configureProgram(cfg *Config, old Service, next *Service, p *Program) error {
	if p != nil && p.WithOrbit {
		return errors.New("请从插件管理设置随 Orbit 启动")
	}
	if p != nil && next.Unit != "" {
		return errors.New("系统服务与托管程序只能选择一种")
	}
	if p != nil && old.Managed != "" {
		prior, ok := cfg.Programs[old.Managed]
		if ok && p.Executable == prior.Executable && p.Dir == prior.Dir && p.Restart == prior.Restart && slices.Equal(p.Args, prior.Args) {
			next.Managed = old.Managed
			p = nil
		}
	}
	// A tool's CLI, working directory and listener form one instance. An
	// ordinary metadata edit must never leave the controls on a different port.
	if old.Managed != "" && managedToolID(cfg.Programs[old.Managed]) != "" {
		if p != nil || next.Managed == old.Managed && (next.Port != old.Port || next.Protocol != old.Protocol) {
			return errors.New("插件实例的端口、协议和启动参数固定，请在插件管理中新建实例")
		}
	}
	if p != nil && managedToolID(*p) != "" {
		if filepath.Base(filepath.Clean(p.Dir)) != strconv.Itoa(next.Port) || next.Protocol != "http" {
			return errors.New("插件实例与服务地址不匹配")
		}
		if _, err := managedToolEnv(*p); err != nil {
			return err
		}
	}
	if old.Managed != "" && (p != nil || next.Managed != old.Managed || next.Port != old.Port) && s.processes.Busy(old.Port) {
		return errors.New("请先停止托管程序，再修改启动配置或端口")
	}
	if p != nil {
		if err := validateProgram(*p); err != nil {
			return err
		}
		if cfg.Programs == nil {
			cfg.Programs = map[string]Program{}
		}
		next.Managed = rand.Text()
		cfg.Programs[next.Managed] = *p
	}
	if next.Managed != "" && next.Unit != "" {
		return errors.New("请先取消托管再关联系统服务")
	}
	if old.Managed != "" && old.Managed != next.Managed {
		delete(cfg.Programs, old.Managed)
	}
	return nil
}

func (s *Server) utilities(w http.ResponseWriter, r *http.Request) {
	reply := func(value any) { json.NewEncoder(w).Encode(value) }
	if r.URL.Path == "/api/operator" {
		if tailOwner(r) {
			reply(map[string]bool{"allowed": true, "available": true})
			return
		}
		reply(map[string]any{"allowed": s.authorized(r), "keyFile": s.keyFile, "available": s.operator != "" || s.loginEnabled()})
		return
	}
	port, _ := strconv.Atoi(r.URL.Query().Get("port"))
	if !validPort(port) || port == s.port {
		http.Error(w, "端口无效", 400)
		return
	}
	if r.URL.Path == "/api/listener" {
		items, err := discover()
		if err != nil {
			http.Error(w, "无法获取端口信息", 503)
			return
		}
		locked := !s.authorized(r)
		result := map[string]any{"listener": nil, "status": s.processes.Status(port), "locked": locked}
		for _, l := range items {
			if l.Port == port {
				if locked {
					result["listener"] = map[string]any{"process": l.Process, "pid": l.PID}
				} else {
					result["listener"] = l
					if l.PID > 0 {
						result["path"] = listenerPath(l.PID)
					}
				}
				break
			}
		}
		reply(result)
		return
	}
	cfg := s.currentConfig()
	idx := slices.IndexFunc(cfg.Services, func(v Service) bool { return v.Port == port })
	if idx < 0 {
		http.Error(w, "服务已移除", 404)
		return
	}
	v := cfg.Services[idx]
	if r.URL.Path == "/api/ready" {
		if id := r.URL.Query().Get("workspace"); id != "" && !cfg.containsStep(id, port) {
			http.Error(w, "场景已变化，请重新打开", 409)
			return
		}
		// Do not probe arbitrary hosts. Only check a saved loopback service.
		status := "monitor"
		if v.Managed != "" {
			status = s.processes.Status(port).State
		} else if v.Unit != "" {
			status = unitStates([]string{v.Unit})[v.Unit]
		}
		ready := false
		if status == "running" || status == "monitor" {
			c, e := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", port), 450*time.Millisecond)
			if e == nil {
				ready = true
				c.Close()
			}
		}
		reply(map[string]any{"service": v, "ready": ready, "state": status})
		return
	}
	if !s.authorized(r) {
		http.Error(w, "请先验证本机托管密钥", 403)
		return
	}
	p, ok := cfg.Programs[v.Managed]
	if !ok || v.Managed == "" {
		http.Error(w, "尚未配置托管", 404)
		return
	}
	if r.URL.Path == "/api/logs" {
		reply(map[string]any{"status": s.processes.Status(port), "lines": s.processes.Logs(port)})
	} else {
		reply(p)
	}
}

type Workspace struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Steps []Step `json:"steps"`
}
type Step struct {
	Port int  `json:"port"`
	Open bool `json:"open"`
}

func (cfg *Config) saveWorkspace(a Action) (string, error) {
	ws := a.Workspace
	i := slices.IndexFunc(cfg.Workspaces, func(w Workspace) bool { return w.ID == ws.ID })
	if ws.ID != "" && i < 0 {
		return "", errors.New("场景已被修改，请刷新")
	}
	if a.Action == "removeWorkspace" {
		if i < 0 {
			return "", errors.New("找不到场景")
		}
		name := cfg.Workspaces[i].Name
		cfg.Workspaces = slices.Delete(cfg.Workspaces, i, i+1)
		return "删除场景 · " + name, nil
	}
	ws.Name = strings.TrimSpace(ws.Name)
	if ws.Name == "" || len(ws.Name) > 128 || len(ws.Steps) == 0 || len(ws.Steps) > 32 {
		return "", errors.New("请填写名称并选择 1 到 32 个服务")
	}
	seen := map[int]bool{}
	for _, step := range ws.Steps {
		k := slices.IndexFunc(cfg.Services, func(v Service) bool { return v.Port == step.Port })
		if k < 0 || seen[step.Port] || step.Open && cfg.Services[k].Protocol == "tcp" {
			return "", errors.New("请检查场景内的服务和网页选择")
		}
		seen[step.Port] = true
	}
	for j, w := range cfg.Workspaces {
		if j != i && w.Name == ws.Name {
			return "", errors.New("场景名称已存在")
		}
	}
	// Change the identifier on every edit to reject stale updates.
	ws.ID = rand.Text()
	if i >= 0 {
		cfg.Workspaces[i] = ws
	} else {
		if len(cfg.Workspaces) >= 64 {
			return "", errors.New("最多保存 64 个场景")
		}
		cfg.Workspaces = append(cfg.Workspaces, ws)
	}
	return "保存场景 · " + ws.Name, nil
}

// Port edits and removals must never silently retarget a saved scene.
func (cfg *Config) replaceStep(old int, v Service) {
	for i := len(cfg.Workspaces) - 1; i >= 0; i-- {
		w := &cfg.Workspaces[i]
		j := slices.IndexFunc(w.Steps, func(st Step) bool { return st.Port == old })
		if j < 0 {
			continue
		}
		w.Steps = slices.Clone(w.Steps)
		if v.Port == 0 {
			w.Steps = slices.Delete(w.Steps, j, j+1)
		} else {
			w.Steps[j].Port = v.Port
			if v.Protocol == "tcp" {
				w.Steps[j].Open = false
			}
		}
		w.ID = rand.Text()
		if len(w.Steps) == 0 {
			cfg.Workspaces = slices.Delete(cfg.Workspaces, i, i+1)
		}
	}
}

func (s *Server) importServices(a Action, cfg *Config) (string, error) {
	if len(a.Import) == 0 || len(a.Import) > 500 {
		return "", errors.New("每次可导入 1 到 500 个服务")
	}
	for _, v := range a.Import {
		if v.Managed != "" || v.Unit != "" {
			return "", errors.New("导入仅接受服务地址，不导入启停权限")
		}
		if _, err := s.apply(Action{Action: "save", Service: v}, cfg); err != nil {
			return "", fmt.Errorf("端口 %d：%w", v.Port, err)
		}
	}
	return fmt.Sprintf("导入 %d 个服务", len(a.Import)), nil
}

func (cfg Config) containsStep(id string, port int) bool {
	return slices.ContainsFunc(cfg.Workspaces, func(w Workspace) bool {
		return w.ID == id && slices.ContainsFunc(w.Steps, func(st Step) bool { return st.Port == port })
	})
}
