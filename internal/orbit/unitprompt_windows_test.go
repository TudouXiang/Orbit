package orbit

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

// Do not call promptUnit or launchUnitPrompt from tests. Both the SCM state
// query and the user-confirmation step are simulated, with no OS changes.
func TestUnitPromptLimits(t *testing.T) {
	size := unsafe.Sizeof(unitShellExecuteInfo{})
	if unsafe.Sizeof(uintptr(0)) == 8 && size != 112 || unsafe.Sizeof(uintptr(0)) == 4 && size != 60 {
		t.Fatalf("unexpected SHELLEXECUTEINFOW size %d", size)
	}
	dir, err := unitSystemDirectory()
	if err != nil || !filepath.IsAbs(dir) {
		t.Fatal("system directory")
	}
	if st, err := os.Stat(filepath.Join(dir, "sc.exe")); err != nil || !st.Mode().IsRegular() {
		t.Fatal("system helper unavailable")
	}
	if _, err := unitPromptAPIs(); err != nil {
		t.Fatal("system API lookup failed")
	}
	for _, tc := range [][2]string{
		{"MySQL84 foo", "start"}, {"MySQL84", "restart"}, {"MySQL84", "delete"}, {"mysql84", "stop"}, {localPanel, "start"},
		{"Other", "stop"}, {`C:\Windows\system32\sc.exe`, "start"}, {"MSSQLSERVER", "stop extra"}, {"MySQL84\x00", "stop"},
	} {
		if _, err := unitPromptParameters(tc[0], tc[1]); err == nil {
			t.Fatal("unsafe input accepted")
		}
	}
	for _, name := range []string{"MySQL84", "clash_verge_service", "MSSQLSERVER", "hasplms", "NahimicService"} {
		for _, action := range []string{"start", "stop"} {
			arg, err := unitPromptParameters(name, action)
			if err != nil || arg != action+" "+name {
				t.Fatal("wrong service arguments")
			}
		}
	}
}

func TestUnitPromptConfirmation(t *testing.T) {
	cancel := unitPromptFailure(syscall.Errno(1223))
	if !strings.Contains(cancel.Error(), "取消") {
		t.Fatal("consent cancel not identified")
	}
	var launches int
	for _, tc := range []struct {
		action              string
		before, after, code uint32
		launchErr           error
		shouldLaunch, ok    bool
	}{
		{"start", 1, 4, 0, nil, true, true},
		{"stop", 4, 1, 0, nil, true, true},
		{"start", 4, 4, 0, nil, false, false},
		{"stop", 3, 1, 0, nil, false, false},
		{"restart", 4, 1, 0, nil, false, false},
		{"stop", 4, 1, 0, cancel, true, false},
		{"stop", 4, 1, 5, nil, true, false},
		{"start", 1, 0, 0, nil, true, false},
	} {
		launches = 0
		state := func() (uint32, error) {
			if launches == 0 {
				return tc.before, nil
			}
			if tc.after == 0 {
				return 0, errors.New("unavailable")
			}
			return tc.after, nil
		}
		fake := func(name, action string) (uint32, error) {
			if name != "MySQL84" || action != tc.action {
				t.Fatal("wrong request")
			}
			launches++
			return tc.code, tc.launchErr
		}
		err := confirmUnitAction("MySQL84", tc.action, state, fake)
		if (err == nil) != tc.ok || (launches == 1) != tc.shouldLaunch || launches > 1 {
			t.Fatalf("unexpected confirmation result %v", tc)
		}
	}
}
