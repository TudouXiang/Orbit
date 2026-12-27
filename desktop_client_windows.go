package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// Optional release pin for a separate or embedded Windows companion:
// -X main.desktopSHA256=<hex>.
var desktopSHA256 string

func (s *Server) startDesktop() func() {
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		cfg, err := filepath.Abs(s.file)
		if err == nil {
			if app := openDesktop(true); app != nil {
				cmd := desktopCommand(app.Name(), cfg, s.port, s.openWindow)
				if s.runDesktopClient(cmd, stop, app.Close, 12*time.Second) {
					return
				}
			}
		}
		// Never overlap two tray owners. A failed client has already been
		// stopped and reaped by the time we register the original shortcuts.
		select {
		case <-stop:
			return
		default:
		}
		shutdown := s.startLegacyDesktop()
		<-stop
		shutdown()
	}()
	return sync.OnceFunc(func() { close(stop); <-done })
}

// Do not search PATH, the working directory, a profile or an environment
// override. Reject network drives, junctions and symlinked path components.
func openDesktop(install bool) *os.File {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	return resolveDesktop(exe, desktopSHA256, install)
}

func desktopDirectory(exe string) string {
	if !filepath.IsAbs(exe) || len(filepath.VolumeName(exe)) != 2 {
		return ""
	}
	dir := filepath.Dir(exe)
	for d := dir; ; d = filepath.Dir(d) {
		if filepath.Dir(d) == d {
			kind, _, _ := kernel.NewProc("GetDriveTypeW").Call(uintptr(unsafe.Pointer(trayString(d))))
			if kind != 3 { // DRIVE_FIXED
				return ""
			}
			break
		}
		if trustedPath(d, true) != nil {
			return ""
		}
	}
	return dir
}

func desktopSibling(exe, expected string) *os.File {
	dir := desktopDirectory(exe)
	if dir == "" {
		return nil
	}
	return checkedDesktop(filepath.Join(dir, "Orbit-Desktop.exe"), expected)
}

func checkedDesktop(file, expected string) *os.File {
	// Hold a read-only, non-delete-shareable handle across verification and
	// CreateProcess. Opening the reparse point itself avoids following a swap.
	h, err := syscall.CreateFile(trayString(file), syscall.GENERIC_READ, syscall.FILE_SHARE_READ, nil,
		syscall.OPEN_EXISTING, syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil
	}
	f := os.NewFile(uintptr(h), file)
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || !updateOwner(st) || st.Size() <= 0 || st.Size() > maxUpdateBytes {
		f.Close()
		return nil
	}
	if expected != "" {
		hash := sha256.New()
		if _, err = io.Copy(hash, f); err != nil || !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), expected) {
			f.Close()
			return nil
		}
	}
	return f
}

