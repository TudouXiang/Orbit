package orbit

import (
	"encoding/binary"
	"fmt"
	"math"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unsafe"
)

const (
	menuDisabled  = 1
	menuChecked   = 8
	menuSub       = 16
	menuSeparator = 0x800
)

// Only construct loopback URLs. Never pass arbitrary commands or URI schemes
// from the config to ShellExecute.
func trayAddress(v Service) string {
	if !validPort(v.Port) {
		return ""
	}
	base := "127.0.0.1:" + strconv.Itoa(v.Port)
	if v.Protocol == "tcp" {
		return base
	}
	if v.Protocol != "http" && v.Protocol != "https" {
		return ""
	}
	path := v.Path
	if path != "" {
		if !validPath(path) || strings.ContainsRune(path, '"') {
			return ""
		}
		part, _ := url.Parse(path) // validPath has already parsed the path.
		path = part.String()
	}
	return v.Protocol + "://" + base + path
}

func trayLabel(v Service) string {
	name := strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return ' '
		}
		return c
	}, v.Name)
	return strings.ReplaceAll(name, "&", "&&") + "  ·  " + strconv.Itoa(v.Port)
}

func (w *desktopWorker) open(address string) {
	text := trayString(address)
	ok, _, _ := trayShell.NewProc("ShellExecuteW").Call(w.icon.window, 0, uintptr(unsafe.Pointer(text)), 0, 0, 1)
	if ok <= 32 {
		w.hint("请检查默认浏览器设置")
	}
}

func launcherTitle(title string, port int) bool {
	prefix := "Orbit 启动器 · " + strconv.Itoa(port)
	return title == prefix || strings.HasPrefix(title, prefix+" - ") || strings.HasPrefix(title, prefix+" — ")
}

// Chromium adds a profile or browser suffix on some systems. Limit matching
// to its visible top-level windows with the launcher's port-specific title.
func focusLauncher(port int) bool {
	class := trayString("Chrome_WidgetWin_1")
	find := trayUser.NewProc("FindWindowExW")
	visible := trayUser.NewProc("IsWindowVisible")
	caption := trayUser.NewProc("GetWindowTextW")
	var hwnd uintptr
	for range 256 {
		hwnd, _, _ = find.Call(0, hwnd, uintptr(unsafe.Pointer(class)), 0)
		if hwnd == 0 {
			break
		}
		if ok, _, _ := visible.Call(hwnd); ok == 0 {
			continue
		}
		var name [128]uint16
		caption.Call(hwnd, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
		if !launcherTitle(syscall.UTF16ToString(name[:]), port) {
			continue
		}
		if minimized, _, _ := trayUser.NewProc("IsIconic").Call(hwnd); minimized != 0 {
			trayUser.NewProc("ShowWindowAsync").Call(hwnd, 9) // SW_RESTORE
		}
		// Windows can choose to flash the taskbar button instead of focusing it.
		trayFront.Call(hwnd)
		return true
	}
	return false
}

func launcherBrowsers() []string {
	// Avoid starting app-mode browser processes with elevated privileges.
	if elevated() {
		return nil
	}
	var paths []string
	for _, browser := range []string{`Google\Chrome\Application\chrome.exe`, `Microsoft\Edge\Application\msedge.exe`} {
		for _, base := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
			dir := os.Getenv(base)
			if filepath.IsAbs(dir) {
				paths = append(paths, filepath.Join(dir, browser))
			}
		}
	}
	return paths
}
func (w *desktopWorker) launch() {
	if focusLauncher(w.server.port) || time.Since(w.launched) < 2*time.Second {
		return
	}
	w.launched = time.Now()
	target := w.programURL + "#launch"
	for _, app := range launcherBrowsers() {
		if info, err := os.Stat(app); err != nil || !info.Mode().IsRegular() {
			continue
		}
		cmd := exec.Command(app, "--app="+target, "--window-size=650,540")
		if cmd.Start() == nil {
			cmd.Process.Release()
			return
		}
	}
	w.open(target)
}

func trayClipboard(hwnd uintptr, value string) bool {
	text, err := syscall.UTF16FromString(value)
	if err != nil || value == "" {
		return false
	}
	size := uintptr(2 * len(text))
	mem, _, _ := kernel.NewProc("GlobalAlloc").Call(2, size) // GMEM_MOVEABLE
	if mem == 0 {
		return false
	}
	defer func() {
		if mem != 0 {
			kernel.NewProc("GlobalFree").Call(mem)
		}
	}()
	ptr, _, _ := kernel.NewProc("GlobalLock").Call(mem)
	if ptr == 0 {
		return false
	}
	kernel.NewProc("RtlMoveMemory").Call(ptr, uintptr(unsafe.Pointer(&text[0])), size)
	kernel.NewProc("GlobalUnlock").Call(mem)
	if ok, _, _ := trayUser.NewProc("OpenClipboard").Call(hwnd); ok == 0 {
		return false
	}
	defer trayUser.NewProc("CloseClipboard").Call()
	if ok, _, _ := trayUser.NewProc("EmptyClipboard").Call(); ok == 0 {
		return false
	}
	if ok, _, _ := trayUser.NewProc("SetClipboardData").Call(13, mem); ok == 0 {
		return false
	}
	mem = 0 // CF_UNICODETEXT is now owned by the system.
	return true
}

