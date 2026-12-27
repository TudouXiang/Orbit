package orbit

import (
	"errors"
	"fmt"
	"maps"
	"net"
	"runtime"
	"slices"
	"strings"
	"time"
)

type Action struct {
	ToolStartup    bool      `json:"-"`
	WindowsPrompt  bool      `json:"windowsPrompt"`
	ConfirmImpact  bool      `json:"confirmImpact"`
	Recovery       string    `json:"-"`
	SelfOnly       bool      `json:"selfOnly"`
	Workspace      Workspace `json:"workspace"`
	Minutes        int       `json:"minutes"`
	ExpectedExpiry *int64    `json:"expectedExpiry,omitempty"`
	ExpiryRetry    bool      `json:"-"`
	Program        *Program  `json:"program,omitempty"`
	Privileged     bool      `json:"-"`
	Import         []Service `json:"import,omitempty"`
	Action         string    `json:"action"`
	Port           int       `json:"port"`
	DNS            string    `json:"dns"`
	Service        Service   `json:"service"`
	Previous       *Service  `json:"previous,omitempty"`
}

func (s *Server) mutate(a Action) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	cfg := s.currentConfig()
	cfg.Services = slices.Clone(cfg.Services)
	cfg.Programs = maps.Clone(cfg.Programs)
	cfg.Workspaces = slices.Clone(cfg.Workspaces)
	cfg.Mounts = slices.Clone(cfg.Mounts)
	if a.Recovery != "" && !s.health.allowed(a.Recovery, a.Service, cfg) {
		return errors.New("监测规则已变化，本次操作取消")
	}
	message, err := s.apply(a, &cfg)
	if a.Recovery != "" && message != "" {
		message = "自动恢复 · " + message
	}
	if err == nil {
		s.health.manual(a)
	}
	if message == "" {
		return err
	}
	e := Event{Time: time.Now(), Text: message}
	if err != nil {
		e.Error = err.Error()
	}
	cfg.Events = append([]Event{e}, cfg.Events[:min(len(cfg.Events), 199)]...)
	saveErr := s.save(cfg)
	if saveErr != nil && a.Action == "mount" && err == nil && a.Minutes > 0 {
		m := cfg.Mounts[len(cfg.Mounts)-1]
		if undo := changeTail(m.target(), m.Remote, false, m.DNS, m.TCP); undo == nil {
			cfg.Mounts = cfg.Mounts[:len(cfg.Mounts)-1]
			saveErr = fmt.Errorf("临时共享未能保存，已经撤销：%w", saveErr)
		} else {
			saveErr = fmt.Errorf("临时共享可能仍有效，请立即检查 Tailscale Serve：%w", saveErr)
		}
	}
	if saveErr == nil && (a.Action == "save" || a.Action == "remove") && a.Port > 0 && !s.processes.Busy(a.Port) {
		if a.Action == "remove" || a.Service.Port != a.Port || a.Service.Managed == "" {
			s.processes.Forget(a.Port)
		}
	}
	s.configMu.Lock()
	// A failed file write can roll back a config edit, but not an OS or
	// Tailscale command. Keep its result and ownership in memory.
	if saveErr == nil || (a.Action != "save" && a.Action != "remove" && a.Action != "renew" && a.Action != "import" && a.Action != "saveWorkspace" && a.Action != "removeWorkspace") {
		s.config = cfg
	}
	s.retireBridges(s.config)
	s.states.invalidate()
	s.units.invalidate()
	s.configMu.Unlock()
	if saveErr != nil {
		return fmt.Errorf("配置保存失败，请检查磁盘和权限并核对实际状态：%w", saveErr)
	}
	return err
}

func validPort(n int) bool { return n > 0 && n <= 65535 }

