package orbit

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestDesktopBundledPath(t *testing.T) {
	root := fixtureDir(t)
	host := filepath.Join(root, "Orbit.exe")
	client := filepath.Join(root, "Orbit-Desktop.exe")
	for _, path := range []string{"Orbit.exe", "\\\\example.invalid\\dir\\Orbit.exe", host} {
		if f := desktopSibling(path, ""); f != nil {
			f.Close()
			t.Fatal("accepted a non-local or missing client")
		}
	}
	payload := []byte("test fixture, never executed")
	if err := os.WriteFile(client, payload, 0600); err != nil {
		t.Fatal(err)
	}
	if f := desktopSibling(host, strings.Repeat("a", 64)); f != nil {
		f.Close()
		t.Fatal("accepted incorrect digest")
	}
	pinned := fmt.Sprintf("%X", sha256.Sum256(payload))
	f := desktopSibling(host, pinned)
	if f == nil {
		t.Fatal("valid pinned companion not found")
	}
	defer f.Close()
	if err := os.Remove(client); err == nil {
		t.Fatal("verified client could be replaced before launch")
	}
	f.Close()
	if err := os.Rename(client, host); err != nil {
		t.Fatal(err)
	}
	if os.Symlink(host, client) == nil {
		if f := desktopSibling(host, pinned); f != nil {
			f.Close()
			t.Fatal("followed a symbolic link")
		}
	}
}

func TestDesktopCommandKeepsCredentialsPrivate(t *testing.T) {
	t.Setenv("ORBIT_PASSWORD", "never-copy-fixture")
	t.Setenv("HTTPS_PROXY", "never-copy-fixture")
	t.Setenv("ORBIT_OPERATOR_KEY", "never-copy-fixture")
	dir := filepath.Join(fixtureDir(t), "path with spaces")
	exe, cfg := filepath.Join(dir, "Orbit-Desktop.exe"), filepath.Join(dir, "数据", "services.json")
	if opened := desktopCommand(exe, cfg, 9780, true); opened.Args[1] != "--port" {
		t.Fatal("window launch must not force --tray")
	}
	cmd := desktopCommand(exe, cfg, 9780, false)
	if cmd.Dir != dir || !slices.Equal(cmd.Args, []string{exe, "--tray", "--port", "9780",
		"--config", cfg, "--parent", strconv.Itoa(os.Getpid())}) {
		t.Fatal("unexpected command")
	}
	if cmd.Env == nil || strings.Contains(strings.Join(cmd.Env, "\n"), "never-copy-fixture") {
		t.Fatal("private environment crossed the desktop boundary")
	}
}

// The only child launched in these tests is this test executable. It does
// not create a tray, register a shortcut, bind a port or read an Orbit profile.
func TestDesktopFixture(t *testing.T) {
	mode := os.Getenv("ORBIT_TEST_DESKTOP_FIXTURE")
	if mode == "" {
		return
	}
	switch mode {
	case "empty":
		os.Exit(0)
	case "invalid":
		fmt.Println("not json")
	case "blocked":
		// No startup message until EOF.
	case "duplicate":
		fmt.Println("{\"ready\":true,\"existing\":true,\"tray\":true,\"hotkey\":\"Alt+Space\"}")
		os.Exit(0)
	case "crash":
		fmt.Println("{\"ready\":true,\"tray\":true}")
		os.Exit(2)
	case "running":
		fmt.Println("{\"ready\":true,\"tray\":true,\"hotkey\":\"Alt+Space\"}")
		fmt.Println("{\"ready\":true,\"tray\":true,\"hotkey\":\"Ctrl+Alt+O\"}")
	default:
		os.Exit(2)
	}
	if n, err := io.Copy(io.Discard, os.Stdin); n != 0 || err != nil {
		os.Exit(3)
	}
	if err := os.WriteFile("received-eof", nil, 0600); err != nil {
		os.Exit(4)
	}
	os.Exit(0)
}

