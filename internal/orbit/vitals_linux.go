package orbit

import (
	"context"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func collectVitals(ctx context.Context) [][2]string {
	rows := sysVitals(ctx, os.DirFS("/"))
	disk := "无法读取"
	var stat syscall.Statfs_t
	if ctx.Err() == nil && syscall.Statfs("/", &stat) == nil && stat.Bsize > 0 {
		disk = vitalBytes(stat.Bavail*uint64(stat.Bsize), stat.Blocks*uint64(stat.Bsize))
		if stat.Flags&1 != 0 {
			disk += " · 只读"
		}
	}
	return append(rows, [2]string{"根分区", disk})
}

func collectEvidence(ctx context.Context, unit string, since time.Time, run evidenceRead) []string {
	var all []string
	from := "--since=@" + strconv.FormatInt(since.Unix(), 10)
	// Restrict each query to errors from this boot. Unit arguments are
	// validated as concrete service names, never journalctl globs or options.
	get := func(label, selector string) {
		data, err := run(ctx, "/usr/bin/journalctl", "--no-pager", "--quiet", "--boot", "--priority=err", "--output=short-iso", "--reverse", "--lines=6", from, selector)
		if err != nil {
			all = append(all, label+"日志不可用，请检查 journalctl 和读取权限")
			return
		}
		count := 0
		for _, s := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if count >= 6 {
				break
			}
			if s == "" || strings.HasPrefix(s, "-- ") {
				continue
			}
			all = append(all, evidenceLine(label+" · "+s))
			count++
		}
	}
	if unit != "" {
		if validUnit(unit) {
			get("服务", "--unit="+withSuffix(unit))
		} else {
			all = append(all, "服务名无效，已跳过服务日志")
		}
	}
	if ctx.Err() == nil {
		get("内核", "--dmesg")
	}
	return all
}
