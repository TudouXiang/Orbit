package orbit

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
	"unicode/utf8"
)

func TestVitalsCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := readVitals(ctx); len(got) != 1 || !strings.Contains(got[0][1], "取消") {
		t.Fatalf("unexpected cancellation %+v", got)
	}
	if got := systemEvidence(ctx, "", time.Now()); len(got) != 1 || !strings.Contains(got[0], "取消") {
		t.Fatalf("unexpected cancellation %v", got)
	}
	if got := systemEvidence(context.Background(), "", time.Now().Add(time.Hour)); len(got) != 1 || !strings.Contains(got[0], "未查询") {
		t.Fatalf("future query %v", got)
	}
}

func TestVitalsCache(t *testing.T) {
	var cache vitalsCache
	var calls atomic.Int32
	started, finish := make(chan struct{}), make(chan struct{})
	read := func(ctx context.Context) [][2]string {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-finish:
		case <-ctx.Done():
		}
		return [][2]string{{"内核", "OK"}}
	}
	var group sync.WaitGroup
	for range 12 {
		group.Go(func() {
			rows := cache.get(context.Background(), read)
			if len(rows) != 1 || rows[0][1] != "OK" {
				t.Error("unexpected shared result")
			}
			rows[0][1] = "edited"
		})
	}
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if got := cache.get(ctx, read); !strings.Contains(got[0][1], "取消") {
		t.Errorf("cancellation ignored: %v", got)
	}
	close(finish)
	group.Wait()
	if got := cache.get(context.Background(), read); calls.Load() != 1 || got[0][1] != "OK" {
		t.Fatal("read was duplicated or cache data was modified")
	}
	cache.mu.Lock()
	cache.current.expires = time.Now().Add(-time.Second)
	cache.mu.Unlock()
	cache.get(context.Background(), read)
	if calls.Load() != 2 {
		t.Fatal("stale data reused")
	}
}

func TestVitalsSysfs(t *testing.T) {
	root := fstest.MapFS{}
	for name, value := range map[string]string{
		"proc/device-tree/model":                "RK3576 Test\x00",
		"proc/sys/kernel/osrelease":             "6.12.2-test\n",
		"proc/meminfo":                          "MemTotal: 8388608 kB\nMemAvailable: 3145728 kB\nSwapTotal: 0 kB\n",
		"sys/class/thermal/thermal_zone0/type":  "soc-thermal\n",
		"sys/class/thermal/thermal_zone0/temp":  "45200\n",
		"sys/class/thermal/thermal_zone1/type":  "gpu",
		"sys/class/thermal/thermal_zone1/temp":  "9999999",
		"sys/class/thermal/thermal_zone2/type":  "hdd",
		"sys/class/thermal/thermal_zone2/temp":  "51000",
		"sys/block/mmcblk0/device/type":         "MMC",
		"sys/block/mmcblk0/device/pre_eol_info": "0x01",
		"sys/block/mmcblk0/device/life_time":    "0x03 0x0a\n",
		"sys/block/mmcblk1/device/type":         "SD",
		"sys/block/mmcblk1/device/life_time":    "0x0b 0x03",
	} {
		root[name] = &fstest.MapFile{Data: []byte(value)}
	}
	rows := sysVitals(context.Background(), root)
	got := map[string]string{}
	for _, row := range rows {
		got[row[0]] = row[1]
	}
	if len(got) != 5 || got["设备型号"] != "RK3576 Test" || !strings.HasPrefix(got["系统内核"], "Linux 6.12.2-test") || got["传感器 · soc-thermal"] != "45.2 °C" || got["物理内存"] != "3.0 GiB 可用，共 8.0 GiB" || got["eMMC · mmcblk0"] != "预留块正常 · A 已用 20–30% · B 已用 90–100%" {
		t.Fatalf("unexpected hardware %+v", rows)
	}
	if emmcLife("0x00 0xFF", "garbage") != "" || !strings.Contains(emmcLife("0x0b 0x00", "0x03"), "超出预计寿命") {
		t.Fatal("incorrect interpretation of unknown or exhausted flash")
	}
	if got := sysVitals(context.Background(), fstest.MapFS{}); len(got) != 2 || got[1][1] != "无法读取" {
		t.Fatalf("missing sensors should not imply health: %v", got)
	}
}

func TestVitalsEvidenceLimits(t *testing.T) {
	var out evidenceOutput
	if n, err := out.Write(make([]byte, maxEvidenceBytes)); n != maxEvidenceBytes || err != nil {
		t.Fatal("expected exact limit to succeed")
	}
	if n, err := out.Write([]byte("extra")); n != 0 || err == nil {
		t.Fatal("oversized event accepted")
	}
	for _, msg := range []string{"Authorization: Bearer PRIVATE", "api_key=PRIVATE", "--password=PRIVATE", `{"access_token":"PRIVATE"}`, "cannot reach https://host/PRIVATE?token=PRIVATE", "cookie: PRIVATE"} {
		if strings.Contains(evidenceLine(msg), "PRIVATE") {
			t.Fatal("sensitive field leaked")
		}
	}
	got := evidenceLine(strings.Repeat("中文\n", maxEvidenceRunes))
	if !utf8.ValidString(got) || utf8.RuneCountInString(got) != maxEvidenceRunes+1 || strings.Contains(got, "\n") {
		t.Fatal("line was not bounded")
	}
	gotLines := collectEvidence(context.Background(), "", time.Now().Add(-time.Hour), func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("PRIVATE") })
	if len(gotLines) == 0 || strings.Contains(strings.Join(gotLines, ""), "PRIVATE") {
		t.Fatal("unsafe stderr handling")
	}
}

// The only native queries in this benchmark read local OS and volume
// counters. No system log or service control command is run.
func BenchmarkVitals(b *testing.B) {
	for b.Loop() {
		if len(readVitals(b.Context())) < 2 {
			b.Fatal("missing counters")
		}
	}
}
