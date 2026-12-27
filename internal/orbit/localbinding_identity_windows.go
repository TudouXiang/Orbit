package orbit

import (
	"context"
	"encoding/json"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

type bindingIdentity struct {
	process, supervisor syscall.Handle
	lock                paseoLock
}

type paseoLock struct {
	Pid       uint32
	Listen    string
	StartedAt time.Time
}

func currentPaseo() (paseoLock, error) {
	var lock paseoLock
	data, err := bindingRead(paseoHome + `\paseo.pid`)
	if err != nil || json.Unmarshal(data, &lock) != nil || lock.Pid <= 1 || lock.Listen != "127.0.0.1:6767" || lock.StartedAt.IsZero() {
		return paseoLock{}, errBindingIdentity
	}
	return lock, nil
}

func (id bindingIdentity) close() {
	if id.process != 0 {
		syscall.CloseHandle(id.process)
	}
	if id.supervisor != 0 {
		syscall.CloseHandle(id.supervisor)
	}
}

func bindingAlive(h syscall.Handle) bool {
	status, err := syscall.WaitForSingleObject(h, 0)
	return err == nil && status == syscall.WAIT_TIMEOUT
}

func (id bindingIdentity) samePaseo() bool {
	lock, err := currentPaseo()
	return err == nil && lock == id.lock && bindingAlive(id.process) && bindingAlive(id.supervisor)
}

type bindingCommand struct {
	PID, Parent uint32
	Created     uint64
	Line        string
}

// Win32_Process is queried only on an explicit change, never during polling.
// Use fixed PowerShell source with numeric OS process IDs as the only inputs.
// The results remain local, including on error.
func bindingCommands(pid, supervisor uint32) ([]bindingCommand, error) {
	filter := "ProcessId=" + strconv.FormatUint(uint64(pid), 10)
	if supervisor != 0 {
		filter += " OR ProcessId=" + strconv.FormatUint(uint64(supervisor), 10)
	}
	source := `$ErrorActionPreference='Stop'
[Console]::OutputEncoding=[Text.UTF8Encoding]::new($false)
$rows=@(Get-CimInstance -ClassName Win32_Process -Filter '` + filter + `' -Property ProcessId,ParentProcessId,CreationDate,CommandLine | ForEach-Object {
[pscustomobject]@{PID=$_.ProcessId;Parent=$_.ParentProcessId;Created=$_.CreationDate.ToUniversalTime().ToFileTimeUtc();Line=$_.CommandLine}
})
ConvertTo-Json -InputObject $rows -Compress`
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", source)
	hideWindow(cmd)
	data, err := cmd.Output()
	var rows []bindingCommand
	if err != nil || json.Unmarshal(data, &rows) != nil {
		return nil, errBindingIdentity
	}
	return rows, nil
}

func (app localApp) matchesCommand(line string, supervisor bool) bool {
	if len(line) == 0 || len(line) > 4096 {
		return false
	}
	ptr, err := syscall.UTF16PtrFromString(line)
	if err != nil {
		return false
	}
	var n int32
	argv, err := syscall.CommandLineToArgv(ptr, &n)
	if err != nil {
		return false
	}
	defer syscall.LocalFree(syscall.Handle(uintptr(unsafe.Pointer(argv))))
	if n < 2 || n > 8 || !strings.EqualFold(syscall.UTF16ToString(argv[0][:]), app.exe) {
		return false
	}
	args := make([]string, n-1)
	for i := range args {
		args[i] = syscall.UTF16ToString(argv[i+1][:])
	}
	if app.port == 6767 {
		entry := paseoServer + `server\server\daemon-worker.js`
		if supervisor {
			entry = paseoServer + `scripts\supervisor-entrypoint.js`
		}
		return len(args) == 1 && strings.EqualFold(args[0], entry)
	}
	if app.exe == bindingNode && strings.EqualFold(args[0], bindingRoot+`\`+app.args[0]) {
		args[0] = app.args[0]
	}
	return slices.Equal(args, app.args)
}

// WMI timestamps have microsecond precision. Compare against the creation
// time of the handle that will actually be used, then recheck the socket.
func (app localApp) checkHandle(h syscall.Handle, row bindingCommand, supervisor bool) bool {
	var created, exited, kernel, user syscall.Filetime
	if syscall.GetProcessTimes(h, &created, &exited, &kernel, &user) != nil {
		return false
	}
	ticks := uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime)
	return ticks/10 == row.Created/10 && app.isImage(h) && app.matchesCommand(row.Line, supervisor) && bindingAlive(h)
}

func (app localApp) verify(pid uint32, terminate bool) (bindingIdentity, error) {
	var id bindingIdentity
	const read = 0x1000 | syscall.SYNCHRONIZE
	var rights uint32 = read
	if terminate {
		rights |= syscall.PROCESS_TERMINATE
	}
	var err error
	id.process, err = syscall.OpenProcess(rights, false, pid)
	if err != nil {
		return bindingIdentity{}, errBindingIdentity
	}
	confirmed := false
	defer func() {
		if !confirmed {
			id.close()
		}
	}()
	if app.port == 6767 {
		id.lock, err = currentPaseo()
		if err != nil || id.lock.Pid == pid {
			return bindingIdentity{}, errBindingIdentity
		}
		id.supervisor, err = syscall.OpenProcess(read, false, id.lock.Pid)
		if err != nil {
			return bindingIdentity{}, errBindingIdentity
		}
	}
	rows, err := bindingCommands(pid, id.lock.Pid)
	if err != nil {
		return bindingIdentity{}, err
	}
	workerOK, supervisorOK := false, id.supervisor == 0
	for _, row := range rows {
		switch {
		case row.PID == pid:
			workerOK = app.checkHandle(id.process, row, false) && (id.supervisor == 0 || row.Parent == id.lock.Pid)
		case id.supervisor != 0 && row.PID == id.lock.Pid:
			started := time.Unix(0, int64(row.Created-116444736000000000)*100)
			age := id.lock.StartedAt.Sub(started)
			supervisorOK = app.checkHandle(id.supervisor, row, true) && age >= 0 && age <= time.Minute
		}
	}
	if !workerOK || !supervisorOK || id.supervisor != 0 && !id.samePaseo() {
		return bindingIdentity{}, errBindingIdentity
	}
	ports, err := bindingPorts(app.port)
	if owner, state := app.owner(ports); err != nil || state != "running" || owner != pid || !bindingAlive(id.process) {
		return bindingIdentity{}, errBindingIdentity
	}
	confirmed = true
	return id, nil
}
