package orbit

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"
)

// No command text, path or arguments come from the request. Delays are
// implemented in Orbit because shutdown.exe /t > 0 forces applications closed.
func fleetPower(action string) error {
	dir := filepath.Join(os.Getenv("SystemRoot"), "System32")
	switch action {
	case "shutdown", "restart":
		mode := "/s"
		if action == "restart" {
			mode = "/r"
		}
		cmd := exec.Command(filepath.Join(dir, "shutdown.exe"), mode, "/t", "0")
		hideWindow(cmd)
		return cmd.Run()
	case "lock":
		p := trayUser.NewProc("LockWorkStation")
		if err := p.Find(); err != nil {
			return err
		}
		ok, _, err := p.Call()
		if ok == 0 {
			return err
		}
		return nil
	case "sleep":
		p := syscall.NewLazyDLL(filepath.Join(dir, "powrprof.dll")).NewProc("SetSuspendState")
		if err := p.Find(); err != nil {
			return err
		}
		return fleetSuspend(p)
	}
	return errors.New("不支持此电源操作")
}

// SetSuspendState requires the caller's existing shutdown right to be enabled.
// It cannot add the right to an account that does not have it. Restore the
// original state after the call, including when a policy refuses sleep.
func fleetSuspend(suspend *syscall.LazyProc) error {
	process, err := syscall.GetCurrentProcess()
	if err != nil {
		return err
	}
	var token syscall.Token
	if err := syscall.OpenProcessToken(process, syscall.TOKEN_QUERY|syscall.TOKEN_ADJUST_PRIVILEGES, &token); err != nil {
		return err
	}
	defer token.Close()
	type shutdownPrivilege struct {
		count      uint32
		luid       [2]uint32
		attributes uint32
	}
	current := shutdownPrivilege{count: 1, attributes: 2} // SE_PRIVILEGE_ENABLED
	var previous shutdownPrivilege
	var size uint32
	lookup := scm.NewProc("LookupPrivilegeValueW")
	adjust := scm.NewProc("AdjustTokenPrivileges")
	ok, _, e := lookup.Call(0, uintptr(unsafe.Pointer(trayString("SeShutdownPrivilege"))), uintptr(unsafe.Pointer(&current.luid)))
	if ok == 0 {
		return e
	}
	ok, _, e = adjust.Call(uintptr(token), 0, uintptr(unsafe.Pointer(&current)), unsafe.Sizeof(previous), uintptr(unsafe.Pointer(&previous)), uintptr(unsafe.Pointer(&size)))
	if ok == 0 || e != syscall.Errno(0) {
		return e
	}
	if previous.count != 0 {
		defer func() { adjust.Call(uintptr(token), 0, uintptr(unsafe.Pointer(&previous)), 0, 0, 0) }()
	}
	ok, _, e = suspend.Call(0, 0, 0)
	if byte(ok) == 0 {
		return e
	}
	return nil
}
