package orbit

import (
	"os"
	"strconv"
	"strings"
)

func readNetCounters() ([]netCounter, error) {
	data, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return nil, err
	}
	var out []netCounter
	for line := range strings.SplitSeq(string(data), "\n") {
		name, values, ok := strings.Cut(line, ":")
		name = strings.TrimSpace(name)
		if !ok || name == "lo" || name == "" || strings.ContainsAny(name, "/\x00") {
			continue
		}
		f := strings.Fields(values)
		if len(f) < 9 {
			continue
		}
		rx, e := strconv.ParseUint(f[0], 10, 64)
		tx, e2 := strconv.ParseUint(f[8], 10, 64)
		if e != nil || e2 != nil {
			continue
		}
		dir := "/sys/class/net/" + name + "/"
		state, _ := os.ReadFile(dir + "operstate")
		kind := "其他"
		if strings.HasPrefix(name, "tailscale") {
			kind = "Tailscale"
		} else if _, e := os.Stat(dir + "wireless"); e == nil || strings.HasPrefix(name, "wl") {
			kind = "Wi-Fi"
		} else if _, e := os.Stat(dir + "device"); e != nil {
			kind = "虚拟"
		} else if typ, _ := os.ReadFile(dir + "type"); strings.TrimSpace(string(typ)) == "1" {
			kind = "有线"
		}
		link := strings.TrimSpace(string(state))
		up := link == "up"
		if link == "unknown" {
			flags, _ := os.ReadFile(dir + "flags")
			n, _ := strconv.ParseUint(strings.TrimSpace(string(flags)), 0, 32)
			up = n&1 != 0
		}
		out = append(out, netCounter{Name: name, Kind: kind, Up: up, RX: rx, TX: tx})
	}
	return out, nil
}
