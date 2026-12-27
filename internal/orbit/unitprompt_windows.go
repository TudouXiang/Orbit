package orbit

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// Only these individually verified Windows SCM service names can be elevated.
// No arbitrary service, plugin, executable, local binding or shell command.
func promptUnitSupported(name string) bool {
	switch name {
	case "MySQL84", "clash_verge_service", "MSSQLSERVER", "hasplms", "NahimicService":
		return true
	}
	return false
}

var promptBusy sync.Mutex

type unitShellExecuteInfo struct {
	size, mask                   uint32
	hwnd                         uintptr
	verb, file, params, cwd      *uint16
	show                         int32
	instance, idList, class, key uintptr
	hotkey                       uint32
	icon                         uintptr
	process                      syscall.Handle
}

var unitSystemDirectory = sync.OnceValues(func() (string, error) {
	var path [512]uint16
	length, _, _ := kernel.NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&path[0])), uintptr(len(path)))
	if length == 0 || length >= uintptr(len(path)) {
		return "", errors.New("无法确定 Windows 系统目录")
	}
	return syscall.UTF16ToString(path[:length]), nil
})

type unitPromptProcs struct {
	initialize, uninitialize, execute *syscall.LazyProc
}

// Resolve these libraries under the trusted system directory once, not once
// per approval. Both COM calls still run on the invoking thread each time.
var unitPromptAPIs = sync.OnceValues(func() (unitPromptProcs, error) {
	dir, err := unitSystemDirectory()
	if err != nil {
		return unitPromptProcs{}, err
	}
	ole := syscall.NewLazyDLL(filepath.Join(dir, "ole32.dll"))
	shell := syscall.NewLazyDLL(filepath.Join(dir, "shell32.dll"))
	p := unitPromptProcs{ole.NewProc("CoInitializeEx"), ole.NewProc("CoUninitialize"), shell.NewProc("ShellExecuteExW")}
	if p.initialize.Find() != nil || p.uninitialize.Find() != nil || p.execute.Find() != nil {
		return unitPromptProcs{}, errors.New("Windows 授权组件不可用")
	}
	return p, nil
})

func unitPromptParameters(name, action string) (string, error) {
	if !promptUnitSupported(name) || (action != "start" && action != "stop") {
		return "", errors.New("单次 Windows 授权只支持指定系统服务的启动或停止")
	}
	return action + " " + name, nil
}

func unitPromptFailure(err error) error {
	if errors.Is(err, syscall.Errno(1223)) {
		return errors.New("已取消 Windows 授权，未执行操作")
	}
	return errors.New("无法请求 Windows 授权，请在主机上检查登录状态与权限")
}

// The OS selects the system directory. No user-supplied path, environment
// expansion, command interpreter, elevated Orbit process, or stored token.
func launchUnitPrompt(name, action string) (uint32, error) {
	params, err := unitPromptParameters(name, action)
	if err != nil {
		return 0, err
	}
	dir, err := unitSystemDirectory()
	if err != nil {
		return 0, err
	}
	apis, err := unitPromptAPIs()
	if err != nil {
		return 0, err
	}
	verb, _ := syscall.UTF16PtrFromString("runas")
	file, _ := syscall.UTF16PtrFromString(filepath.Join(dir, "sc.exe"))
	args, _ := syscall.UTF16PtrFromString(params)
	cwd, _ := syscall.UTF16PtrFromString(dir)
	// SEE_MASK_NOCLOSEPROCESS | SEE_MASK_NOASYNC | SEE_MASK_FLAG_NO_UI.
	// The last flag suppresses error boxes but Windows still owns consent.
	info := unitShellExecuteInfo{mask: 0x40 | 0x100 | 0x400, verb: verb, file: file, params: args, cwd: cwd, show: syscall.SW_HIDE}
	info.size = uint32(unsafe.Sizeof(info))
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := apis.initialize.Call(0, 6)
	if int32(hr) < 0 {
		return 0, errors.New("Windows 授权组件初始化失败")
	}
	defer apis.uninitialize.Call()
	ok, _, launchErr := apis.execute.Call(uintptr(unsafe.Pointer(&info)))
	runtime.KeepAlive(info)
	if ok == 0 {
		return 0, unitPromptFailure(launchErr)
	}
	if info.process == 0 {
		return 0, errors.New("无法跟踪授权结果，请确认系统服务状态")
	}
	defer syscall.CloseHandle(info.process)
	if result, e := syscall.WaitForSingleObject(info.process, 20000); e != nil || result != syscall.WAIT_OBJECT_0 {
		return 0, errors.New("等待系统操作超时，请刷新确认状态，勿重复提交")
	}
	var code uint32
	if syscall.GetExitCodeProcess(info.process, &code) != nil {
		return 0, errors.New("无法读取系统操作结果，请刷新确认状态")
	}
	return code, nil
}

func promptUnit(name, action string) error {
	if _, err := unitPromptParameters(name, action); err != nil {
		return err
	}
	if !promptBusy.TryLock() {
		return errors.New("请先处理主机上已有的 Windows 授权")
	}
	defer promptBusy.Unlock()
	if elevated() {
		return errors.New("当前进程已提升，请使用普通控制")
	}
	manager, _, _ := openManager.Call(0, 0, 1)
	if manager == 0 {
		return errors.New("无法连接 Windows 服务管理器")
	}
	defer closeService.Call(manager)
	// Keep the original service handle throughout approval and verification.
	h, err := serviceHandle(manager, name, 0)
	if err != nil {
		return errors.New("无法核实已登记的系统服务")
	}
	defer closeService.Call(h)
	right := uintptr(0x10)
	if action == "stop" {
		right = 0x20
	}
	access, err := serviceHandle(manager, name, right)
	if err == nil {
		closeService.Call(access)
		return errors.New("当前账户已有此项操作权限，请直接操作")
	}
	if !errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
		return errors.New("无法核对 Windows 服务操作权限")
	}
	return confirmUnitAction(name, action, func() (uint32, error) { return serviceState(h) }, launchUnitPrompt)
}

func confirmUnitAction(name, action string, state func() (uint32, error), launch func(string, string) (uint32, error)) error {
	if _, err := unitPromptParameters(name, action); err != nil {
		return err
	}
	before, after := uint32(1), uint32(4) // SERVICE_STOPPED, SERVICE_RUNNING
	if action == "stop" {
		before, after = after, before
	}
	if v, err := state(); err != nil || v != before {
		return errors.New("服务状态已变化，请刷新后重试")
	}
	code, err := launch(name, action)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("Windows 服务操作未成功，系统返回码 %d", code)
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		v, err := state()
		if err != nil {
			return errors.New("无法核实授权后的服务状态，请刷新确认")
		}
		if v == after {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("系统服务未在预期时间内完成操作，请刷新确认")
		}
		time.Sleep(180 * time.Millisecond)
	}
}
