package orbit

import (
	"net"
	"os"
	"runtime"
	"testing"
)

func TestHostLocalListeners(t *testing.T) {
	set := localListeners{}
	set.add(Listener{Port: 8080, Process: "node"}, 1)
	set.add(Listener{Port: 8080, Process: "nginx", Unit: "nginx"}, 3)
	set.add(Listener{Port: 8080, Process: "other"}, 2)
	set.add(Listener{Port: 80, Process: "other"}, 1)
	set.add(Listener{Port: 80, Process: "other2"}, 1)
	set.add(Listener{Port: 3000}, 0)
	ls := set.list()
	if len(ls) != 2 || ls[0].Port != 80 || ls[0].Unit != "" || ls[1].Unit != "nginx" {
		t.Fatalf("%v", ls)
	}
}

func TestHostDiscoverSelf(t *testing.T) {
	socket, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	mine := socket.Addr().(*net.TCPAddr).Port
	ls, err := discover()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int]bool{}
	knownUnits := 0
	for _, l := range ls {
		if seen[l.Port] {
			t.Fatal("duplicate listener")
		}
		seen[l.Port] = true
		if l.Port == mine && l.Process == "" {
			t.Errorf("missing process name for %d", os.Getpid())
		}
		if l.Unit != "" {
			knownUnits++
		}
	}
	if !seen[mine] {
		t.Error("missing loopback listener")
	}
	t.Logf("discovered %d ports, %d have a service", len(ls), knownUnits)
}

func TestHostReadOnly(t *testing.T) {
	for _, name := range []string{"", "bad/name", "name\x00", "-h"} {
		if validUnit(name) {
			t.Errorf("allowed %q", name)
		}
	}
	if !validUnit("nginx.service") {
		t.Fatal("rejected valid service")
	}
	if controlUnit("nginx.service", "invalid") == nil {
		t.Fatal("allowed unknown action")
	}
	known := "dbus.service"
	if runtime.GOOS == "windows" {
		known = "EventLog"
	}
	states := unitStates([]string{known, "orbit.test.missing-service_97231"})
	if states["orbit.test.missing-service_97231"] != "unknown" {
		t.Errorf("missing service returned %v", states)
	}
	t.Logf("known service state: %q", states[known])
	m := metrics()
	if m.OS == "" || m.Uptime < 0 || m.CPU < 0 || m.CPU > 100 || m.Disk < 0 || m.Disk > 100 || m.Memory <= 0 || m.Memory > 100 {
		t.Errorf("invalid metrics: %v", m)
	}
	t.Logf("%+v", m)
}
