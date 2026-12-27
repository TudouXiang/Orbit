package orbit

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

func magpieGatewayKey(_ Mount, _ *http.Transport) func() (string, error) {
	return func() (string, error) {
		if !magpieWebTargetReady() {
			return "", errors.New("Magpie 未运行")
		}
		return magpieWebKey()
	}
}

const (
	magpieShortcutPath = bindingRoot + "\\Magpie.url"
	magpieShortcutURL  = "URL=http://127.0.0.1:3430/?k="
)

var (
	magpieReplaceFile = kernel.NewProc("ReplaceFileW")
	magpieKeyLock     sync.RWMutex
	errMagpieKeyWrite = errors.New("无法更新 Magpie.url，请检查文件及目录权限")
	errMagpieBusy     = errors.New("本机程序正在操作，请稍后重试")
)

// Require the local web endpoint and a single unambiguous URL. Remember the
// offset so the rewrite preserves the BOM, CRLFs and unrelated shortcut fields.
func parseMagpieShortcut(data string) (string, int, error) {
	if strings.ContainsRune(data, 0) {
		return "", 0, errBindingProfile
	}
	var key string
	var start, pos int
	for raw := range strings.SplitAfterSeq(data, "\n") {
		line := strings.TrimSuffix(strings.TrimSuffix(raw, "\n"), "\r")
		name, _, found := strings.Cut(line, "=")
		if found && strings.EqualFold(strings.TrimSpace(name), "URL") {
			value, ok := strings.CutPrefix(line, magpieShortcutURL)
			if !ok || key != "" || !validMagpieKey(value) {
				return "", 0, errBindingProfile
			}
			key, start = value, pos+len(magpieShortcutURL)
		}
		pos += len(raw)
	}
	if key == "" {
		return "", 0, errBindingProfile
	}
	return key, start, nil
}

func readMagpieShortcut(path string) (string, error) {
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return "", errBindingProfile
	}
	data, err := bindingRead(path)
	return string(data), err
}

func magpieWebKey() (string, error) {
	// Never hand out a tentative key while a restart or rollback is ongoing.
	if !magpieKeyLock.TryRLock() {
		return "", errMagpieBusy
	}
	defer magpieKeyLock.RUnlock()
	data, err := readMagpieShortcut(magpieShortcutPath)
	if err != nil {
		return "", err
	}
	key, _, err := parseMagpieShortcut(data)
	return key, err
}

func magpieWebTargetReady() bool {
	// The native snapshot requires both loopback ports to be owned by the
	// same PID and checks that its executable is the installed Magpie CLI.
	if !magpieKeyLock.TryRLock() {
		return false
	}
	defer magpieKeyLock.RUnlock()
	return bindingStateSnapshot()[localMagpie] == "running"
}

// Use ReplaceFileW to retain the installed shortcut's ACL and metadata. Do
// not persist a backup containing the previous key, or clobber external edits.
func replaceMagpieShortcut(path, before, after string) error {
	if len(after) > 64<<10 {
		return errMagpieKeyWrite
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".magpie-*.tmp")
	if err != nil {
		return errMagpieKeyWrite
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.WriteString(after); err == nil {
		err = tmp.Sync()
	}
	if tmp.Close() != nil || err != nil {
		return errMagpieKeyWrite
	}
	dest, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return errMagpieKeyWrite
	}
	src, err := syscall.UTF16PtrFromString(tmp.Name())
	if err != nil {
		return errMagpieKeyWrite
	}
	if current, err := readMagpieShortcut(path); err != nil || current != before {
		return errors.New("Magpie.url 已发生变化，请刷新后再试")
	}
	ok, _, _ := magpieReplaceFile.Call(uintptr(unsafe.Pointer(dest)), uintptr(unsafe.Pointer(src)), 0, 0, 0, 0)
	if ok == 0 {
		return errMagpieKeyWrite
	}
	return nil
}

func setMagpieWebKey(key string) error {
	if !bindingBusy.TryLock() {
		return errMagpieBusy
	}
	defer bindingBusy.Unlock()
	magpieKeyLock.Lock()
	defer magpieKeyLock.Unlock()
	defer invalidateBindingStates()
	app := localApps[localMagpie]
	if err := app.checkProfile(); err != nil {
		return err
	}
	return updateMagpieShortcut(magpieShortcutPath, key, func() string {
		return collectBindingStates()[localMagpie]
	}, func(action string) error {
		return app.controlLocked(action, action == "restart")
	})
}

func updateMagpieShortcut(path, key string, state func() string, control func(string) error) error {
	if !validMagpieKey(key) {
		return errors.New("Magpie WebKey 需为 16–4096 位字母、数字或 -._~")
	}
	before, err := readMagpieShortcut(path)
	if err != nil {
		return err
	}
	old, start, err := parseMagpieShortcut(before)
	if err != nil || old == key {
		return err
	}
	initial := state()
	if initial != "running" && initial != "stopped" {
		return errBindingIdentity
	}
	after := before[:start] + key + before[start+len(old):]
	if err := replaceMagpieShortcut(path, before, after); err != nil {
		return err
	}
	if initial == "stopped" || control("restart") == nil {
		return nil
	}
	if err := replaceMagpieShortcut(path, after, before); err != nil {
		return errors.New("Magpie 重启失败，无法还原 Magpie.url，请检查快捷方式和运行状态")
	}
	switch state() {
	case "stopped":
		if control("start") != nil {
			return errors.New("已恢复旧 WebKey，Magpie 启动失败，请检查配置后手动启动")
		}
	case "running":
		// The original process may have refused to stop. Leave it untouched.
	default:
		return errors.New("已恢复旧 WebKey，无法确认 Magpie 运行状态，请检查监听端口")
	}
	return errors.New("Magpie 重启失败，已恢复旧 WebKey")
}
