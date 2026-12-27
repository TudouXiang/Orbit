package orbit

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	bindingRoot = `D:\WorkSoftware\LocalServices`
	bindingNode = `C:\Program Files\nodejs\node.exe`
	paseoHome   = bindingRoot + `\PaseoLocal\data`
	paseoCLI    = `PaseoLocal\node_modules\@getpaseo\cli\bin\paseo`
	paseoServer = bindingRoot + `\PaseoLocal\node_modules\@getpaseo\server\dist\`
)

type localApp struct {
	port, web int
	exe       string
	args      []string
	line      string
}

var localApps = map[string]localApp{
	localHarbor: {8420, 0, bindingNode, []string{`Harbor\server.cjs`}, `Start-LocalApp 8420 'Harbor\harbor' $node 'Harbor\server.cjs'`},
	localPanel:  {9098, 0, bindingNode, []string{"panel.cjs"}, `Start-LocalApp 9098 panel $node 'panel.cjs'`},
	localPaseo:  {6767, 0, bindingNode, []string{paseoCLI, "daemon", "run"}, `Start-LocalApp 6767 paseo $node 'PaseoLocal\node_modules\@getpaseo\cli\bin\paseo daemon run'`},
	localMagpie: {3425, 3430, bindingRoot + `\Magpie\magpie-cli.exe`, []string{"serve", "--web=127.0.0.1:3430"}, `Start-LocalApp 3430 magpie "$PSScriptRoot\Magpie\magpie-cli.exe" 'serve --web=127.0.0.1:3430'`},
}

var (
	bindingBusy        sync.Mutex
	bindingImage       = kernel.NewProc("QueryFullProcessImageNameW")
	errBindingIdentity = errors.New("监听程序或启动参数不匹配，未操作。请核对本机服务与启动配置")
	errBindingProfile  = errors.New("无法验证本机原始启动配置，请核对 LocalServices 目录")
)

func bindingRead(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, errBindingProfile
	}
	defer file.Close()
	const maxBytes = 64 << 10
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, errBindingProfile
	}
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil || len(data) > maxBytes {
		return nil, errBindingProfile
	}
	return data, nil
}

// Recognize the fixed installation without running the shared startup script,
// which would otherwise also start unrelated programs. No script text is
// interpolated into an executable, argument, or shell command.
func (app localApp) matchesScript(script string) bool {
	counts := make(map[string]int)
	for line := range strings.SplitSeq(script, "\n") {
		counts[strings.TrimSuffix(line, "\r")]++
	}
	has := func(line string) bool { return counts[line] == 1 }
	launches := counts[app.line]
	if app.port == 8420 {
		// Harbor can be disabled at sign-in and still started manually.
		launches += counts["# "+app.line]
	}
	if !has("Set-Location $PSScriptRoot") || launches != 1 {
		return false
	}
	if app.exe == bindingNode && !has(`$node='C:\Program Files\nodejs\node.exe'`) {
		return false
	}
	switch app.port {
	case 6767:
		return has(`$env:PASEO_HOME="$PSScriptRoot\PaseoLocal\data"`) && has(`$env:PASEO_LISTEN='127.0.0.1:6767'`) &&
			has(`$env:PASEO_WEB_UI_ENABLED='true'`) && has(`$env:PASEO_RELAY_ENABLED='false'`)
	case 3425:
		return has(`$env:DO_NOT_TRACK='1'`) && has(`$env:MAGPIE_WEB_KEY=((Get-Content "$PSScriptRoot\Magpie.url" | Where-Object {$_ -like "URL=*"}) -split "k=")[-1]`)
	}
	return true
}

func (app localApp) checkProfile() error {
	data, err := bindingRead(bindingRoot + `\Start-LocalServices.ps1`)
	if err != nil || !app.matchesScript(string(data)) {
		return errBindingProfile
	}
	paths := []string{app.exe}
	if app.exe == bindingNode {
		paths = append(paths, filepath.Join(bindingRoot, app.args[0]))
	}
	for _, path := range paths {
		if info, e := os.Stat(path); e != nil || !info.Mode().IsRegular() {
			return errBindingProfile
		}
	}
	return nil
}

// Magpie's existing installation keeps the key in its shortcut. Retrieve it
// only immediately before an explicit launch. Never pass it on the command
// line, via a global environment mutation, a log, or an Orbit config file.
func bindingMagpieKey(content string) (string, error) {
	var key string
	for line := range strings.SplitSeq(content, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "URL=") {
			continue
		}
		pos := strings.LastIndex(line, "k=")
		if key != "" || pos < 4 {
			return "", errBindingProfile
		}
		key = line[pos+2:]
		if key == "" || len(key) > 4096 || strings.ContainsAny(key, "\r\n\x00") {
			return "", errBindingProfile
		}
	}
	if key == "" {
		return "", errBindingProfile
	}
	return key, nil
}

func (app localApp) environment() ([]string, error) {
	env := os.Environ()
	switch app.port {
	case 6767:
		env = append(env, "PASEO_HOME="+paseoHome, "PASEO_LISTEN=127.0.0.1:6767", "PASEO_WEB_UI_ENABLED=true", "PASEO_RELAY_ENABLED=false")
	case 3425:
		data, err := bindingRead(bindingRoot + `\Magpie.url`)
		if err != nil {
			return nil, err
		}
		key, err := bindingMagpieKey(string(data))
		if err != nil {
			return nil, err
		}
		env = append(env, "DO_NOT_TRACK=1", "MAGPIE_WEB_KEY="+key)
	}
	return env, nil
}

// One kernel table read, regardless of the number of configured bindings.
// Ignore Tailscale's listener on its own IP, even if it has the same port.
type bindingListeners map[int]uint32

func bindingPorts(target int) (bindingListeners, error) {
	table, err := tcpOwnerTable(syscall.AF_INET, 3)
	if err != nil || len(table) < 4 {
		return nil, errBindingIdentity
	}
	n := int(binary.LittleEndian.Uint32(table))
	table = table[4:]
	if n < 0 || n > len(table)/24 {
		return nil, errBindingIdentity
	}
	owners := make(bindingListeners, 5)
	for i := 0; i < n; i++ {
		row := table[i*24:][:24]
		ip := binary.BigEndian.Uint32(row[4:])
		if ip != 0x7f000001 && ip != 0 {
			continue
		}
		port := int(binary.BigEndian.Uint16(row[8:]))
		switch port {
		case target, 6767, 8420, 9098, 3425, 3430:
		default:
			continue
		}
		pid := binary.LittleEndian.Uint32(row[20:])
		old, exists := owners[port]
		if ip == 0 || exists && old != pid {
			pid = 0
		}
		owners[port] = pid
	}
	return owners, nil
}

func (app localApp) owner(ports bindingListeners) (uint32, string) {
	if ports == nil {
		return 0, "unknown"
	}
	pid, exists := ports[app.port]
	web, hasWeb := ports[app.web]
	if !exists && !hasWeb {
		return 0, "stopped"
	}
	if pid == 0 || app.web != 0 && web != pid {
		return 0, "unknown"
	}
	return pid, "running"
}

func (app localApp) isImage(h syscall.Handle) bool {
	var path [512]uint16
	n := uint32(len(path))
	ok, _, _ := bindingImage.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&path[0])), uintptr(unsafe.Pointer(&n)))
	return ok != 0 && n <= uint32(len(path)) && strings.EqualFold(syscall.UTF16ToString(path[:n]), app.exe)
}

// A workspace, health check and dashboard can ask for partly overlapping sets
// at the same instant. Collapse that burst into a single native table read.
// Mutations always take fresh measurements, including the port recheck.
var bindingStateCache struct {
	sync.Mutex
	until  time.Time
	states map[string]string
}

func invalidateBindingStates() {
	bindingStateCache.Lock()
	bindingStateCache.until = time.Time{}
	bindingStateCache.Unlock()
}

func collectBindingStates() map[string]string {
	result := make(map[string]string, len(localApps))
	ports, _ := bindingPorts(0)
	for name, app := range localApps {
		pid, state := app.owner(ports)
		if state == "running" {
			h, err := syscall.OpenProcess(0x1000, false, pid)
			if err != nil || !app.isImage(h) {
				state = "unknown"
			}
			if err == nil {
				syscall.CloseHandle(h)
			}
		}
		result[name] = state
	}
	return result
}

// Snapshots are immutable. Reuse one for single-unit proxy checks as well.
func bindingStateSnapshot() map[string]string {
	cache := &bindingStateCache
	cache.Lock()
	defer cache.Unlock()
	if time.Now().After(cache.until) {
		cache.states = collectBindingStates()
		cache.until = time.Now().Add(250 * time.Millisecond)
	}
	return cache.states
}

func localBindingStates(names []string) map[string]string {
	result := make(map[string]string, len(names))
	if len(names) == 0 {
		return result
	}
	current := bindingStateSnapshot()
	for _, name := range names {
		state, ok := current[name]
		if !ok {
			state = "unknown"
		}
		result[name] = state
	}
	return result
}

func localBindingControl(unit, action string) error {
	app, ok := localApps[unit]
	if !ok || action != "start" && action != "stop" && action != "restart" {
		return errors.New("不支持此本机程序或操作")
	}
	if !bindingBusy.TryLock() {
		return errors.New("另一个本机程序操作正在执行")
	}
	defer bindingBusy.Unlock()
	defer invalidateBindingStates()
	return app.controlLocked(action, false)
}

// Caller holds bindingBusy, including during a WebKey change and its rollback.
func (app localApp) controlLocked(action string, cancelFailedStart bool) error {
	if err := app.checkProfile(); err != nil {
		return err
	}
	var env []string
	var err error
	// Validate the launch configuration before stopping a running instance.
	if action != "stop" {
		env, err = app.environment()
		if err != nil {
			return err
		}
	}
	if action != "start" {
		if err := app.stop(); err != nil {
			return err
		}
	}
	if action == "stop" {
		return nil
	}
	return app.startChecked(bindingRoot, env, cancelFailedStart)
}

func (app localApp) start(dir string, env []string) error {
	return app.startChecked(dir, env, false)
}

func (app localApp) startChecked(dir string, env []string, cancelFailedStart bool) (result error) {
	ports, err := bindingPorts(app.port)
	if err != nil {
		return err
	}
	if _, state := app.owner(ports); state != "stopped" {
		return errors.New("端口已占用，未重复启动")
	}
	cmd := exec.Command(app.exe, app.args...)
	cmd.Dir, cmd.Env = dir, env
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000200} // CREATE_NO_WINDOW | CREATE_NEW_PROCESS_GROUP
	if err := cmd.Start(); err != nil {
		return errors.New("无法启动本机程序，请核对文件权限和依赖")
	}
	// The child has its own environment now. Its wait goroutine must not
	// retain a reference to Magpie's credential for the life of the service.
	cmd.Env = nil
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	if cancelFailedStart {
		// A slow process must not start listening with a rejected key after
		// rollback. Only this child handle is ours, never a PID from a port.
		defer func() {
			if result != nil && cmd.Process.Kill() == nil {
				select {
				case <-done:
				case <-time.After(2 * time.Second):
				}
			}
		}()
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-done:
			return errors.New("本机程序已退出，请核对本机配置")
		case <-time.After(180 * time.Millisecond):
		}
		ports, err := bindingPorts(app.port)
		if err != nil {
			return err
		}
		pid, state := app.owner(ports)
		if state != "running" {
			continue
		}
		if app.port != 6767 {
			if int(pid) != cmd.Process.Pid {
				return errBindingIdentity
			}
			return nil
		}
		// Paseo forks a supervisor and then a worker.
		handles, err := app.verify(pid, false)
		if err != nil {
			return err
		}
		handles.close()
		return nil
	}
	return errors.New("已提交启动，端口尚未就绪，请稍后刷新")
}

func (app localApp) stop() error {
	ports, err := bindingPorts(app.port)
	if err != nil {
		return err
	}
	pid, state := app.owner(ports)
	if state != "running" {
		return errBindingIdentity
	}
	target, err := app.verify(pid, app.port != 6767)
	if err != nil {
		return err
	}
	defer target.close()
	if app.port == 6767 {
		// This installation supports the daemon lifecycle RPC. Never pass --force,
		// stop the supervisor by PID, or reap the current user's terminal workers.
		ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bindingNode, paseoCLI, "daemon", "stop", "--home", paseoHome, "--keep-terminals", "--timeout", "12")
		cmd.Dir = bindingRoot
		cmd.Env, _ = app.environment()
		hideWindow(cmd)
		if !target.samePaseo() {
			return errBindingIdentity
		}
		if cmd.Run() != nil {
			return errors.New("Paseo 未确认正常关闭，未强制结束进程")
		}
	} else if syscall.TerminateProcess(target.process, 1) != nil {
		return errors.New("无法停止已验证的程序，请检查权限")
	}
	if exit, err := syscall.WaitForSingleObject(target.process, 5000); err != nil || exit != syscall.WAIT_OBJECT_0 {
		return errors.New("程序尚未退出，请刷新重试")
	}
	ports, err = bindingPorts(app.port)
	if _, state := app.owner(ports); err != nil || state != "stopped" {
		return errors.New("端口仍在使用，请核对监听进程")
	}
	return nil
}
