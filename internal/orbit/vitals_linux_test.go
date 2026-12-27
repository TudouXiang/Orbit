package orbit

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestVitalsJournal(t *testing.T) {
	var queries [][]string
	run := func(ctx context.Context, exe string, args ...string) ([]byte, error) {
		if exe != "/usr/bin/journalctl" || !slices.Contains(args, "--no-pager") || !slices.Contains(args, "--priority=err") || !slices.Contains(args, "--lines=6") {
			t.Fatalf("incorrect arguments: %q", args)
		}
		queries = append(queries, args)
		return []byte(strings.Repeat("demo: failed\n", 8)), nil
	}
	got := collectEvidence(context.Background(), "demo@work", time.Now(), run)
	if len(got) != 12 || len(queries) != 2 || !slices.Contains(queries[0], "--unit=demo@work.service") || !slices.Contains(queries[1], "--dmesg") {
		t.Fatalf("unexpected logs: %q", got)
	}
	queries = nil
	collectEvidence(context.Background(), "--unit=*", time.Now(), run)
	if len(queries) != 1 || !slices.Contains(queries[0], "--dmesg") {
		t.Fatal("invalid unit passed to journalctl")
	}
}
