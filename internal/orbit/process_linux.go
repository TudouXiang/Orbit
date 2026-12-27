package orbit

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

type managedChild struct {
	pid     int
	process *os.Process
}

func startManaged(p Program, in, out *os.File) (*managedChild, error) {
	env, err := managedToolEnv(p)
	if err != nil {
		return nil, err
	}
	// Pdeathsig follows the creating Linux thread. Keep that thread alive
	// until this supervisor finishes waiting for its direct child.
	runtime.LockOSThread()
	child, err := os.StartProcess(p.Executable, append([]string{p.Executable}, p.Args...), &os.ProcAttr{
		Dir: p.Dir, Env: env, Files: []*os.File{in, out, out},
		Sys: &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL},
	})
	if err != nil {
		runtime.UnlockOSThread()
		return nil, err
	}
	return &managedChild{child.Pid, child}, nil
}

// Observe the group leader's exit without reaping it. Its PID remains
// reserved until the last group signal, even under rapid process churn.
func (c *managedChild) awaitExit() error {
	const pPid = 1
	var info [16]uint64
	for {
		_, _, err := syscall.Syscall6(syscall.SYS_WAITID, pPid, uintptr(c.pid), uintptr(unsafe.Pointer(&info)), syscall.WEXITED|syscall.WNOWAIT, 0, 0)
		if err == syscall.EINTR {
			continue
		}
		if err != 0 {
			return err
		}
		return nil
	}
}

func (c *managedChild) wait(stop <-chan struct{}) error {
	defer runtime.UnlockOSThread()
	exited := make(chan error, 1)
	go func() { exited <- c.awaitExit() }()
	var err error
	select {
	case err = <-exited:
	case <-stop:
		syscall.Kill(-c.pid, syscall.SIGTERM)
		select {
		case err = <-exited:
		case <-time.After(2 * time.Second):
			syscall.Kill(-c.pid, syscall.SIGKILL)
			err = <-exited
		}
	}
	if err != syscall.ECHILD {
		syscall.Kill(-c.pid, syscall.SIGKILL)
	}
	status, waitErr := c.process.Wait()
	if waitErr != nil {
		return waitErr
	}
	if err != nil {
		return err
	}
	if !status.Success() {
		return fmt.Errorf("程序退出，%s", status)
	}
	return nil
}
