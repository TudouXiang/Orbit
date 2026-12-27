package orbit

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

func validJobKind(kind string) bool {
	switch kind {
	case "snapshot", "workspace", "backrest", "ntfy", "check", "certificate", "heartbeat":
		return true
	}
	return false
}

var heartbeatPath = regexp.MustCompile(`^/([A-Za-z0-9_-]+/)*ping/[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func heartbeatTarget(raw string, port int) bool {
	u, err := url.Parse(raw)
	// A ping UUID is a credential even though it is embedded in the URL.
	// HTTP is only acceptable on a loopback interface. The shared dialer
	// enforces the same rule again after DNS resolution.
	if err != nil || u.RawPath != "" || !okApp(connection{Kind: "healthchecks", Label: "Healthchecks", Base: raw, Secret: u.Path}, port) {
		return false
	}
	if u.Scheme == "http" && !net.ParseIP(u.Hostname()).IsLoopback() && !strings.EqualFold(u.Hostname(), "localhost") {
		return false
	}
	if strings.EqualFold(u.Hostname(), "hc-ping.com") {
		return u.Scheme == "https" && (u.Port() == "" || u.Port() == "443") && !strings.Contains(strings.TrimPrefix(u.Path, "/"), "/") && heartbeatPath.MatchString("/ping"+u.Path)
	}
	return heartbeatPath.MatchString(u.Path)
}

func (s *Server) validateTask(t jobTask) error {
	if !validJobKind(t.Kind) {
		return errors.New("任务类型不支持")
	}
	if (t.Kind != "ntfy" && t.Message != "") || (t.Kind != "heartbeat" && t.PingURL != "") {
		return errors.New("请检查任务参数")
	}
	if t.Notify != "" {
		ch, ok := s.hub.find(t.Notify)
		if !ok || ch.Kind != "ntfy" || t.Kind != "check" && t.Kind != "certificate" {
			return errors.New("提醒连接已变化，请重新选择 ntfy")
		}
	}
	switch t.Kind {
	case "snapshot":
		if t.Target != "" {
			return errors.New("快照目标无效")
		}
	case "heartbeat":
		if !s.hub.pluginEnabled("healthchecks") {
			return errors.New("Healthchecks 插件已停用")
		}
		if t.Target != "" || !heartbeatTarget(t.PingURL, s.port) {
			return errors.New("请使用 hc-ping.com 的 UUID 地址或自托管 /ping/UUID 地址，非本机地址必须使用 HTTPS")
		}
	case "workspace":
		cfg := s.currentConfig()
		if !slices.ContainsFunc(cfg.Workspaces, func(w Workspace) bool { return w.ID == t.Target && w.ID != "" && len(w.Steps) > 0 }) {
			return errors.New("场景已变化，请重新选择")
		}
	default:
		c, ok := s.hub.find(t.Target)
		if !ok || !okApp(c, s.port) {
			return errors.New("工具连接已变化，请重新选择")
		}
		switch t.Kind {
		case "backrest":
			if c.Kind != "backrest" || c.Param == "" {
				return errors.New("请先在 Backrest 连接中指定备份计划")
			}
		case "ntfy":
			if c.Kind != "ntfy" || strings.TrimSpace(t.Message) == "" || len(t.Message) > 4000 {
				return errors.New("请选择 ntfy 并填写消息")
			}
		case "certificate":
			if !strings.HasPrefix(c.Base, "https://") || t.Days < 1 || t.Days > 90 {
				return errors.New("请选择 HTTPS 地址，提醒天数为 1 至 90 天")
			}
		}
	}
	return nil
}

func (s *Server) executeTask(ctx context.Context, t jobTask) (string, error) {
	if err := s.validateTask(t); err != nil {
		return "", err
	}
	if ctx.Err() != nil {
		return "", errors.New("执行已取消")
	}
	switch t.Kind {
	case "snapshot":
		return "已保存服务与场景快照", s.captureJobs(t.Name)
	case "workspace":
		return s.runJobWorkspace(ctx, t.Target)
	case "heartbeat":
		if !s.hub.pinPlugin("healthchecks") {
			return "", errors.New("Healthchecks 插件已停用")
		}
		defer s.hub.unpinPlugin("healthchecks")
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.PingURL, nil)
		if err != nil {
			return "", errors.New("心跳地址无效")
		}
		req = req.WithContext(context.WithValue(ctx, appScheme{}, req.URL.Scheme))
		resp, err := appClient(s.port, true, 8*time.Second).Do(req)
		if err != nil {
			return "", errors.New("心跳发送失败，请检查目标地址和连接")
		}
		resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return "", fmt.Errorf("心跳未被接受 · HTTP %d", resp.StatusCode)
		}
		return "心跳已送达", nil
	}
	c, ok := s.hub.find(t.Target)
	if !ok {
		return "", errors.New("连接已变化，本次任务取消")
	}
	if t.Kind == "ntfy" || t.Kind == "backrest" {
		report := s.hub.invoke(ctx, c, true, t.Message)
		if report.State != "ok" {
			return "", errors.New("未确认执行结果，重试前请在工具中核实")
		}
		if t.Kind == "ntfy" {
			return "消息已提交给 ntfy", nil
		}
		return "已提交备份计划，请在 Backrest 查看结果", nil
	}
	note := "连接异常"
	if t.Kind == "certificate" {
		if !s.hub.pinPlugin(c.Kind) {
			return "", errors.New("插件已停用")
		}
		defer s.hub.unpinPlugin(c.Kind)
		if expiry, err := jobCertificate(ctx, c.Base, s.port, nil); err == nil {
			left := time.Until(expiry)
			note = "证书将于 " + expiry.Local().Format("2006-01-02") + " 到期"
			if left > time.Duration(t.Days)*24*time.Hour {
				return note, nil
			}
		} else {
			note = "证书不可验证，请检查有效期与连接"
		}
	} else {
		report := s.hub.invoke(ctx, c, false, "")
		if report.State == "ok" || report.State == "web" {
			return fmt.Sprintf("可访问 · %d ms", report.Elapsed), nil
		}
		if report.State == "warn" {
			note = "工具报告异常，请在工具集成中查看"
		}
		if report.Code != 0 {
			note += fmt.Sprintf(" · HTTP %d", report.Code)
		}
	}
	if t.Notify != "" {
		sent := false
		if channel, found := s.hub.find(t.Notify); found && channel.Kind == "ntfy" && ctx.Err() == nil {
			sent = s.hub.invoke(ctx, channel, true, "Orbit · "+t.Name+" · "+note).State == "ok"
		}
		if sent {
			note += " · 已发送提醒"
		} else {
			note += " · 提醒未送达"
		}
	}
	return "", errors.New(note)
}

// Only use the restricted dialer from the application client. No application
// URL, HTTP headers, credentials or response are sent during a TLS check.
func jobCertificate(parent context.Context, base string, management int, roots *x509.CertPool) (time.Time, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return time.Time{}, errors.New("目标必须使用 HTTPS")
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	ctx, cancel := context.WithTimeout(context.WithValue(parent, appScheme{}, "https"), 6*time.Second)
	defer cancel()
	tr := appClient(management, true, 6*time.Second).Transport.(*http.Transport)
	conn, err := tr.DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
	if err != nil {
		return time.Time{}, err
	}
	defer conn.Close()
	session := tls.Client(conn, &tls.Config{ServerName: u.Hostname(), RootCAs: roots, MinVersion: tls.VersionTLS12})
	if err := session.HandshakeContext(ctx); err != nil {
		return time.Time{}, err
	}
	return session.ConnectionState().PeerCertificates[0].NotAfter, nil
}

func (s *Server) runJobWorkspace(ctx context.Context, id string) (string, error) {
	cfg := s.currentConfig()
	i := slices.IndexFunc(cfg.Workspaces, func(w Workspace) bool { return w.ID == id })
	if i < 0 {
		return "", errors.New("场景已变化，已终止后续步骤")
	}
	w := cfg.Workspaces[i]
	for _, step := range w.Steps {
		if ctx.Err() != nil || !s.currentConfig().containsStep(id, step.Port) {
			return "", errors.New("场景已变化或任务超时")
		}
		index := slices.IndexFunc(cfg.Services, func(v Service) bool { return v.Port == step.Port })
		if index < 0 {
			return "", errors.New("场景对应服务已删除")
		}
		v := cfg.Services[index]
		control := "monitor"
		if v.Managed != "" {
			control = s.processes.Status(v.Port).State
		} else if v.Unit != "" {
			control = unitStates([]string{v.Unit})[v.Unit]
		}
		switch control {
		case "stopped":
			if err := s.mutate(Action{Action: "start", Port: v.Port, Service: v, Workspace: Workspace{ID: id}, Privileged: true}); err != nil {
				return "", fmt.Errorf("端口 %d 对应服务启动失败，请检查操作记录", v.Port)
			}
		case "monitor", "running", "starting":
		default:
			return "", fmt.Errorf("无法确认端口 %d 对应服务的状态", v.Port)
		}
		if !s.waitJobPort(ctx, id, v) {
			return "", fmt.Errorf("端口 %d 未就绪或场景已变化", v.Port)
		}
	}
	return fmt.Sprintf("场景已就绪 · %d 个服务", len(w.Steps)), nil
}

func (s *Server) waitJobPort(parent context.Context, id string, v Service) bool {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	dialer := net.Dialer{Timeout: 400 * time.Millisecond}
	for ctx.Err() == nil {
		if !s.currentConfig().containsStep(id, v.Port) {
			return false
		}
		ready := v.Managed == "" || s.processes.Status(v.Port).State == "running"
		if ready {
			conn, err := dialer.DialContext(ctx, "tcp4", "127.0.0.1:"+strconv.Itoa(v.Port))
			if err == nil {
				conn.Close()
				if v.Unit == "" || unitStates([]string{v.Unit})[v.Unit] == "running" {
					return true
				}
			}
		}
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
		}
	}
	return false
}
