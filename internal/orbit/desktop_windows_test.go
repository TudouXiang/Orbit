package orbit

import (
	"strings"
	"testing"
	"unsafe"
)

// Stub the OS calls: these tests must never register or release a real hotkey.
func TestDesktopHotkeyFallback(t *testing.T) {
	for i, want := range []string{"Alt+Space", "Ctrl+Alt+Space", "Ctrl+Alt+O", ""} {
		var w desktopWorker
		var tries int
		w.chooseKey(trayKeys, func(id uintptr, key trayKey) bool {
			tries++
			return tries > i
		}, func(id uintptr) { t.Fatal("unexpected release") })
		if w.hotkey != want || (w.keyProblem == "") != (want != "") || tries != min(i+1, 3) {
			t.Errorf("fallback %d got %q (%s), attempts %d", i, w.hotkey, w.keyProblem, tries)
		}
	}
}

func TestDesktopChangeKey(t *testing.T) {
	w := desktopWorker{keyID: 1, hotkey: "Alt+Space"}
	var released []uintptr
	release := func(id uintptr) { released = append(released, id) }
	w.chooseKey(trayKeys[1:2], func(id uintptr, k trayKey) bool { return false }, release)
	if w.hotkey != "Alt+Space" || len(released) > 0 || w.keyProblem == "" {
		t.Fatal("failed registration dropped the existing hotkey")
	}
	w.chooseKey(trayKeys[2:], func(id uintptr, k trayKey) bool { return id == 2 && k.mod == 3 && k.vk == 'O' }, release)
	if w.hotkey != "Ctrl+Alt+O" || len(released) != 1 || released[0] != 1 || w.keyProblem != "" {
		t.Fatal("switch failed to reserve new key before releasing old one")
	}
	w.chooseKey(nil, nil, release)
	if w.hotkey != "" || w.keyID != 0 || len(released) != 2 || released[1] != 2 {
		t.Fatal("disable failed")
	}
}

func TestDesktopServiceLinks(t *testing.T) {
	for _, test := range []struct {
		protocol   string
		port       int
		path, want string
	}{
		{"http", 8080, "", "http://127.0.0.1:8080"},
		{"https", 443, "/my home/?a=1&b=2#overview", "https://127.0.0.1:443/my%20home/?a=1&b=2#overview"},
		{"tcp", 6379, "", "127.0.0.1:6379"},
		{"file", 88, "/a", ""},
		{"http", 0, "", ""},
		{"https", 65536, "", ""},
		{"http", 80, "//outside", ""},
		{"http", 80, "/\\outside", ""},
		{"http", 80, "https://outside", ""},
		{"http", 80, "/bad%2", ""},
		{"http", 80, "/home\x00", ""},
		{"http", 80, "/query?x=\"", ""},
	} {
		got := trayAddress(Service{Port: test.port, Protocol: test.protocol, Path: test.path})
		if got != test.want {
			t.Errorf("address %+v got %q", test, got)
		}
	}
	label := trayLabel(Service{Name: "A&B\r\n\tC", Port: 80})
	if !strings.Contains(label, "A&&B") || strings.ContainsAny(label, "\r\n\t") {
		t.Errorf("unsafe label %q", label)
	}
}

func TestDesktopLauncherTitle(t *testing.T) {
	for title, want := range map[string]bool{
		"Orbit 启动器 · 9780":                  true,
		"Orbit 启动器 · 9780 - Chrome":         true,
		"Orbit 启动器 · 9780 — Microsoft Edge": true,
		"Orbit 启动器 · 97801":                 false,
		"Orbit 启动器 · 9781":                  false,
		"Orbit":                             false,
		"Untitled - Orbit 启动器 · 9780":       false,
	} {
		if launcherTitle(title, 9780) != want {
			t.Errorf("unexpected match for %q", title)
		}
	}
}

func TestDesktopPublishedState(t *testing.T) {
	s := new(Server)
	if got := s.desktopInfo(); got["enabled"] != false || got["hotkey"] != "" || got["error"] != "" {
		t.Fatalf("bad initial status %+v", got)
	}
	w := desktopWorker{server: s, trayOK: true, hotkey: "Ctrl+Alt+O"}
	s.states.body = new(snapshot)
	w.publish()
	if got := s.desktopInfo(); got["enabled"] != true || got["hotkey"] != w.hotkey || got["error"] != "" || s.states.body != nil {
		t.Fatalf("bad enabled status %+v", got)
	}
	w.trayOK, w.hotkey = false, ""
	w.publish()
	if got := s.desktopInfo(); got["enabled"] != false || got["error"] == "" {
		t.Fatalf("unavailable tray was not reported %+v", got)
	}
}

func TestDesktopNativeTypes(t *testing.T) {
	want := [3]uintptr{72, 48, 976}
	if unsafe.Sizeof(uintptr(0)) == 4 {
		want = [3]uintptr{40, 32, 956}
	}
	if got := [3]uintptr{unsafe.Sizeof(trayClass{}), unsafe.Sizeof(trayMessage{}), unsafe.Sizeof(trayIconData{})}; got != want {
		t.Fatalf("Win32 structure sizes %v want %v", got, want)
	}
	if err := kernel.NewProc("RtlMoveMemory").Find(); err != nil {
		t.Fatal(err)
	}
	// An in-memory HICON can be checked without adding anything to the tray.
	icon := orbitIcon()
	if icon == 0 {
		t.Fatal("could not load tray icon")
	}
	if ok, _, err := trayUser.NewProc("DestroyIcon").Call(icon); ok == 0 {
		t.Fatal(err)
	}
}
