package orbit

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	trayUser      = syscall.NewLazyDLL(filepath.Join(os.Getenv("SystemRoot"), "System32", "user32.dll"))
	trayShell     = syscall.NewLazyDLL(filepath.Join(os.Getenv("SystemRoot"), "System32", "shell32.dll"))
	trayOLE       = syscall.NewLazyDLL(filepath.Join(os.Getenv("SystemRoot"), "System32", "ole32.dll"))
	trayNotify    = trayShell.NewProc("Shell_NotifyIconW")
	trayDefProc   = trayUser.NewProc("DefWindowProcW")
	trayPost      = trayUser.NewProc("PostMessageW")
	trayFront     = trayUser.NewProc("SetForegroundWindow")
	trayRegister  = trayUser.NewProc("RegisterHotKey")
	trayRelease   = trayUser.NewProc("UnregisterHotKey")
	trayWindows   sync.Map
	trayProcedure = syscall.NewCallback(desktopCallback)
)

const (
	trayEvent     = 0x8001 // WM_APP+1
	wmClose       = 0x10
	wmHotkey      = 0x0312
	nimAdd        = 0
	nimModify     = 1
	nimDelete     = 2
	nimSetFocus   = 3
	nimSetVersion = 4
)

type trayClass struct {
	style                              uint32
	proc                               uintptr
	classExtra, windowExtra            int32
	instance, icon, cursor, background uintptr
	menu, name                         *uint16
}
type trayPoint struct{ x, y int32 }
type trayMessage struct {
	window         uintptr
	message        uint32
	wparam, lparam uintptr
	time           uint32
	point          trayPoint
	private        uint32
}
type trayIconData struct {
	size                uint32
	window              uintptr
	id, flags, callback uint32
	icon                uintptr
	tip                 [128]uint16
	state, mask         uint32
	info                [256]uint16
	version             uint32
	title               [64]uint16
	infoFlags           uint32
	guid                [16]byte
	balloon             uintptr
}

type desktopWorker struct {
	server          *Server
	icon            trayIconData
	programURL      string
	explorerRestart uintptr
	trayOK          bool
	menuOpen        bool
	hotkey          string
	keyID           uintptr
	keyProblem      string
	launched        time.Time
}

type trayKey struct {
	name    string
	mod, vk uintptr
}

var trayKeys = []trayKey{
	{"Alt+Space", 1, 0x20},
	{"Ctrl+Alt+Space", 3, 0x20},
	{"Ctrl+Alt+O", 3, 'O'},
}

func trayString(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

func (s *Server) startLegacyDesktop() func() {
	ready, done := make(chan uintptr, 1), make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		worker := desktopWorker{server: s, programURL: fmt.Sprintf("http://127.0.0.1:%d/", s.port)}
		worker.run(ready)
	}()
	// Explorer can be slow to respond while signing in. The web server can
	// serve requests immediately, without waiting for the tray.
	return sync.OnceFunc(func() {
		timeout := time.After(2 * time.Second)
		select {
		case <-done:
			return
		case <-timeout:
			return
		case hwnd := <-ready:
			trayPost.Call(hwnd, 0x001f, 0, 0) // WM_CANCELMODE dismisses an active popup.
			trayPost.Call(hwnd, wmClose, 0, 0)
			select {
			case <-done:
			case <-timeout:
			}
		}
	})
}

// A hidden top-level window receives tray events, shortcut messages and
// TaskbarCreated after Explorer restarts. No timer, hook or polling is needed.
func (w *desktopWorker) run(ready chan<- uintptr) {
	if hr, _, _ := trayOLE.NewProc("CoInitializeEx").Call(0, 2); int32(hr) >= 0 {
		defer trayOLE.NewProc("CoUninitialize").Call()
	}
	instance, _, _ := kernel.NewProc("GetModuleHandleW").Call(0)
	cls := trayClass{proc: trayProcedure, instance: instance, name: trayString("Orbit.Desktop." + strconv.Itoa(w.server.port))}
	atom, _, _ := trayUser.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&cls)))
	if atom == 0 {
		w.server.setDesktopStatus(false, "", "无法注册 Windows 托盘窗口")
		return
	}
	defer trayUser.NewProc("UnregisterClassW").Call(atom, instance)
	hwnd, _, _ := trayUser.NewProc("CreateWindowExW").Call(0, atom, 0, 0x80000000, 0, 0, 0, 0, 0, 0, instance, 0)
	if hwnd == 0 {
		w.server.setDesktopStatus(false, "", "无法创建 Windows 托盘窗口")
		return
	}
	trayWindows.Store(hwnd, w)
	defer trayWindows.Delete(hwnd)
	defer trayUser.NewProc("DestroyWindow").Call(hwnd)
	ready <- hwnd
	w.icon = trayIconData{size: uint32(unsafe.Sizeof(w.icon)), window: hwnd, id: 1, flags: 0x87, callback: trayEvent, version: 4}
	w.icon.icon = orbitIcon()
	if w.icon.icon != 0 {
		defer trayUser.NewProc("DestroyIcon").Call(w.icon.icon)
	} else {
		w.icon.icon, _, _ = trayUser.NewProc("LoadIconW").Call(0, 32512)
	}
	w.explorerRestart, _, _ = trayUser.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(trayString("TaskbarCreated"))))
	w.bind(trayKeys)
	w.addIcon()
	get := trayUser.NewProc("GetMessageW")
	dispatch := trayUser.NewProc("DispatchMessageW")
	var msg trayMessage
	for {
		ok, _, _ := get.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(ok) <= 0 {
			break
		}
		dispatch.Call(uintptr(unsafe.Pointer(&msg)))
	}
	if w.keyID != 0 {
		trayRelease.Call(hwnd, w.keyID)
	}
	if w.trayOK {
		w.notify(nimDelete)
	}
	w.server.setDesktopStatus(false, "", "")
}

