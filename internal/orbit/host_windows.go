package orbit

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unsafe"
)

// Use Windows' read-only tables rather than spawning PowerShell on every poll.
var (
	kernel       = syscall.NewLazyDLL("kernel32.dll")
	getTimes     = kernel.NewProc("GetSystemTimes")
	getMemory    = kernel.NewProc("GlobalMemoryStatusEx")
	getDiskFree  = kernel.NewProc("GetDiskFreeSpaceExW")
	tickCount    = kernel.NewProc("GetTickCount64")
	hostOSName   = sync.OnceValue(windowsName)
	scm          = syscall.NewLazyDLL("advapi32.dll")
	getTable     = syscall.NewLazyDLL(filepath.Join(os.Getenv("SystemRoot"), "System32", "iphlpapi.dll")).NewProc("GetExtendedTcpTable")
	openManager  = scm.NewProc("OpenSCManagerW")
	closeService = scm.NewProc("CloseServiceHandle")
	listServices = scm.NewProc("EnumServicesStatusExW")
	openService  = scm.NewProc("OpenServiceW")
	queryService = scm.NewProc("QueryServiceStatus")
	startService = scm.NewProc("StartServiceW")
	stopService  = scm.NewProc("ControlService")
)

func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

func validSystemUnit(name string) bool {
	s, err := syscall.UTF16FromString(name)
	return err == nil && len(s) > 1 && len(s) <= 257 && strings.TrimSpace(name) == name &&
		!strings.ContainsAny(name, "/\\") && strings.IndexFunc(name, unicode.IsControl) < 0 &&
		!strings.HasPrefix(name, "-")
}

func processNames() map[uint32]string {
	result := map[uint32]string{}
	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return result
	}
	defer syscall.CloseHandle(snap)
	var proc syscall.ProcessEntry32
	proc.Size = uint32(unsafe.Sizeof(proc))
	for err := syscall.Process32First(snap, &proc); err == nil; err = syscall.Process32Next(snap, &proc) {
		result[proc.ProcessID] = syscall.UTF16ToString(proc.ExeFile[:])
	}
	return result
}

// SERVICE_STATUS_PROCESS follows two pointers in ENUM_SERVICE_STATUS_PROCESSW.
type serviceEntry struct {
	name, display                                                          *uint16
	kind, state, controls, code, svcCode, checkpoint, waitHint, pid, flags uint32
}

func eachService(flags uintptr, visit func(serviceEntry)) error {
	manager, _, openErr := openManager.Call(0, 0, 4) // SC_MANAGER_ENUMERATE_SERVICE
	if manager == 0 {
		return openErr
	}
	defer closeService.Call(manager)
	var need, count, resume uint32
	buf := make([]byte, 256<<10) // maximum page size
	defer runtime.KeepAlive(buf)
	for {
		ok, _, err := listServices.Call(manager, 0, 0x30, flags, uintptr(unsafe.Pointer(&buf[0])),
			uintptr(len(buf)), uintptr(unsafe.Pointer(&need)), uintptr(unsafe.Pointer(&count)),
			uintptr(unsafe.Pointer(&resume)), 0)
		if ok == 0 && err != syscall.ERROR_MORE_DATA {
			return err
		}
		for _, svc := range unsafe.Slice((*serviceEntry)(unsafe.Pointer(&buf[0])), count) {
			if svc.name != nil {
				visit(svc)
			}
		}
		if ok != 0 {
			return nil
		}
		if count == 0 {
			return err
		}
	}
}

func serviceString(p *uint16) string {
	if p == nil {
		return ""
	}
	n := 0
	for n < 256 && *(*uint16)(unsafe.Add(unsafe.Pointer(p), n*2)) != 0 {
		n++
	}
	return syscall.UTF16ToString(unsafe.Slice(p, n))
}

func activeServices() map[uint32]string {
	units := map[uint32]string{}
	err := eachService(1, func(svc serviceEntry) {
		if svc.pid == 0 {
			return
		}
		if _, ok := units[svc.pid]; ok {
			units[svc.pid] = ""
			return
		}
		units[svc.pid] = serviceString(svc.name)
	})
	if err != nil {
		return nil
	}
	return units
}