func TestDesktopClientLifetime(t *testing.T) {
	for _, mode := range []string{"running", "duplicate", "empty", "invalid", "blocked", "crash"} {
		t.Run(mode, func(t *testing.T) {
			dir := fixtureDir(t)
			s := &Server{port: 100000 + os.Getpid(), file: filepath.Join(dir, "services.json")}
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			var locked *os.File
			if mode == "running" {
				// Verify that Windows also permits starting the image while
				// its hash-checked handle denies writes and replacement.
				name := filepath.Join(dir, "Orbit-Desktop.exe")
				image, err := os.ReadFile(exe)
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(name, image, 0700); err != nil {
					t.Fatal(err)
				}
				digest := fmt.Sprintf("%x", sha256.Sum256(image))
				locked = desktopSibling(filepath.Join(dir, "Orbit.exe"), digest)
				if locked == nil {
					t.Fatal("pinned test image rejected")
				}
				exe = locked.Name()
			}
			cmd := desktopCommand(exe, s.file, s.port, false)
			cmd.Dir = dir
			cmd.Args = []string{exe, "-test.run=^TestDesktopFixture$"}
			cmd.Env = append(cmd.Env, "ORBIT_TEST_DESKTOP_FIXTURE="+mode)
			timeout := 8 * time.Second
			if mode == "blocked" {
				timeout = 250 * time.Millisecond
			}
			stop, result := make(chan struct{}), make(chan bool, 1)
			shutdown := sync.OnceFunc(func() { close(stop) })
			defer shutdown()
			var releases int
			go func() {
				result <- s.runDesktopClient(cmd, stop, func() error {
					releases++
					if locked != nil {
						return locked.Close()
					}
					return nil
				}, timeout)
			}()
			want := map[string]string{"running": "Ctrl+Alt+O", "duplicate": "Alt+Space"}[mode]
			if want != "" {
				for start := time.Now(); s.desktopInfo()["hotkey"] != want; {
					if time.Since(start) > timeout {
						t.Fatal("no valid status")
					}
					time.Sleep(10 * time.Millisecond)
				}
				if s.desktopInfo()["enabled"] != true {
					t.Fatal("tray not marked available")
				}
				shutdown()
			}
			select {
			case ok := <-result:
				if ok != (want != "") || releases != 1 || s.desktopInfo()["enabled"] != false {
					t.Fatalf("wrong fallback or cleanup, handled=%v, releases=%d", ok, releases)
				}
			case <-time.After(15 * time.Second):
				t.Fatal("desktop supervisor hung")
			}
			if mode == "running" || mode == "blocked" || mode == "invalid" {
				if _, err = os.Stat(filepath.Join(dir, "received-eof")); err != nil {
					t.Fatal("fixture did not receive graceful EOF")
				}
			}
		})
	}
}

func TestDesktopActivationMatchesProfile(t *testing.T) {
	// Synthetic event namespace above the valid TCP range so this test cannot
	// signal a genuine desktop, even if Orbit is running concurrently.
	s := &Server{port: 100000 + os.Getpid(), file: filepath.Join(fixtureDir(t), "one.json")}
	event := "Local\\Orbit.Native.Activate." + strconv.Itoa(s.port)
	h, _, err := kernel.NewProc("CreateEventW").Call(0, 0, 0, uintptr(unsafe.Pointer(trayString(event))))
	if h == 0 {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(syscall.Handle(h))
	inUse := &net.OpError{Op: "listen", Err: syscall.Errno(10048)}
	fake := func() *os.File {
		f, err := os.Open(os.DevNull)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	unmark := s.markDesktop()
	defer unmark()
	other := &Server{port: s.port, file: s.file + ".other"}
	if other.signalDesktop(inUse, fake) || s.signalDesktop(syscall.EINVAL, fake) || s.signalDesktop(inUse, func() *os.File { return nil }) {
		t.Fatal("unrelated profile or missing client signalled")
	}
	if n, _ := syscall.WaitForSingleObject(syscall.Handle(h), 0); n != syscall.WAIT_TIMEOUT {
		t.Fatal("unexpected activation")
	}
	if !s.signalDesktop(inUse, fake) {
		t.Fatal("same-profile second launch did not signal")
	}
	if n, _ := syscall.WaitForSingleObject(syscall.Handle(h), 0); n != syscall.WAIT_OBJECT_0 {
		t.Fatal("missing activation")
	}
}