func desktopCallback(hwnd, msg, wp, lp uintptr) uintptr {
	value, ok := trayWindows.Load(hwnd)
	if ok {
		w := value.(*desktopWorker)
		switch {
		case msg == wmClose:
			trayUser.NewProc("PostQuitMessage").Call(0)
			return 0
		case msg == wmHotkey && wp == w.keyID && wp != 0:
			w.launch()
			return 0
		case msg == trayEvent:
			switch lp & 0xffff {
			case 0x7b, 0x205: // WM_CONTEXTMENU or WM_RBUTTONUP
				if !w.menuOpen {
					w.menu()
				}
			case 0x202, 0x400, 0x401: // left button, NIN_SELECT or NIN_KEYSELECT
				w.launch()
			}
			return 0
		case w.explorerRestart != 0 && msg == w.explorerRestart:
			w.addIcon()
			return 0
		}
	}
	result, _, _ := trayDefProc.Call(hwnd, msg, wp, lp)
	return result
}

func (w *desktopWorker) notify(action uintptr) bool {
	ok, _, _ := trayNotify.Call(action, uintptr(unsafe.Pointer(&w.icon)))
	return ok != 0
}

func (w *desktopWorker) updateTip() {
	text := "Orbit · 本机服务"
	if w.hotkey != "" {
		text += " · " + w.hotkey
	}
	tip, _ := syscall.UTF16FromString(text)
	copy(w.icon.tip[:], tip)
}
func (w *desktopWorker) publish() {
	message := w.keyProblem
	if !w.trayOK {
		message = strings.TrimSpace("系统托盘不可用 " + message)
	}
	w.server.setDesktopStatus(w.trayOK || w.hotkey != "", w.hotkey, message)
}
func (w *desktopWorker) addIcon() {
	w.updateTip()
	w.trayOK = w.notify(nimAdd) || w.notify(nimModify)
	if w.trayOK {
		w.notify(nimSetVersion)
	}
	w.publish()
}
func (w *desktopWorker) hint(text string) {
	toast := w.icon
	toast.flags = 0x10 // NIF_INFO
	title, _ := syscall.UTF16FromString("Orbit")
	info, _ := syscall.UTF16FromString(text)
	copy(toast.title[:], title)
	copy(toast.info[:], info)
	trayNotify.Call(nimModify, uintptr(unsafe.Pointer(&toast)))
}

// Try a spare id first so a failed rebind never drops the user's working key.
func (w *desktopWorker) chooseKey(keys []trayKey, claim func(uintptr, trayKey) bool, release func(uintptr)) {
	w.keyProblem = ""
	old := w.keyID
	id := uintptr(1)
	if old == 1 {
		id = 2
	}
	for _, key := range keys {
		if key.name == w.hotkey {
			return
		}
		if !claim(id, key) {
			continue
		}
		if old != 0 {
			release(old)
		}
		w.keyID, w.hotkey = id, key.name
		return
	}
	if len(keys) == 0 {
		if old != 0 {
			release(old)
		}
		w.keyID, w.hotkey = 0, ""
	} else {
		w.keyProblem = "全局快捷键被占用，可在系统托盘中更换"
	}
}
func (w *desktopWorker) bind(keys []trayKey) {
	w.chooseKey(keys, func(id uintptr, k trayKey) bool {
		ok, _, _ := trayRegister.Call(w.icon.window, id, 0x4000|k.mod, k.vk) // MOD_NOREPEAT
		return ok != 0
	}, func(id uintptr) { trayRelease.Call(w.icon.window, id) })
}