func listUnits() ([]Unit, error) {
	var result []Unit
	err := eachService(3, func(svc serviceEntry) {
		state := "unknown"
		switch svc.state {
		case 1:
			state = "stopped"
		case 4:
			state = "running"
		}
		name := serviceString(svc.name)
		if validUnit(name) {
			result = append(result, Unit{name, serviceString(svc.display), state})
		}
	})
	return result, err
}

func elevated() bool {
	proc, err := syscall.GetCurrentProcess()
	if err != nil {
		return false
	}
	var token syscall.Token
	if syscall.OpenProcessToken(proc, syscall.TOKEN_QUERY, &token) != nil {
		return false
	}
	defer token.Close()
	var elevated, size uint32
	err = syscall.GetTokenInformation(token, 20, (*byte)(unsafe.Pointer(&elevated)), 4, &size)
	return err == nil && elevated != 0
}

func tcpOwnerTable(family, class uintptr) ([]byte, error) {
	buf := make([]byte, 8192)
	for i := 0; i < 4; i++ {
		size := uint32(len(buf))
		ret, _, _ := getTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)),
			0, family, class, 0)
		if ret == 0 {
			return buf[:size], nil
		}
		if ret != uintptr(syscall.ERROR_INSUFFICIENT_BUFFER) {
			return nil, syscall.Errno(ret)
		}
		buf = make([]byte, size+4096)
	}
	return nil, syscall.ERROR_INSUFFICIENT_BUFFER
}

func discover() ([]Listener, error) {
	result := localListeners{}
	procs, services := processNames(), activeServices()
	for _, family := range []uintptr{syscall.AF_INET, syscall.AF_INET6} {
		table, err := tcpOwnerTable(family, 3) // TCP_TABLE_OWNER_PID_LISTENER
		if err != nil {
			if family == syscall.AF_INET6 {
				continue
			}
			return nil, err
		}
		// MIB_TCPROW_OWNER_PID and MIB_TCP6ROW_OWNER_PID contain DWORD-aligned
		// fields, with addresses and ports stored in network byte order.
		rowSize, portOffset := 24, 8
		if family == syscall.AF_INET6 {
			rowSize, portOffset = 56, 20
		}
		count := int(binary.LittleEndian.Uint32(table))
		table = table[4:]
		for i := 0; i < count && len(table) >= rowSize; i++ {
			row := table[:rowSize]
			table = table[rowSize:]
			priority := 0
			if family == syscall.AF_INET {
				switch binary.BigEndian.Uint32(row[4:8]) {
				case 0x7f000001:
					priority = 3
				case 0:
					priority = 2
				}
			} else if [16]byte(row[:16]) == [16]byte{} {
				priority = 1
			}
			port := int(binary.BigEndian.Uint16(row[portOffset:]))
			pid := binary.LittleEndian.Uint32(row[rowSize-4:])
			result.add(Listener{Port: port, PID: int(pid), Process: procs[pid], Unit: services[pid]}, priority)
		}
	}
	return result.list(), nil
}

func serviceHandle(manager uintptr, name string, rights uintptr) (uintptr, error) {
	n, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	h, _, err := openService.Call(manager, uintptr(unsafe.Pointer(n)), rights|4) // SERVICE_QUERY_STATUS
	if h == 0 {
		return 0, err
	}
	return h, nil
}

func serviceState(h uintptr) (uint32, error) {
	var status [7]uint32
	ok, _, err := queryService.Call(h, uintptr(unsafe.Pointer(&status[0])))
	if ok == 0 {
		return 0, err
	}
	return status[1], nil
}

func systemUnitStates(names []string) map[string]string {
	states := map[string]string{}
	if len(names) == 0 {
		return states
	}
	manager, _, _ := openManager.Call(0, 0, 1) // SC_MANAGER_CONNECT
	if manager != 0 {
		defer closeService.Call(manager)
	}
	for _, name := range names {
		states[name] = "unknown"
		if !validUnit(name) || manager == 0 {
			continue
		}
		h, err := serviceHandle(manager, name, 0)
		if err != nil {
			continue
		}
		state, _ := serviceState(h)
		closeService.Call(h)
		switch state {
		case 1:
			states[name] = "stopped"
		case 4:
			states[name] = "running"
		}
	}
	return states
}

