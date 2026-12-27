package orbit

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// Program is saved by the service editor. Only the stored value may be passed
// to Control. Executable is never resolved via PATH or handed to a shell.
type Program struct {
	WithOrbit  bool     `json:"withOrbit,omitempty"`
	Executable string   `json:"executable"`
	Args       []string `json:"args"`
	Dir        string   `json:"dir"`
	Restart    bool     `json:"restart"`
}

type ProcessStatus struct {
	ToolID   string `json:"toolID,omitempty"`
	Template bool   `json:"template,omitempty"`
	State    string `json:"state"`
	Pid      int    `json:"pid"`
	Error    string `json:"error"`
	Restarts int    `json:"restarts"`
}

func programPath(path string) bool {
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
		return false
	}
	// Do not allow UNC shares, device paths or alternate streams.
	return runtime.GOOS != "windows" || len(filepath.VolumeName(path)) == 2 && !strings.Contains(path[2:], ":")
}

func validateProgram(p Program) error {
	if !programPath(p.Executable) || runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(p.Executable), ".exe") {
		return errors.New("请填写本机可执行文件的绝对路径，Windows 仅支持 .exe")
	}
	if p.Dir != "" {
		if !programPath(p.Dir) {
			return errors.New("工作目录必须是本机绝对路径")
		}
		if info, err := os.Stat(p.Dir); err != nil || !info.IsDir() {
			return errors.New("请检查工作目录是否存在并可访问")
		}
	}
	info, err := os.Stat(p.Executable)
	if err != nil || !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm()&0111 == 0 {
		return errors.New("可执行文件不存在或没有执行权限")
	}
	if len(p.Args) > 256 {
		return errors.New("启动参数过多")
	}
	for _, arg := range p.Args {
		if strings.ContainsRune(arg, 0) {
			return errors.New("启动参数包含无效字符")
		}
	}
	return nil
}

const (
	processLines     = 300
	processLineLimit = 2048
	processAttempts  = 3
)

type processLog struct {
	mu          sync.Mutex
	ring        [processLines]string
	count, next int
}

func (l *processLog) add(line string) {
	line = strings.TrimRight(line, "\r\n")
	if len(line) > processLineLimit {
		line = line[:processLineLimit] + "…"
	}
	line = time.Now().Format("15:04:05") + "  " + strings.ToValidUTF8(line, "�")
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ring[l.next] = line
	l.next = (l.next + 1) % processLines
	l.count = min(l.count+1, processLines)
}

func (l *processLog) read() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]string, l.count)
	for i := range out {
		out[i] = l.ring[(l.next-l.count+processLines+i)%processLines]
	}
	return out
}

// An unbounded line must never stop stdout consumption or block the child.
func (l *processLog) drain(src io.Reader) {
	r := bufio.NewReaderSize(src, processLineLimit+2)
	skipping := false
	for {
		line, err := r.ReadSlice('\n')
		if !skipping && len(line) > 0 {
			l.add(string(line))
		}
		skipping = err == bufio.ErrBufferFull
		if err != nil && !skipping {
			return
		}
	}
}

type managedProcess struct {
	status     ProcessStatus
	log        processLog
	stop, done chan struct{}
}

type ProcessManager struct {
	op      sync.Mutex // serialize explicit actions, independent of polling and logs
	mu      sync.Mutex
	entries map[int]*managedProcess
	closed  bool
}

func (m *ProcessManager) Status(port int) ProcessStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.entries[port]; p != nil {
		return p.status
	}
	return ProcessStatus{State: "stopped"}
}

func (m *ProcessManager) Busy(port int) bool { return m.Status(port).State != "stopped" }

func (m *ProcessManager) Logs(port int) []string {
	m.mu.Lock()
	p := m.entries[port]
	m.mu.Unlock()
	if p == nil {
		return []string{}
	}
	return p.log.read()
}

func (m *ProcessManager) Forget(port int) {
	m.op.Lock()
	defer m.op.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	if p := m.entries[port]; p != nil && p.status.State == "stopped" {
		delete(m.entries, port)
	}
}

// Called under mu. Nothing here discovers or adopts an existing listener.
func (p *managedProcess) cancel() {
	if p.status.State != "stopping" {
		p.status.State = "stopping"
		close(p.stop)
	}
}

func (m *ProcessManager) Close() {
	m.op.Lock()
	defer m.op.Unlock()
	m.closed = true
	m.mu.Lock()
	var waits []chan struct{}
	for _, p := range m.entries {
		if p.status.State != "stopped" {
			p.cancel()
			waits = append(waits, p.done)
		}
	}
	m.mu.Unlock()
	timeout := time.After(6 * time.Second)
	for _, done := range waits {
		select {
		case <-done:
		case <-timeout:
			return
		}
	}
}

