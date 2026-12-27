package orbit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	vitalsTimeout    = 4 * time.Second
	maxEvidenceBytes = 128 << 10
	maxEvidenceLines = 12
	maxEvidenceRunes = 260
)

type vitalsSnapshot struct {
	done    chan struct{}
	rows    [][2]string
	expires time.Time
}

type vitalsCache struct {
	mu      sync.Mutex
	current *vitalsSnapshot
}

var localVitals vitalsCache

// Read on demand, never on the dashboard refresh timer. A slow OS call
// belongs to one shared, bounded request, not one goroutine per interested
// tab. Each caller can leave independently and gets its own result slice.
func readVitals(ctx context.Context) [][2]string {
	return localVitals.get(ctx, collectVitals)
}

func (c *vitalsCache) get(ctx context.Context, read func(context.Context) [][2]string) [][2]string {
	if ctx.Err() != nil {
		return [][2]string{{"硬件状态", "读取已取消"}}
	}
	c.mu.Lock()
	job := c.current
	if job == nil || !job.expires.IsZero() && time.Now().After(job.expires) {
		job = &vitalsSnapshot{done: make(chan struct{})}
		c.current = job
		go func() {
			work, stop := context.WithTimeout(context.Background(), vitalsTimeout)
			defer stop()
			rows := read(work)
			c.mu.Lock()
			if work.Err() != nil {
				job.rows = [][2]string{{"硬件状态", "读取超时"}}
				c.current = nil
			} else {
				job.rows = rows
				job.expires = time.Now().Add(10 * time.Second)
			}
			close(job.done)
			c.mu.Unlock()
		}()
	} else if !job.expires.IsZero() {
		c.mu.Unlock()
		return slices.Clone(job.rows)
	}
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, vitalsTimeout)
	defer cancel()
	select {
	case <-job.done:
		return slices.Clone(job.rows)
	case <-ctx.Done():
		return [][2]string{{"硬件状态", "读取超时或已取消"}}
	}
}

func vitalBytes(free, total uint64) string {
	if total == 0 || free > total {
		return "读取失败"
	}
	format := func(n uint64) string {
		size := float64(n)
		for _, unit := range []string{"B", "KiB", "MiB", "GiB", "TiB"} {
			if size < 1024 || unit == "TiB" {
				return fmt.Sprintf("%.1f %s", size, unit)
			}
			size /= 1024
		}
		return ""
	}
	return format(free) + " 可用，共 " + format(total)
}

type evidenceRead func(context.Context, string, ...string) ([]byte, error)

func systemEvidence(ctx context.Context, unit string, since time.Time) []string {
	ctx, cancel := context.WithTimeout(ctx, vitalsTimeout)
	defer cancel()
	now := time.Now()
	if ctx.Err() != nil {
		return []string{"日志读取已取消"}
	}
	if since.After(now) {
		return []string{"指定时间尚未到达，未查询日志"}
	}
	if before := now.Add(-24 * time.Hour); since.Before(before) {
		since = before
	}
	lines := collectEvidence(ctx, unit, since, readEvidence)
	if ctx.Err() != nil {
		return []string{"系统日志读取超时或已取消"}
	}
	if len(lines) == 0 {
		return []string{"时段内没有可见的系统错误记录"}
	}
	return lines[:min(maxEvidenceLines, len(lines))]
}

// Cap bytes while the process is running. Stdout may contain arbitrary
// application messages. Do not expose stderr, PATH lookups or shell syntax.
type evidenceOutput struct{ data bytes.Buffer }

func (b *evidenceOutput) Write(p []byte) (int, error) {
	if len(p) > maxEvidenceBytes-b.data.Len() {
		return 0, errors.New("日志超过读取上限")
	}
	return b.data.Write(p)
}
func readEvidence(ctx context.Context, exe string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, exe, args...)
	hideWindow(cmd)
	cmd.WaitDelay = 200 * time.Millisecond
	var output evidenceOutput
	cmd.Stdout = &output
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return output.data.Bytes(), nil
}

var evidenceSecret = regexp.MustCompile(`(?i)\b(?:authorization|cookie|set-cookie|x-api-key|[a-z0-9_-]*(?:password|passwd|token|secret|api[_-]?key))\b["']?\s*[:=]|\bbearer\s+|-----BEGIN .*PRIVATE KEY-----`)
var evidenceURL = regexp.MustCompile(`(?i)\b(?:https?|wss?)://[^\s]+`)

func evidenceLine(message string) string {
	message = strings.Join(strings.Fields(strings.ToValidUTF8(message, "�")), " ")
	if evidenceSecret.MatchString(message) {
		return "包含敏感参数，内容已隐藏"
	}
	message = evidenceURL.ReplaceAllString(message, "[地址已隐藏]")
	n := 0
	var line strings.Builder
	for _, r := range message {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		if n >= maxEvidenceRunes {
			line.WriteRune('…')
			break
		}
		line.WriteRune(r)
		n++
	}
	return line.String()
}