func (s *Server) apply(a Action, cfg *Config) (string, error) {
	if a.Action == "expire" {
		return s.expire(a, cfg)
	}
	if a.Action == "saveWorkspace" || a.Action == "removeWorkspace" {
		return cfg.saveWorkspace(a)
	}
	if a.Action == "import" {
		return s.importServices(a, cfg)
	}
	idx, owned := -1, -1
	var v Service
	for i, svc := range cfg.Services {
		if svc.Port == a.Port {
			idx, v = i, svc
		}
	}
	for i, m := range cfg.Mounts {
		if m.Local == a.Port {
			owned = i
		}
	}
	if a.Workspace.ID != "" && !cfg.containsStep(a.Workspace.ID, a.Port) {
		return "", errors.New("场景已变化，请重新打开")
	}
	if (localBindingUnit(v.Unit) || localBindingUnit(a.Service.Unit)) && !a.Privileged {
		return "", errors.New("请先验证本机操作权限")
	}
	if (v.Managed != "" || a.Program != nil || a.Service.Managed != "") && !a.Privileged {
		return "", errors.New("请先验证本机托管密钥")
	}
	if a.Action == "save" {
		n := a.Service
		if !validPath(n.Path) || n.Protocol == "tcp" && n.Path != "" {
			return "", errors.New("网页路径应从 / 开始，TCP 服务无需路径")
		}
		if n.Managed != "" && n.Managed != v.Managed {
			return "", errors.New("无法引用其他托管程序")
		}
		if a.Port != 0 && (idx < 0 || v.Managed != "" && (a.Previous == nil || *a.Previous != v)) {
			return "", errors.New("服务已变化，请重新编辑")
		}
		if err := s.configureProgram(cfg, v, &n, a.Program); err != nil {
			return "", err
		}
		n.Name = strings.TrimSpace(n.Name)
		n.Unit = strings.TrimSpace(n.Unit)
		switch {
		case !validPort(n.Port) || !validPort(n.Remote):
			return "", errors.New("端口范围为 1 至 65535")
		case n.Port == s.port || n.Remote == s.port || s.guards[n.Port] != nil:
			return "", errors.New("请换一个端口，这个端口由 Orbit 使用")
		case n.Name == "" || len(n.Name) > 128 || len(n.Icon) > 32:
			return "", errors.New("请检查服务名称和图标")
		case n.Protocol != "http" && n.Protocol != "https" && n.Protocol != "tcp":
			return "", errors.New("请选用 HTTP、HTTPS 或 TCP 协议")
		case localBindingUnit(n.Unit) && (n.Port != localBindingPort(n.Unit) || runtime.GOOS != "windows" || !a.Privileged):
			return "", errors.New("启动适配器与服务端口不匹配或缺少授权")
		case n.Unit != "" && !validUnit(n.Unit):
			return "", errors.New("请在更多选项中检查系统服务名")
		}
		for i, item := range cfg.Services {
			if i != idx && item.Port == n.Port {
				return "", errors.New("本机端口已添加")
			}
		}
		if owned != -1 && (n.Port != v.Port || n.Remote != v.Remote || n.Protocol != v.Protocol) {
			return "", errors.New("请先关闭此服务的 Tailscale 共享")
		}
		if a.Port == 0 {
			cfg.Services = append(cfg.Services, n)
			return "添加服务 · " + n.Name, nil
		}
		if idx < 0 {
			return "", errors.New("服务已移除")
		}
		if a.Previous != nil && v != *a.Previous {
			return "", errors.New("服务已被修改，请刷新后重新编辑")
		}
		if n.Port != v.Port || n.Unit != v.Unit || n.Managed != v.Managed || n.Protocol != v.Protocol || n.Path != v.Path {
			cfg.replaceStep(v.Port, n)
		}
		cfg.Services[idx] = n
		return "更新服务 · " + n.Name, nil
	}
	if a.Port == 0 && (a.Action == "start" || a.Action == "stop" || a.Action == "restart") {
		units, err := listUnits()
		if err != nil {
			return "", err
		}
		for _, u := range units {
			if u.Name == a.Service.Unit && u.State != "unknown" {
				if localBindingUnit(u.Name) || strings.EqualFold(u.Name, "clash_verge_service") && a.Action != "start" && (!a.ConfirmImpact || !a.Privileged) {
					return "", errors.New("请核对操作权限和代理连接影响")
				}
				if (a.Action == "start") != (u.State == "stopped") {
					return "", errors.New("服务状态已变化，请刷新后重试")
				}
				return actOnUnit(u.Name, u.Title, a.Action)
			}
		}
		return "", errors.New("无法确认系统服务，请刷新后重试")
	}
	if idx < 0 || !validPort(a.Port) || a.Port == s.port {
		return "", errors.New("无效服务")
	}
	if v != a.Service {
		return "", errors.New("配置已变化，请刷新后重试")
	}
	switch a.Action {
	case "remove":
		if s.processes.Busy(v.Port) {
			return "", errors.New("请先停止托管程序")
		}
		delete(cfg.Programs, v.Managed)
		if owned != -1 {
			return "", errors.New("请先关闭此服务的 Tailscale 共享")
		}
		cfg.replaceStep(v.Port, Service{})
		cfg.Services = append(cfg.Services[:idx], cfg.Services[idx+1:]...)
		return "移除服务 · " + v.Name, nil
	case "start", "stop", "restart":
		if v.Managed != "" {
			prog, ok := cfg.Programs[v.Managed]
			if !ok {
				return "", errors.New("托管配置缺失")
			}
			if a.ToolStartup && (!prog.WithOrbit || managedToolID(prog) == "" || s.processes.Busy(v.Port)) {
				return "", errors.New("启动设置已变化")
			}
			if id := managedToolID(prog); id != "" && a.Action != "stop" {
				if !s.hub.pinPlugin(id) {
					return "", errors.New("请先启用对应的工具插件")
				}
				defer s.hub.unpinPlugin(id)
			}
			label := map[string]string{"start": "启动", "stop": "停止", "restart": "重启"}[a.Action]
			return label + "程序 · " + v.Name, s.processes.Control(v.Port, prog, a.Action)
		}
		if v.Unit == "" {
			return "", errors.New("请先关联系统服务")
		}
		if (v.Unit == localPaseo || strings.EqualFold(v.Unit, "clash_verge_service")) && a.Action != "start" && (!a.ConfirmImpact || a.Recovery != "" || !a.Privileged) {
			return "", errors.New("此操作可能中断当前连接，请在服务详情手动确认")
		}
		if a.WindowsPrompt {
			if !a.Privileged || a.Recovery != "" || a.Workspace.ID != "" || a.Action == "restart" || !promptUnitSupported(v.Unit) || unitRestrictions([]string{v.Unit})[v.Unit] == "" {
				return "", errors.New("仅限手动确认已登记的受限 Windows 服务")
			}
			expected := "running"
			if a.Action == "start" {
				expected = "stopped"
			}
			if unitStates([]string{v.Unit})[v.Unit] != expected {
				return "", errors.New("系统服务状态已变化，请刷新后重试")
			}
			return "Windows 单次授权 · " + v.Name + " · " + a.Action, promptUnit(v.Unit, a.Action)
		}
		return actOnUnit(v.Unit, v.Name, a.Action)
	case "repair", "restrict":
		if owned < 0 || v.Protocol != "http" {
			return "", errors.New("仅支持修复自建的网页共享")
		}
		m := &cfg.Mounts[owned]
		if a.DNS != m.DNS || m.Guard != 0 || m.TCP || m.Remote != v.Remote || (a.Action == "repair" && !rejectsHostAt(*m, v.Path)) {
			return "", errors.New("未检测到对应的域名拒绝，未更改共享")
		}
		return "切换为仅本人共享 · " + v.Name, s.protect(m, m.Local)
	case "renew":
		if owned < 0 || !validMinutes(a.Minutes) {
			return "", errors.New("请检查共享时长")
		}
		m := &cfg.Mounts[owned]
		if a.ExpectedExpiry == nil || *a.ExpectedExpiry != m.Expires || a.DNS != m.DNS {
			return "", errors.New("共享规则已变化，请刷新")
		}
		r, e := readTail().routeAt(m.Remote, m.DNS)
		if e != nil {
			return "", e
		}
		if !m.matches(r) {
			return "", errors.New("共享已变化，无法续期")
		}
		m.Expires = deadlineFor(a.Minutes)
		return "修改共享时长 · " + v.Name, nil
	case "mount":
		if !cfg.Gateway && (v.Port == 3430 || v.Remote == 3430) {
			if _, entries := s.gatewayProfile(loadTailAccess(s.file)); findGateway(entries, 3430).Remote != 0 {
				return "", errors.New("请在设置 → 插件设置 → Magpie 入口管理此共享")
			}
		}
		if cfg.Gateway && (v.Port == 3430 || v.Port == 9098 || gatewayFor(v.Remote).Remote != 0) {
			return "", errors.New("请在设置 → 插件设置 → 原 Harbor 入口管理此共享")
		}
		if !validMinutes(a.Minutes) {
			return "", errors.New("请检查共享时长")
		}
		if owned != -1 || !validPort(v.Remote) || v.Remote == s.port {
			return "", errors.New("请检查共享状态和远程端口")
		}
		conn, err := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", v.Port), time.Second)
		if err != nil {
			return "", errors.New("本机端口未监听，请先启动服务")
		}
		conn.Close()
		m := Mount{Local: v.Port, Remote: v.Remote, DNS: a.DNS, TCP: v.Protocol != "http", Expires: deadlineFor(a.Minutes)}
		if a.SelfOnly && m.TCP {
			return "", errors.New("仅本人共享只支持 HTTP 网页")
		}
		if a.SelfOnly {
			err = s.protect(&m, 0)
		} else {
			err = s.publish(m, 0)
		}
		if err == nil || errors.Is(err, errServeUnconfirmed) {
			cfg.Mounts = append(cfg.Mounts, m)
		}
		return fmt.Sprintf("开启共享 · %s :%d → :%d", v.Name, m.Local, m.Remote), err
	case "unmount", "forget":
		if owned < 0 {
			return "", errors.New("外部规则仅供查看")
		}
		m := cfg.Mounts[owned]
		if a.ExpectedExpiry != nil && *a.ExpectedExpiry != m.Expires {
			return "", errors.New("共享时长已被修改，请刷新后重试")
		}
		if m.DNS != a.DNS {
			return "", errors.New("节点不匹配")
		}
		var err error
		if a.Action == "forget" {
			t := readTail()
			r, e := t.routeAt(m.Remote, m.DNS)
			if e != nil {
				return "", e
			}
			if m.matches(r) {
				return "", errors.New("规则仍在使用")
			}
		} else {
			err = changeTail(m.target(), m.Remote, false, m.DNS, m.TCP)
		}
		if err == nil {
			cfg.Mounts = append(cfg.Mounts[:owned], cfg.Mounts[owned+1:]...)
		}
		return fmt.Sprintf("关闭共享 · %s :%d", v.Name, m.Remote), err
	}
	return "", errors.New("操作不支持")
}

func actOnUnit(unit, name, action string) (string, error) {
	label := map[string]string{"start": "启动", "stop": "停止", "restart": "重启"}[action]
	return label + "服务 · " + name + " (" + unit + ")", controlUnit(unit, action)
}
