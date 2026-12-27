//go:build windows

package orbit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

func updateOwner(st os.FileInfo) bool {
	info, ok := st.Sys().(*syscall.Win32FileAttributeData)
	return ok && info.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

func updatePlatform(s *Server, l releaseLayout) error {
	name := filepath.Base(l.live)
	if runtime.GOARCH != "amd64" || !(strings.EqualFold(name, "Orbit.exe") || strings.EqualFold(name, l.artifact)) {
		return errors.New("Windows x64 更新需要程序名 Orbit.exe 或 Orbit-windows-amd64.exe")
	}
	if s.panel.elevated {
		return errors.New("请使用普通用户身份启动 Orbit 后再更新")
	}
	return trustedPath(filepath.Dir(l.live), true)
}

// Passed to a child of this process over a private pipe, never deserialized
// from a web request. Preserve the original working directory and flags.
type desktopRelease struct {
	Request updateRequest
	Name    string
	Port    int
	Flags   []string
}

func hiddenUpdateProcess(command string, args ...string) *exec.Cmd {
	cmd := exec.Command(command, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	return cmd
}

const updateWorkerFlag = "--orbit-release-worker"

func startUpdateWorker(s *Server, l releaseLayout, r updateRequest, current string) error {
	staged, _, err := stageRelease(l.live, l.root, current)
	if err != nil {
		return err
	}
	defer os.Remove(staged)
	worker := filepath.Join(l.root, "worker.exe")
	if err = os.Rename(staged, worker); err != nil {
		return err
	}
	cmd := hiddenUpdateProcess(worker, updateWorkerFlag)
	cmd.Env = append(os.Environ(), "ORBIT_PASSWORD="+s.password)
	msg, err := json.Marshal(desktopRelease{r, filepath.Base(l.live), s.port, os.Args[1:]})
	if err != nil {
		return err
	}
	cmd.Stdin = bytes.NewReader(msg)
	ack, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer ack.Close()
	if err = cmd.Start(); err != nil {
		return err
	}
	ready := make(chan bool, 1)
	go func() {
		var b [1]byte
		_, err := io.ReadFull(ack, b[:])
		ready <- err == nil && b[0] == 1
	}()
	// The helper signals only after preflight, backup and parent handle acquisition.
	select {
	case ok := <-ready:
		if ok {
			go cmd.Wait()
			return nil
		}
	case <-time.After(25 * time.Second):
		_ = cmd.Process.Kill()
	}
	_ = cmd.Wait()
	return errors.New("更新助手未能完成备份，请检查磁盘空间和更新包")
}

func handleUpdateWorker() bool {
	if len(os.Args) != 2 || os.Args[1] != updateWorkerFlag {
		return false
	}
	var setup desktopRelease
	if json.NewDecoder(io.LimitReader(os.Stdin, 256<<10)).Decode(&setup) != nil {
		return true
	}
	self, err := os.Executable()
	if err != nil || filepath.Base(self) != "worker.exe" || filepath.Base(filepath.Dir(self)) != "updates" {
		return true
	}
	if !strings.EqualFold(setup.Name, "Orbit.exe") && !strings.EqualFold(setup.Name, releaseArtifact()) {
		return true
	}
	root := filepath.Dir(self)
	l := releaseLayout{filepath.Join(filepath.Dir(root), setup.Name), root, releaseArtifact()}
	parent, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(setup.Request.PID))
	if err != nil {
		return true
	}
	defer syscall.CloseHandle(parent)
	var child *exec.Cmd
	var done chan struct{}
	first := true
	driver := releaseDriver{
		stop: func() error {
			if first {
				first = false
				if _, err := os.Stdout.Write([]byte{1}); err != nil {
					return err
				}
				result, err := syscall.WaitForSingleObject(parent, 60000)
				if err != nil || result != syscall.WAIT_OBJECT_0 {
					return errors.New("原程序未退出")
				}
			} else if child != nil && child.Process != nil {
				// The only process we can terminate is the exact replacement process
				// started by this helper. Never discover a target by name or listener.
				select {
				case <-done:
					return nil
				default:
				}
				if err := child.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
					return err
				}
				select {
				case <-done:
				case <-time.After(8 * time.Second):
					return errors.New("新程序尚未退出")
				}
			}
			return nil
		},
		start: func() error {
			child = hiddenUpdateProcess(l.live, setup.Flags...)
			if err := child.Start(); err != nil {
				return err
			}
			done = make(chan struct{})
			go func(cmd *exec.Cmd, ch chan struct{}) { _ = cmd.Wait(); close(ch) }(child, done)
			return awaitOrbit(setup.Port, func() bool {
				select {
				case <-done:
					return false
				default:
					return true
				}
			})
		},
	}
	if err = l.runWorker(setup.Request, driver); err != nil {
		_ = storePrivate(filepath.Join(root, "last-error.json"), fmt.Sprint(err))
	}
	return true
}
