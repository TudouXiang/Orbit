package orbit

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"path"
	"runtime"
	"strconv"
	"strings"
)

// Parse the kernel's exported attributes only. Never open a raw block
// device, power it up to read SMART, or infer health from free space.
func sysVitals(ctx context.Context, root fs.FS) [][2]string {
	read := func(name string) string {
		if ctx.Err() != nil {
			return ""
		}
		f, err := root.Open(name)
		if err != nil {
			return ""
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, 4096))
		if err != nil {
			return ""
		}
		return strings.TrimSpace(strings.TrimRight(string(data), "\x00"))
	}
	var rows [][2]string
	if model := read("proc/device-tree/model"); model != "" {
		rows = append(rows, [2]string{"设备型号", model})
	}
	version := read("proc/sys/kernel/osrelease")
	if version == "" {
		version = "版本不可用"
	}
	rows = append(rows, [2]string{"系统内核", "Linux " + version + " · " + runtime.GOARCH})
	memory := map[string]uint64{}
	for _, line := range strings.Split(read("proc/meminfo"), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[2] != "kB" {
			continue
		}
		if k, err := strconv.ParseUint(fields[1], 10, 54); err == nil {
			memory[fields[0]] = k << 10
		}
	}
	mem := "无法读取"
	if available, ok := memory["MemAvailable:"]; ok {
		mem = vitalBytes(available, memory["MemTotal:"])
	}
	rows = append(rows, [2]string{"物理内存", mem})
	if total := memory["SwapTotal:"]; total > 0 {
		if free, ok := memory["SwapFree:"]; ok {
			rows = append(rows, [2]string{"交换空间", vitalBytes(free, total)})
		}
	}

	sensors, _ := fs.Glob(root, "sys/class/thermal/thermal_zone*")
	seen := map[string]bool{}
	for _, zone := range sensors[:min(len(sensors), 32)] {
		label := strings.ToLower(read(zone + "/type"))
		if seen[label] || len(seen) >= 4 || len(label) > 48 {
			continue
		}
		if !(strings.Contains(label, "cpu") || strings.Contains(label, "soc") || strings.Contains(label, "gpu") || label == "x86_pkg_temp" || label == "acpitz") {
			continue
		}
		n, err := strconv.Atoi(read(zone + "/temp"))
		if err != nil || n < -55000 || n > 160000 {
			continue
		}
		seen[label] = true
		rows = append(rows, [2]string{"传感器 · " + label, fmt.Sprintf("%.1f °C", float64(n)/1000)})
	}
	disks, _ := fs.Glob(root, "sys/block/mmcblk*")
	for _, disk := range disks[:min(len(disks), 32)] {
		name := path.Base(disk)
		if _, err := strconv.ParseUint(strings.TrimPrefix(name, "mmcblk"), 10, 16); err != nil || read(disk+"/device/type") != "MMC" {
			continue
		}
		details := emmcLife(read(disk+"/device/life_time"), read(disk+"/device/pre_eol_info"))
		if details != "" {
			rows = append(rows, [2]string{"eMMC · " + name, details})
		}
	}
	return rows
}

func emmcLife(lifetime, preEOL string) string {
	var details []string
	if n, err := strconv.ParseUint(preEOL, 0, 8); err == nil && n >= 1 && n <= 3 {
		details = append(details, []string{"", "预留块正常", "预留块预警", "预留块紧张"}[n])
	}
	for i, field := range strings.Fields(lifetime) {
		if i > 1 {
			break
		}
		n, err := strconv.ParseUint(field, 0, 8)
		if err != nil || n == 0 || n > 11 {
			continue
		}
		label := "AB"[i : i+1]
		if n == 11 {
			details = append(details, label+" 超出预计寿命")
		} else {
			details = append(details, fmt.Sprintf("%s 已用 %d–%d%%", label, (n-1)*10, n*10))
		}
	}
	return strings.Join(details, " · ")
}
