package orbit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Persist an expired share, reload it in another Server, and verify the full
// worker -> mutate -> CLI -> save path. The test PATH contains only this fake.
func TestExpiryRestoresPersistedDeadline(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("WORK", dir)
	cli := `#!/bin/sh
case "$*" in
  "status --json --peers=false") echo '` + tailTestStatus + `' ;;
  "serve status --json")
    if [ -f "$WORK/removals" ]; then echo '{}'; else echo '` + tailTestHTTPS + `'; fi ;;
  "serve --bg --https=443 --set-path=/ off") echo "$*" >> "$WORK/removals" ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "tailscale"), []byte(cli), 0700); err != nil {
		t.Fatal(err)
	}
	cfg, _ := expiringFixture("http")
	file := filepath.Join(dir, "services.json")
	prior := Server{port: 9780, file: file}
	if err := prior.save(cfg); err != nil {
		t.Fatal(err)
	}
	reloaded := Server{port: 9780, file: file}
	if err := reloaded.load(); err != nil {
		t.Fatal(err)
	}
	stop := reloaded.startExpiry()
	defer stop()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if len(reloaded.currentConfig().Events) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	stop()
	final := Server{port: 9780, file: file}
	if err := final.load(); err != nil {
		t.Fatal(err)
	}
	saved := final.currentConfig()
	if len(saved.Mounts) != 0 || len(saved.Services) != 1 || len(saved.Events) != 1 || saved.Events[0].Error != "" {
		t.Fatalf("unexpected configuration after expiry: %+v", saved)
	}
	data, err := os.ReadFile(filepath.Join(dir, "removals"))
	if err != nil || strings.Count(string(data), "\n") != 1 {
		t.Fatalf("expected one removal, got %q, %v", data, err)
	}
}
