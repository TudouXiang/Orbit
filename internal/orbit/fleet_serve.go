package orbit

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
)

const fleetPortalPort = 9798

type fleetServeAction struct {
	ID      string `json:"id"`
	Op      string `json:"op"`
	Confirm bool   `json:"confirm"`
}

type fleetServeStatus struct {
	State      string `json:"state"`
	CanDisable bool   `json:"canDisable"`
	Message    string `json:"message"`
}

// A different token means a different gateway, even with the same host and
// account. Never send the token or its stored verifier back to the workbench.
func (m fleetMobile) revision() string { return fleetDigest("phone-portal:" + m.Digest) }

func (m fleetPortal) mount() Mount {
	dns, port, _ := net.SplitHostPort(m.Host)
	n, _ := strconv.Atoi(port)
	return Mount{Local: fleetPortalPort, Remote: n, DNS: dns}
}

func (f *fleetManager) startPortal(ln net.Listener) {
	srv := fleetHTTP(f.serveMobile)
	f.portal = srv
	go func() {
		err := srv.Serve(ln)
		if errors.Is(err, http.ErrServerClosed) {
			return
		}
		f.settings.Lock()
		defer f.settings.Unlock()
		if f.portal == srv {
			f.portal = nil
			f.mu.Lock()
			f.warning = "手机入口监听已中断，请检查本机 9798 端口"
			f.snapshots = [2][]byte{}
			f.mu.Unlock()
		}
	}()
}

func (f *fleetManager) mountConflict(m fleetPortal) bool {
	port := m.mount().Remote
	for _, saved := range f.server.currentConfig().Mounts {
		if saved.Remote == port || saved.target() == fleetPortalPort || saved.Local == fleetPortalPort {
			return true
		}
	}
	return false
}

// Route.Local only describes the root handler. Also guard subpaths, TCP,
// foreground sessions and named services before releasing or publishing 9798.
func (c serveConfig) otherPortalRef(host string) bool {
	for _, listener := range c.TCP {
		var target string
		if json.Unmarshal(listener["TCPForward"], &target) == nil && serveProxyPort("tcp://"+target) == fleetPortalPort {
			return true
		}
	}
	for addr, site := range c.Web {
		p, _ := servePort(addr)
		listener := c.TCP[uint16(p)]
		for path, handler := range site.Handlers {
			var target string
			if json.Unmarshal(handler["Proxy"], &target) == nil && serveProxyPort(target) == fleetPortalPort &&
				(addr != host || path != "/" || len(listener) != 1 || string(listener["HTTPS"]) != "true" || target != "http://"+serveLoopback(fleetPortalPort)) {
				return true
			}
		}
	}
	for _, group := range []map[string]serveConfig{c.Foreground, c.Services} {
		for _, nested := range group {
			if nested.otherPortalRef("") {
				return true
			}
		}
	}
	return false
}

// Use the same ordered read, validation, --set-path=/ write and readback
// as readTail/changeTail. Enforce the extra gateway check on every CLI read.
func (f *fleetManager) portalRunner(m fleetPortal) tailRunner {
	return func(args ...string) ([]byte, error) {
		b, err := f.tail(args...)
		if err == nil && len(args) == 3 && args[0] == "serve" && args[1] == "status" {
			var cfg serveConfig
			if json.Unmarshal(b, &cfg) != nil || cfg.otherPortalRef(m.Host) {
				return nil, errors.New("无法确认本机 9798 由手机入口独占，请手动核对 Serve 规则")
			}
		}
		return b, err
	}
}

func (f *fleetManager) portalState(m *fleetMobile, tail Tail) (fleetServeStatus, error) {
	target := m.mount()
	route, err := tail.routeAt(target.Remote, target.DNS)
	if err != nil {
		return fleetServeStatus{}, err
	}
	return f.describePortal(m, route), nil
}

func (f *fleetManager) describePortal(m *fleetMobile, route Route) fleetServeStatus {
	switch {
	case route.Remote != 0 && !m.mount().matches(route):
		return fleetServeStatus{"blocked", route.Local != fleetPortalPort, "端口由其他规则使用，Orbit 不会覆盖或移除它。请核对 Serve 规则。"}
	case f.mountConflict(m.fleetPortal):
		return fleetServeStatus{"blocked", route.Remote == 0, "与已保存的共享冲突，请先检查 Tailscale 页面。"}
	case route.Remote != 0 && !m.Owned:
		return fleetServeStatus{"manual", false, "已匹配手动规则。请由创建者关闭，Orbit 不会接管。"}
	case route.Remote != 0:
		if f.portal == nil || m.Revoked {
			return fleetServeStatus{"owned", false, "规则仍在，手机入口不可用。请先关闭共享。"}
		}
		return fleetServeStatus{"owned", false, "已核对域名、HTTPS 端口与本机 9798 的映射。"}
	case f.portal == nil || m.Revoked:
		return fleetServeStatus{"blocked", true, "未共享，令牌已撤销或监听未启动。请停用后重新配置。"}
	default:
		return fleetServeStatus{"free", true, "本机 9798 已就绪，HTTPS 端口空闲。"}
	}
}

