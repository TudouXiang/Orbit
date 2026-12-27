package orbit

import (
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

type Listener struct {
	PID     int    `json:"pid,omitempty"`
	Port    int    `json:"port"`
	Process string `json:"process"`
	Unit    string `json:"unit"`
}

type Metrics struct {
	CPU    float64 `json:"cpu"`
	Memory float64 `json:"memory"`
	Disk   float64 `json:"disk"`
	Uptime int64   `json:"uptime"`
	OS     string  `json:"os"`
}

// The same process often listens on both IPv4 and IPv6. Prefer the socket
// that would actually receive a connection to 127.0.0.1.
type localListeners map[int]struct {
	Listener
	priority int
}

func (set localListeners) add(l Listener, priority int) {
	if priority <= 0 || l.Port < 1 || l.Port > 65535 {
		return
	}
	old := set[l.Port]
	if old.priority > priority {
		return
	}
	if old.priority == priority && old.Listener != l {
		// A shared port is not proof that one unit controls the listener.
		l.Unit = ""
		if old.PID != l.PID {
			l.PID = 0
		}
		if old.Process != l.Process {
			l.Process = ""
		}
	}
	old.Listener, old.priority = l, priority
	set[l.Port] = old
}

func (set localListeners) list() []Listener {
	result := make([]Listener, 0, len(set))
	for _, item := range set {
		result = append(result, item.Listener)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Port < result[j].Port })
	return result
}

func validUnit(name string) bool {
	if strings.HasPrefix(name, "orbit-local:") {
		return localBindingUnit(name)
	}
	return validSystemUnit(name)
}

func unitStates(names []string) map[string]string {
	var native, local []string
	for _, name := range names {
		if localBindingUnit(name) {
			local = append(local, name)
		} else {
			native = append(native, name)
		}
	}
	states := systemUnitStates(native)
	if len(local) > 0 {
		for k, v := range localBindingStates(local) {
			states[k] = v
		}
	}
	return states
}

func controlUnit(name, action string) error {
	if !validUnit(name) {
		return errors.New("服务标识无效")
	}
	switch action {
	case "start", "stop", "restart":
		if localBindingUnit(name) {
			return localBindingControl(name, action)
		}
		return runUnit(name, action)
	}
	return errors.New("不支持的服务操作")
}

func usedPercent(total, available uint64) float64 {
	if total == 0 || available >= total {
		return 0
	}
	return 100 * float64(total-available) / float64(total)
}

var cpuSample struct {
	sync.Mutex
	total, idle uint64
	last        float64
}

func cpuPercent() float64 {
	cpuSample.Lock()
	defer cpuSample.Unlock()
	t, i := cpuTimes()
	if cpuSample.total == 0 {
		cpuSample.total, cpuSample.idle = t, i
		time.Sleep(120 * time.Millisecond)
		t, i = cpuTimes()
	}
	if t > cpuSample.total && i >= cpuSample.idle {
		cpuSample.last = usedPercent(t-cpuSample.total, i-cpuSample.idle)
		cpuSample.total, cpuSample.idle = t, i
	}
	return cpuSample.last
}

type Unit struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	State string `json:"state"`
}
