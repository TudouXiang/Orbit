package orbit

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const runnerFixture = "-test.run=^TestManagedFixture$"

// Exercise the same process tree and pipe paths as a real service, using
// only this test binary and temporary loopback listeners.
func TestManagedFixture(t *testing.T) {
	if len(os.Args) < 5 || os.Args[1] != runnerFixture || os.Args[2] != "--" {
		return
	}
	mode, addr := os.Args[3], os.Args[4]
	switch mode {
	case "error":
		fmt.Fprintln(os.Stderr, "fixture crash")
		os.Exit(17)
	case "success":
		os.Exit(0)
	case "tree":
		cmd := exec.Command(os.Args[0], runnerFixture, "--", "serve", addr)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer cmd.Process.Kill()
	case "serve":
		listener, err := net.Listen("tcp4", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer listener.Close()
		if len(os.Args) > 5 {
			if _, err := os.Stat("marker"); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintln(os.Stdout, strings.Join(os.Args[5:], "|"))
		}
		fmt.Fprintln(os.Stderr, "fixture ready")
	default:
		t.Fatal("bad test mode")
	}
	time.Sleep(30 * time.Second)
}

func runnerSample(t *testing.T, mode string) (int, Program) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	defer listener.Close()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return port, Program{Executable: executable, Args: []string{runnerFixture, "--", mode, listener.Addr().String()}, Dir: t.TempDir()}
}

func runnerWait(t *testing.T, m *ProcessManager, port int, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout: %+v %q", m.Status(port), m.Logs(port))
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func TestManagedLifecycle(t *testing.T) {
	port, p := runnerSample(t, "serve")
	args := []string{"three little words", "a & b", "中文", `"quote"`, ""}
	p.Args = append(p.Args, args...)
	if err := os.WriteFile(filepath.Join(p.Dir, "marker"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	var m ProcessManager
	defer m.Close()
	for i, action := range []string{"start", "restart"} {
		if err := m.Control(port, p, action); err != nil {
			t.Fatal(err)
		}
		runnerWait(t, &m, port, func() bool { return strings.Count(strings.Join(m.Logs(port), "\n"), "fixture ready") == i+1 })
		st := m.Status(port)
		if !m.Busy(port) || st.State != "running" || st.Pid <= 0 || st.Error != "" {
			t.Fatal(st)
		}
		if !strings.Contains(strings.Join(m.Logs(port), "\n"), strings.Join(args, "|")) {
			t.Fatal("arguments changed", m.Logs(port))
		}
		if m.Control(port, p, "start") == nil {
			t.Fatal("duplicate launch accepted")
		}
		m.Forget(port)
		if !m.Busy(port) {
			t.Fatal("forgot active child")
		}
	}
	if err := m.Control(port, Program{}, "stop"); err != nil {
		t.Fatal(err)
	}
	if m.Busy(port) || m.Status(port).Error != "" {
		t.Fatal(m.Status(port))
	}
	m.Forget(port)
	if len(m.Logs(port)) != 0 {
		t.Fatal("forgotten log visible")
	}
}

func TestManagedChildrenAndClose(t *testing.T) {
	port, p := runnerSample(t, "tree")
	var m ProcessManager
	defer m.Close()
	if err := m.Control(port, p, "start"); err != nil {
		t.Fatal(err)
	}
	runnerWait(t, &m, port, func() bool { return strings.Contains(strings.Join(m.Logs(port), "\n"), "fixture ready") })
	m.Close()
	runnerWait(t, &m, port, func() bool {
		ln, err := net.Listen("tcp4", p.Args[3])
		if err != nil {
			return false
		}
		ln.Close()
		return true
	})
	if m.Busy(port) || m.Control(port, p, "start") == nil {
		t.Fatal("closed manager still active")
	}
}

func TestManagedRetries(t *testing.T) {
	port, p := runnerSample(t, "error")
	p.Restart = true
	var m ProcessManager
	defer m.Close()
	if err := m.Control(port, p, "start"); err != nil {
		t.Fatal(err)
	}
	runnerWait(t, &m, port, func() bool { return m.Status(port).State == "starting" })
	if err := m.Control(port, p, "stop"); err != nil {
		t.Fatal(err)
	}
	if m.Busy(port) || m.Status(port).Restarts != 0 {
		t.Fatal("cancelled retry was run")
	}
	if err := m.Control(port, p, "start"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(22 * time.Second)
	for m.Busy(port) && time.Now().Before(deadline) {
		time.Sleep(40 * time.Millisecond)
	}
	st := m.Status(port)
	if st.State != "stopped" || st.Restarts != processAttempts || !strings.Contains(st.Error, "暂停自动重启") {
		t.Fatal(st, m.Logs(port))
	}
	p.Args[2] = "success"
	if err := m.Control(port, p, "start"); err != nil {
		t.Fatal(err)
	}
	runnerWait(t, &m, port, func() bool { return !m.Busy(port) })
	if m.Status(port).Error != "" || m.Status(port).Restarts != 0 {
		t.Fatal("normal exit retried")
	}
}

func TestManagedValidation(t *testing.T) {
	_, p := runnerSample(t, "success")
	for _, bad := range []Program{
		{}, {Executable: "python.exe"}, {Executable: p.Dir},
		{Executable: p.Executable, Dir: "."},
		{Executable: p.Executable, Args: []string{"bad\x00arg"}},
	} {
		if validateProgram(bad) == nil {
			t.Errorf("accepted %#v", bad)
		}
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	var m ProcessManager
	defer m.Close()
	for _, op := range []string{"start", "stop", "restart", "not-supported"} {
		if m.Control(port, p, op) == nil || m.Busy(port) {
			t.Fatal("adopted a foreign listener")
		}
	}
}

func TestManagedOutputLimits(t *testing.T) {
	var log processLog
	for i := 0; i < processLines+20; i++ {
		log.add(strconv.Itoa(i))
	}
	saved := log.read()
	if len(saved) != processLines || !strings.HasSuffix(saved[0], "  20") {
		t.Fatal("bad ring rotation")
	}
	log.drain(strings.NewReader(strings.Repeat("a", 1024*1024) + "\nafter\n"))
	got := log.read()
	if !strings.HasSuffix(got[len(got)-1], "after") || !strings.HasSuffix(got[len(got)-2], "…") {
		t.Fatal("bad long line handling")
	}
}