func runUnit(name, action string) error {
	// SCM calls may stall when a service handler is unresponsive. A timed-out
	// restart must not issue another operation after the caller has returned.
	deadline := time.Now().Add(15 * time.Second)
	done := make(chan error, 1)
	timeout := errors.New("服务操作超时，请刷新查看实际状态")
	go func() {
		manager, _, err := openManager.Call(0, 0, 1)
		if manager == 0 {
			done <- err
			return
		}
		defer closeService.Call(manager)
		var rights uintptr
		if action != "stop" {
			rights |= 0x10
		}
		if action != "start" {
			rights |= 0x20
		}
		h, err := serviceHandle(manager, name, rights)
		if err != nil {
			done <- err
			return
		}
		defer closeService.Call(h)
		change := func(want uint32) error {
			state, err := serviceState(h)
			if err != nil || state == want {
				return err
			}
			if time.Now().After(deadline) {
				return timeout
			}
			var ok uintptr
			if want == 1 {
				var status [7]uint32
				ok, _, err = stopService.Call(h, 1, uintptr(unsafe.Pointer(&status[0])))
			} else {
				ok, _, err = startService.Call(h, 0, 0)
			}
			if ok == 0 {
				return err
			}
			for time.Now().Before(deadline) {
				state, err = serviceState(h)
				if err != nil || state == want {
					return err
				}
				if state == 1 && want == 4 {
					return errors.New("服务启动后已退出，请检查系统事件日志")
				}
				time.Sleep(180 * time.Millisecond)
			}
			return timeout
		}
		if action != "start" {
			err = change(1)
		}
		if err == nil && action != "stop" {
			err = change(4)
		}
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(time.Until(deadline)):
		return timeout
	}
}

func cpuTimes() (uint64, uint64) {
	var idle, k, user uint64
	getTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&user)))
	return k + user, idle
}

func windowsName() string {
	var version [71]uint32 // RTL_OSVERSIONINFOEXW
	version[0] = uint32(unsafe.Sizeof(version))
	if ok, _, _ := syscall.NewLazyDLL("ntdll.dll").NewProc("RtlGetVersion").Call(uintptr(unsafe.Pointer(&version))); ok != 0 {
		return "Windows"
	}
	if (version[70]>>16)&255 > 1 {
		return "Windows Server"
	}
	if version[1] == 10 && version[3] >= 22000 {
		return "Windows 11"
	}
	return fmt.Sprintf("Windows %d", version[1])
}

func metrics() Metrics {
	var mem [8]uint64 // MEMORYSTATUSEX
	mem[0] = uint64(unsafe.Sizeof(mem))
	getMemory.Call(uintptr(unsafe.Pointer(&mem[0])))
	var total, free uint64
	path, _ := syscall.UTF16PtrFromString(os.Getenv("SystemDrive") + "\\")
	getDiskFree.Call(uintptr(unsafe.Pointer(path)), 0, uintptr(unsafe.Pointer(&total)), uintptr(unsafe.Pointer(&free)))
	ms, _, _ := tickCount.Call()
	return Metrics{CPU: cpuPercent(), Memory: usedPercent(mem[1], mem[2]), Disk: usedPercent(total, free), Uptime: int64(ms / 1000), OS: hostOSName()}
}

func listenerPath(pid int) string {
	h, err := syscall.OpenProcess(0x1000, false, uint32(pid))
	if err != nil {
		return ""
	}
	defer syscall.CloseHandle(h)
	arr := make([]uint16, 32768)
	size := uint32(len(arr))
	ok, _, _ := kernel.NewProc("QueryFullProcessImageNameW").Call(uintptr(h), 0, uintptr(unsafe.Pointer(&arr[0])), uintptr(unsafe.Pointer(&size)))
	if ok == 0 {
		return ""
	}
	return syscall.UTF16ToString(arr[:size])
}

// Test access on the current service handle without issuing any control.
// Show restrictions in the UI before the user tries a disruptive operation.
func unitRestrictions(names []string) map[string]string {
	if len(names) == 0 {
		return nil
	}
	manager, _, _ := openManager.Call(0, 0, 1)
	if manager == 0 {
		return nil
	}
	defer closeService.Call(manager)
	result := make(map[string]string)
	for _, name := range names {
		if localBindingUnit(name) || !validUnit(name) {
			continue
		}
		h, err := serviceHandle(manager, name, 0x10|0x20)
		if err == nil {
			closeService.Call(h)
			continue
		}
		if errors.Is(err, syscall.ERROR_ACCESS_DENIED) {
			result[name] = "当前 Windows 账户没有完整启停权限，请在主机上授权。"
		}
	}
	return result
}