func (m *ProcessManager) Control(port int, p Program, action string) error {
	if port < 1 || port > 65535 {
		return errors.New("本机端口无效")
	}
	switch action {
	case "start", "restart":
		p.Args = slices.Clone(p.Args)
		if err := validateProgram(p); err != nil {
			return err
		}
	case "stop":
		// A renamed or removed executable must not prevent stopping its process.
	default:
		return errors.New("不支持的程序操作")
	}
	m.op.Lock()
	defer m.op.Unlock()
	if m.closed {
		return errors.New("托管器正在退出")
	}

	m.mu.Lock()
	entry := m.entries[port]
	running := entry != nil && entry.status.State != "stopped"
	if action != "start" {
		if !running {
			m.mu.Unlock()
			return errors.New("此端口没有由 Orbit 启动的程序")
		}
		entry.cancel()
		m.mu.Unlock()
		select {
		case <-entry.done:
		case <-time.After(6 * time.Second):
			return errors.New("程序退出超时，请检查日志和端口状态")
		}
		if action == "stop" {
			return nil
		}
		m.mu.Lock()
	} else if running {
		m.mu.Unlock()
		return errors.New("程序已由 Orbit 托管，请勿重复启动")
	}
	if entry == nil {
		if m.entries == nil {
			m.entries = make(map[int]*managedProcess)
		}
		entry = &managedProcess{}
		m.entries[port] = entry
	}
	entry.stop, entry.done = make(chan struct{}), make(chan struct{})
	entry.status = ProcessStatus{State: "starting"}
	m.mu.Unlock()

	// Wait only for OS process creation, not application-specific readiness.
	started := make(chan error, 1)
	go m.supervise(entry, port, p, started)
	return <-started
}

func (m *ProcessManager) supervise(entry *managedProcess, port int, p Program, started chan<- error) {
	attempts := 0
	var result error
	defer func() {
		m.mu.Lock()
		entry.status.State = "stopped"
		entry.status.Pid = 0
		entry.status.Error = ""
		if result != nil {
			entry.status.Error = result.Error()
		}
		close(entry.done)
		m.mu.Unlock()
		if started != nil {
			started <- result
		}
	}()
	for {
		launch := time.Now()
		child, err := launchManaged(port, p, &entry.log)
		if err != nil {
			result = err
			entry.log.add("[Orbit] " + err.Error())
			return
		}
		m.mu.Lock()
		if entry.status.State != "stopping" {
			entry.status.State = "running"
			entry.status.Pid = child.pid
			entry.status.Error = ""
		}
		m.mu.Unlock()
		if started != nil {
			started <- nil
			started = nil
		}
		err = child.wait(entry.stop)
		select {
		case <-entry.stop:
			entry.log.add("[Orbit] 程序已停止")
			return
		default:
		}
		if err == nil {
			entry.log.add("[Orbit] 程序已正常退出")
			return
		}
		entry.log.add("[Orbit] " + err.Error())
		if time.Since(launch) >= time.Minute {
			attempts = 0
		}
		if !p.Restart || attempts >= processAttempts {
			result = err
			if p.Restart {
				result = fmt.Errorf("已连续重试 %d 次，暂停自动重启。%w", processAttempts, err)
				entry.log.add("[Orbit] " + result.Error())
			}
			return
		}
		delay := time.Second << attempts
		attempts++
		m.mu.Lock()
		if entry.status.State != "stopping" {
			entry.status.Pid = 0
			entry.status.State = "starting"
			entry.status.Error = err.Error()
		}
		m.mu.Unlock()
		entry.log.add(fmt.Sprintf("[Orbit] %d 秒后自动重启（%d/%d）", int(delay.Seconds()), attempts, processAttempts))
		select {
		case <-entry.stop:
			entry.log.add("[Orbit] 已取消自动重启")
			return
		case <-time.After(delay):
		}
		m.mu.Lock()
		if entry.status.State == "stopping" {
			m.mu.Unlock()
			return
		}
		entry.status.Restarts++
		m.mu.Unlock()
	}
}

type runningChild struct {
	*managedChild
	pipe    *os.File
	drained chan struct{}
}

func launchManaged(port int, p Program, log *processLog) (*runningChild, error) {
	if err := validateProgram(p); err != nil {
		return nil, err
	}
	// OS errors can include the executable and its directory. Only the
	// authenticated log may carry those details, never state or events.
	launchError := func(err error) error {
		log.add("[Orbit] " + err.Error())
		return errors.New("启动失败，请检查程序格式、权限和参数，详情见运行日志")
	}
	if p.Dir == "" {
		p.Dir = filepath.Dir(p.Executable)
	}
	null, err := os.Open(os.DevNull)
	if err != nil {
		return nil, launchError(err)
	}
	defer null.Close()
	reader, writer, err := os.Pipe()
	if err != nil {
		return nil, launchError(err)
	}
	defer writer.Close()
	// Probe a local bind only. Avoid connecting to or signalling any current owner.
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		reader.Close()
		return nil, fmt.Errorf("本机端口 %d 被占用或不可用，请检查端口", port)
	}
	ln.Close()
	child, err := startManaged(p, null, writer)
	if err != nil {
		reader.Close()
		return nil, launchError(err)
	}
	log.add(fmt.Sprintf("[Orbit] 程序已启动，PID %d", child.pid))
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		log.drain(reader)
	}()
	return &runningChild{child, reader, drained}, nil
}

func (c *runningChild) wait(stop <-chan struct{}) error {
	err := c.managedChild.wait(stop)
	// A daemon that detached and retained a copy of stdout must not keep a
	// completed run alive, or append to a subsequent run's log.
	select {
	case <-c.drained:
	case <-time.After(time.Second):
	}
	c.pipe.Close()
	<-c.drained
	return err
}
