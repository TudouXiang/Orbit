package orbit

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"orbit/internal/procnet"
)

func hideWindow(*exec.Cmd) {}

var serviceName = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.:@+-]*$")

func validSystemUnit(name string) bool {
	return serviceName.MatchString(name) && len(withSuffix(name)) <= 255
}

func withSuffix(name string) string {
	if !strings.HasSuffix(name, ".service") {
		return name + ".service"
	}
	return name
}

// Only match system service cgroups. A user session or a container may
// contain another service with the same name in a different manager.
func systemUnit(cgroups string) string {
	for _, line := range strings.Split(cgroups, "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 || (parts[1] != "" && parts[1] != "name=systemd") {
			continue
		}
		for _, part := range strings.Split(strings.TrimPrefix(parts[2], "/"), "/") {
			if part == "user.slice" || strings.HasSuffix(part, ".scope") {
				break
			}
			if strings.HasSuffix(part, ".service") {
				if validUnit(part) {
					return part
				}
				break
			}
		}
	}
	return ""
}

func readProc(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}

func discover() ([]Listener, error) {
	net4, err := os.ReadFile("/proc/net/tcp")
	if err != nil {
		return nil, err
	}
	sockets := map[string]procnet.Listener{}
	procnet.ParseTCP(net4, sockets)
	net6, _ := os.ReadFile("/proc/net/tcp6")
	procnet.ParseTCP(net6, sockets)

	result := localListeners{}
	processes, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	for _, p := range processes {
		if len(sockets) == 0 {
			break
		}
		pid, err := strconv.Atoi(p.Name())
		if err != nil || pid <= 1 {
			continue
		} // systemd may hold socket activation descriptors
		base := "/proc/" + p.Name()
		fdDir := base + "/fd"
		fds, _ := os.ReadDir(fdDir)
		var owner Listener
		for _, fd := range fds {
			if len(sockets) == 0 {
				break
			}
			target, err := os.Readlink(fdDir + "/" + fd.Name())
			if err != nil {
				continue
			}
			sock, ok := sockets[target]
			if !ok {
				continue
			}
			// A process can own multiple sockets. Load its metadata just once
			// per scan, only if at least one descriptor matches a listener.
			if owner.PID == 0 {
				owner.PID = pid
				owner.Unit = systemUnit(readProc(base + "/cgroup"))
				owner.Process = readProc(base + "/comm")
			}
			owner.Port = sock.Port
			result.add(owner, sock.Priority)
			delete(sockets, target)
		}
	}
	// The process may run as another user, hiding its file descriptors.
	for _, sock := range sockets {
		result.add(Listener{Port: sock.Port}, sock.Priority)
	}
	return result.list(), nil
}

func systemUnitStates(names []string) map[string]string {
	states := make(map[string]string, len(names))
	args := []string{"show", "--property=Names,Id,LoadState,ActiveState", "--"}
	for _, name := range names {
		states[name] = "unknown"
		if validUnit(name) {
			args = append(args, withSuffix(name))
		}
	}
	if len(args) == 3 {
		return states
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	data, _ := exec.CommandContext(ctx, "systemctl", args...).Output()
	return parseUnitStates(states, string(data))
}

func parseUnitStates(states map[string]string, data string) map[string]string {
	loaded := map[string]string{}
	for _, block := range strings.Split(data, "\n\n") {
		fields := map[string]string{}
		for _, line := range strings.Split(block, "\n") {
			k, v, _ := strings.Cut(line, "=")
			fields[k] = v
		}
		if fields["LoadState"] != "loaded" {
			continue
		}
		var state string
		switch fields["ActiveState"] {
		case "active":
			state = "running"
		case "failed", "inactive":
			state = "stopped"
		default:
			continue
		}
		for _, name := range strings.Fields(fields["Id"] + " " + fields["Names"]) {
			loaded[name] = state
		}
	}
	for name := range states {
		if s, ok := loaded[withSuffix(name)]; ok {
			states[name] = s
		}
	}
	return states
}

func runUnit(name, action string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, "systemctl", "--no-ask-password", action, "--", withSuffix(name)).CombinedOutput()
	if ctx.Err() != nil {
		return errors.New("服务操作超时，请刷新查看实际状态")
	}
	if err != nil && len(data) > 0 {
		return fmt.Errorf("systemctl: %s", strings.TrimSpace(string(data)))
	}
	return err
}

func cpuTimes() (uint64, uint64) {
	line, _, _ := strings.Cut(readProc("/proc/stat"), "\n")
	fields := strings.Fields(line)
	if len(fields) < 5 {
		return 0, 0
	}
	var total, idle uint64
	// guest and guest_nice are already included in the user and nice fields.
	for i, v := range fields[1:min(9, len(fields))] {
		n, _ := strconv.ParseUint(v, 10, 64)
		total += n
		if i == 3 || i == 4 {
			idle += n
		}
	}
	return total, idle
}

func linuxName() string {
	fields := map[string]string{}
	for _, line := range strings.Split(readProc("/etc/os-release"), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok {
			fields[k] = strings.Trim(v, "\"'")
		}
	}
	if fields["ID"] == "debian" {
		return strings.TrimSpace("Debian " + fields["VERSION_ID"])
	}
	if fields["NAME"] != "" {
		return strings.TrimSpace(fields["NAME"] + " " + fields["VERSION_ID"])
	}
	return "Linux"
}

func metrics() Metrics {
	var total, available uint64
	for _, line := range strings.Split(readProc("/proc/meminfo"), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			total, _ = strconv.ParseUint(fields[1], 10, 64)
		case "MemAvailable:":
			available, _ = strconv.ParseUint(fields[1], 10, 64)
		}
	}
	var disk syscall.Statfs_t
	_ = syscall.Statfs("/", &disk)
	first, _, _ := strings.Cut(readProc("/proc/uptime"), " ")
	uptime, _ := strconv.ParseFloat(first, 64)
	return Metrics{CPU: cpuPercent(), Memory: usedPercent(total, available), Disk: usedPercent(disk.Blocks, disk.Bfree), Uptime: int64(uptime), OS: linuxName()}
}

func elevated() bool { return os.Geteuid() == 0 }

func listUnits() ([]Unit, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "systemctl", "list-unit-files", "--type=service", "--no-legend", "--no-pager", "--plain")
	data, err := cmd.Output()
	if err != nil {
		return nil, errors.New("无法读取 systemd 服务列表")
	}
	var names []string
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[1] == "alias" || !validUnit(fields[0]) || strings.HasSuffix(fields[0], "@.service") {
			continue
		}
		names = append(names, fields[0])
	}
	states := unitStates(names)
	var result []Unit
	for _, name := range names {
		result = append(result, Unit{name, strings.TrimSuffix(name, ".service"), states[name]})
	}
	return result, nil
}

func listenerPath(pid int) string {
	path, _ := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe")
	return path
}

func unitRestrictions([]string) map[string]string { return nil }