func (f *fleetManager) savePortal(m fleetMobile, message string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	data := f.data
	data.Mobile = &m
	if m.Revoked {
		for id, ticket := range f.tickets {
			if ticket.Origin == "mobile:"+m.Digest {
				delete(f.tickets, id)
			}
		}
	}
	err := f.commitLocked(data, message)
	if err != nil && m.Revoked {
		f.data.Mobile = &m
		return errors.New("本次运行已拒绝手机访问，撤销状态未写入磁盘。重启前请修复目录权限并再次撤销")
	}
	return err
}

func (f *fleetManager) manageServe(a fleetServeAction) (fleetServeStatus, error) {
	var out fleetServeStatus
	if !f.settings.TryLock() {
		return out, errors.New("另一项入口操作尚未完成，请稍后再试")
	}
	defer f.settings.Unlock()
	f.mu.Lock()
	current := f.data.Mobile
	f.mu.Unlock()
	if f.closed || current == nil || !current.valid() || current.revision() != a.ID || len(current.Digest) != 43 {
		return out, errFleetStale
	}
	m := *current
	if a.Op != "status" && a.Op != "verify" && !a.Confirm {
		return out, errors.New("请确认对手机入口的操作")
	}
	if a.Op == "revoke" {
		m.Revoked = true
		return fleetServeStatus{"blocked", false, "令牌已撤销，请再核对共享。"}, f.savePortal(m, "撤销手机访问令牌")
	}
	if a.Op != "status" && a.Op != "verify" && a.Op != "open" && a.Op != "close" {
		return out, errors.New("不支持的共享操作")
	}
	if a.Op == "open" && (f.portal == nil || m.Revoked) || a.Op == "close" && !m.Owned {
		return out, errors.New("入口未就绪或规则不属于本入口，请重新核对")
	}
	state, tail, err := f.changePortal(m, a.Op)
	if err == nil && (a.Op == "open" || a.Op == "verify") && (state.State == "owned" || state.State == "manual") && f.portal != nil && !m.Revoked {
		// Never forward the user's token. Serve may require a different
		// Tailscale identity on the phone, so 403 is not a transport failure.
		target := m.mount()
		route, e := tail.routeAt(target.Remote, target.DNS)
		if e != nil || !target.matches(route) {
			return out, errors.New("共享状态已变化，请重新核对")
		}
		probe := f.probePortal(tail, route)
		switch probe.State {
		case "ok", "auth":
			state.Message += " HTTPS 可达，仍需在手机上验证身份。"
		default:
			state.Message += " " + probe.Message + "。请稍后重新核验。"
		}
	}
	return state, err
}

func (f *fleetManager) changePortal(m fleetMobile, op string) (fleetServeStatus, Tail, error) {
	f.server.writeMu.Lock()
	defer f.server.writeMu.Unlock()
	var out fleetServeStatus
	run := f.portalRunner(m.fleetPortal)
	if op == "open" || op == "close" {
		enable := op == "open"
		if m.Owned == enable || f.mountConflict(m.fleetPortal) {
			return out, Tail{}, errors.New("共享状态已变化，请重新核对")
		}
		// change performs both a fresh preflight and a readback. Do not
		// issue a second, redundant preflight against the same daemon.
		target := m.mount()
		defer f.server.states.invalidate()
		if err := run.change(fleetPortalPort, target.Remote, enable, target.DNS, false); err != nil {
			return out, Tail{}, err
		}
		m.Owned = enable
		message := "关闭手机入口共享"
		if enable {
			message = "开启手机入口共享"
		}
		if err := f.savePortal(m, message); err != nil {
			return out, Tail{}, errors.New("Serve 已变化，关联记录保存失败。请手动核对规则，勿重复操作")
		}
		if !enable {
			return f.describePortal(&m, Route{}), Tail{}, nil
		}
	}
	// One snapshot supplies the state, HTTPS probe and node identity.
	tail := run.read()
	state, err := f.portalState(&m, tail)
	if err != nil {
		return out, tail, err
	}
	if m.Owned && state.State != "owned" {
		// If an observed rule was removed or changed, never adopt a later
		// manual recreation, even if it points to the same local port.
		m.Owned = false
		if err := f.savePortal(m, "手机共享规则已变化，已解除关联"); err != nil {
			return out, tail, err
		}
	}
	return state, tail, nil
}