func (w *desktopWorker) menu() {
	w.menuOpen = true
	defer func() { w.menuOpen = false }()
	create := trayUser.NewProc("CreatePopupMenu")
	add := trayUser.NewProc("AppendMenuW")
	destroy := trayUser.NewProc("DestroyMenu")
	root, _, _ := create.Call()
	if root == 0 {
		return
	}
	defer destroy.Call(root)
	var actions []func()
	entry := func(menu, flags uintptr, title string, action func()) {
		if menu == 0 {
			return
		}
		actions = append(actions, action)
		add.Call(menu, flags, uintptr(len(actions)), uintptr(unsafe.Pointer(trayString(title))))
	}
	sub := func(title string) uintptr {
		h, _, _ := create.Call()
		if h == 0 {
			return 0
		}
		if ok, _, _ := add.Call(root, menuSub, h, uintptr(unsafe.Pointer(trayString(title)))); ok == 0 {
			destroy.Call(h)
			return 0
		}
		return h
	}
	entry(root, 0, "快速启动器\t"+w.hotkey, w.launch)
	entry(root, 0, "打开控制台", func() { w.open(w.programURL) })
	services := w.server.currentConfig().Services
	if len(services) > 0 {
		ports, err := discover()
		listening := make(map[int]bool, len(ports))
		for _, p := range ports {
			listening[p.Port] = true
		}
		online := 0
		for _, s := range services {
			if listening[s.Port] {
				online++
			}
		}
		status := "端口状态不可用"
		if err == nil {
			status = fmt.Sprintf("%d / %d 个端口正在监听", online, len(services))
		}
		entry(root, menuSeparator, "", nil)
		entry(root, menuDisabled, status, nil)
		copyAddress := func(addr string) func() {
			return func() {
				if !trayClipboard(w.icon.window, addr) {
					w.hint("暂时无法写入剪贴板，请重试")
				}
			}
		}
		for i, s := range services {
			if i == 12 {
				entry(root, 0, "查看全部服务…", func() { w.open(w.programURL) })
				break
			}
			addr := trayAddress(s)
			if addr == "" {
				continue
			}
			marker := "○  "
			if listening[s.Port] {
				marker = "●  "
			} else if err != nil {
				marker = "?  "
			}
			line := marker + trayLabel(s)
			if s.Protocol == "tcp" {
				entry(root, 0, line+"\t复制", copyAddress(addr))
			} else {
				entry(root, 0, line+"\t打开", func() { w.open(addr) })
			}
		}
		copies := sub("复制本机地址")
		for _, s := range services {
			if addr := trayAddress(s); addr != "" {
				entry(copies, 0, trayLabel(s), copyAddress(addr))
			}
		}
	}
	entry(root, menuSeparator, "", nil)
	keys := sub("全局快捷键")
	addKey := func(key string, options []trayKey) {
		flags := uintptr(0)
		if key == w.hotkey {
			flags = menuChecked
		}
		if key == "" {
			key = "本次关闭"
		}
		entry(keys, flags, key, func() {
			w.bind(options)
			w.updateTip()
			w.notify(nimModify)
			w.publish()
			if w.keyProblem != "" {
				w.hint(w.keyProblem)
			}
		})
	}
	for _, key := range trayKeys {
		addKey(key.name, []trayKey{key})
	}
	addKey("", nil)
	var cursor trayPoint
	trayUser.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&cursor)))
	trayFront.Call(w.icon.window)
	// TPM_RETURNCMD | TPM_NONOTIFY | TPM_RIGHTBUTTON
	id, _, _ := trayUser.NewProc("TrackPopupMenu").Call(root, 0x182, uintptr(cursor.x), uintptr(cursor.y), 0, w.icon.window, 0)
	trayPost.Call(w.icon.window, 0, 0, 0)
	if id > 0 && id <= uintptr(len(actions)) && actions[id-1] != nil {
		actions[id-1]()
	} else {
		w.notify(nimSetFocus)
	}
}

// A small 32-bit RGBA orbit mark, embedded as a Windows DIB icon plus AND mask.
func orbitIcon() uintptr {
	const n = 32
	data := make([]byte, 40+4*n*n+n*n/8)
	binary.LittleEndian.PutUint32(data, 40)
	binary.LittleEndian.PutUint32(data[4:], n)
	binary.LittleEndian.PutUint32(data[8:], n*2)
	binary.LittleEndian.PutUint16(data[12:], 1)
	binary.LittleEndian.PutUint16(data[14:], 32)
	for row := range n {
		for col := range n {
			x, y := float64(col)-15.5, 15.5-float64(row)
			u, v := .866*x-.5*y, .5*x+.866*y
			a := math.Abs(math.Hypot(x, y) - 10)
			b := math.Abs(math.Hypot(u*.26, v) - 3.7)
			i := 40 + 4*(row*n+col)
			switch {
			case math.Hypot(x-10, y+3) < 2.3:
				copy(data[i:], []byte{255, 240, 245, 255})
			case b <= 1.1 || a <= 2.3 && (v < 0 || b > 2.2):
				copy(data[i:], []byte{255, byte(188 - 2*y), byte(186 - 3*y), 255})
			default:
				data[40+4*n*n+(row*n+col)/8] |= 0x80 >> (col % 8)
			}
		}
	}
	icon, _, _ := trayUser.NewProc("CreateIconFromResourceEx").Call(uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 1, 0x30000, n, n, 0)
	return icon
}