func desktopCommand(exe, cfg string, port int, openWindow bool) *exec.Cmd {
	args := []string{"--port", strconv.Itoa(port), "--config", cfg, "--parent", strconv.Itoa(os.Getpid())}
	if !openWindow {
		args = append([]string{"--tray"}, args...)
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	// Only the Windows runtime and shell need these. No Orbit credentials,
	// proxy URLs, API tokens or operator keys are passed to the companion.
	cmd.Env = []string{}
	for _, name := range []string{"SystemRoot", "SystemDrive", "WINDIR", "TEMP", "TMP", "APPDATA",
		"LOCALAPPDATA", "USERPROFILE", "ProgramFiles", "ProgramFiles(x86)", "ProgramData"} {
		if value, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	return cmd
}

type desktopReport struct {
	Ready    bool   `json:"ready"`
	Existing bool   `json:"existing"`
	Tray     bool   `json:"tray"`
	Hotkey   string `json:"hotkey"`
	Error    string `json:"error"`
}

func (r desktopReport) valid() bool {
	if !r.Ready || (!r.Tray && r.Hotkey == "") {
		return false
	}
	if r.Hotkey == "" {
		return true
	}
	for _, k := range trayKeys {
		if r.Hotkey == k.name {
			return true
		}
	}
	return false
}

func (s *Server) runDesktopClient(cmd *exec.Cmd, stop <-chan struct{}, release func() error, timeout time.Duration) bool {
	release = sync.OnceValue(release)
	defer release()
	in, err := cmd.StdinPipe()
	if err != nil {
		return false
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return false
	}
	defer out.Close()
	if err = cmd.Start(); err != nil {
		return false
	}
	release()
	updates := make(chan desktopReport)
	abort := make(chan struct{})
	go func() {
		defer close(updates)
		scan := bufio.NewScanner(out)
		scan.Buffer(nil, 4096)
		for scan.Scan() {
			var report desktopReport
			if json.Unmarshal(scan.Bytes(), &report) != nil {
				report = desktopReport{}
			}
			select {
			case updates <- report:
			case <-abort:
				return
			}
		}
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ready, existing, stopping := false, false, false
loop:
	for {
		select {
		case <-stop:
			stopping = true
			break loop
		case <-timer.C:
			break loop
		case report, ok := <-updates:
			if !ok {
				break loop
			}
			if !report.valid() {
				ready = false
				break loop
			}
			if !ready {
				timer.Stop()
				ready, existing = true, report.Existing
				unmark := s.markDesktop()
				defer unmark()
				defer s.setDesktopStatus(false, "", "")
			}
			message := ""
			if !report.Tray {
				message = "系统托盘不可用"
			} else if report.Error != "" {
				message = "全局快捷键不可用，可在系统托盘中更换"
			}
			s.setDesktopStatus(true, report.Hotkey, message)
		}
	}
	// EOF is the normal shutdown request. Allow the Rust tray to unregister
	// its icon and hotkey, then terminate only this process if it is stuck.
	close(abort)
	force := time.AfterFunc(3*time.Second, func() { _ = cmd.Process.Kill() })
	in.Close()
	out.Close()
	err = cmd.Wait()
	force.Stop()
	if existing && ready && err == nil {
		// A standalone client already owned the tray. It is not our child.
		<-stop
	}
	return stopping || (ready && err == nil)
}

func (s *Server) desktopMarker() string {
	cfg, err := filepath.Abs(s.file)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("Local\\Orbit.Native.Profile.%d.%x", s.port, sha256.Sum256([]byte(strings.ToLower(cfg))))
}

func (s *Server) markDesktop() func() {
	h, _, _ := kernel.NewProc("CreateEventW").Call(0, 0, 0, uintptr(unsafe.Pointer(trayString(s.desktopMarker()))))
	return func() {
		if h != 0 {
			syscall.CloseHandle(syscall.Handle(h))
		}
	}
}

// A busy port can belong to a different service or profile. Signal the native
// activation event only for an already-confirmed matching Orbit instance.
func (s *Server) activateDesktop(err error) bool {
	return s.signalDesktop(err, func() *os.File { return openDesktop(false) })
}

func (s *Server) signalDesktop(err error, lookup func() *os.File) bool {
	if !errors.Is(err, syscall.Errno(10048)) { // WSAEADDRINUSE
		return false
	}
	open := kernel.NewProc("OpenEventW")
	h, _, _ := open.Call(syscall.SYNCHRONIZE, 0, uintptr(unsafe.Pointer(trayString(s.desktopMarker()))))
	if h == 0 {
		return false
	}
	defer syscall.CloseHandle(syscall.Handle(h))
	app := lookup()
	if app == nil {
		return false
	}
	app.Close()
	event := "Local\\Orbit.Native.Activate." + strconv.Itoa(s.port)
	h, _, _ = open.Call(2, 0, uintptr(unsafe.Pointer(trayString(event)))) // EVENT_MODIFY_STATE
	if h == 0 {
		return false
	}
	defer syscall.CloseHandle(syscall.Handle(h))
	ok, _, _ := kernel.NewProc("SetEvent").Call(h)
	return ok != 0
}
