package orbit

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestUpdateManifest(t *testing.T) {
	dir := fixtureDir(t)
	file := releaseArtifact()
	if runtime.GOOS == "linux" && os.Geteuid() != 0 {
		if trustedPath(dir, true) == nil {
			t.Fatal("accepted a user-writable Linux staging directory")
		}
		return
	}
	hash := strings.Repeat("0a", 32)
	for _, tc := range []struct {
		body string
		ok   bool
	}{
		{"", false}, {hash + "  not-orbit", false}, {"123 " + file, false}, {hash + "  " + file + "\n" + hash + " *" + file, false},
		{hash + "  other\n" + hash + " *" + file + "\r\n", true},
	} {
		if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(tc.body), 0600); err != nil {
			t.Fatal(err)
		}
		got, err := readManifest(dir, file)
		if (err == nil) != tc.ok || tc.ok && got != hash {
			t.Fatal(tc, got, err)
		}
	}
}

func TestUpdatePermissionAndScope(t *testing.T) {
	s, _ := watchEnv(t)
	h := s.handler()
	for _, tc := range []struct {
		verb, body string
		operator   bool
		want       int
	}{
		{"GET", "", false, 403},
		{"POST", `{"op":"install","confirm":true}`, false, 403},
		{"POST", `{"op":"install","path":"custom","confirm":true}`, true, 400},
		{"POST", `{"op":"install","confirm":false}`, true, 400},
		{"POST", `{"op":"remove","confirm":true}`, true, 400},
		{"POST", `{"op":"rollback","sha256":"bad","confirm":true}`, true, 400},
		{"POST", `{"op":"install","sha256":"` + strings.Repeat("ad", 32) + `","confirm":true}`, true, 400},
		{"GET", "", true, 200},
	} {
		req := httptest.NewRequest(tc.verb, "http://127.0.0.1:9780/api/update", strings.NewReader(tc.body))
		req.Header.Set("X-Orbit", "1")
		if tc.operator {
			req.Header.Set("X-Orbit-Key", s.operator)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatal(tc, rec.Code, rec.Body)
		}
	}
	if s.updatePending.Load() {
		t.Fatal("left instance locked")
	}
}

func TestUpdateNoProcessTakeover(t *testing.T) {
	s, svcs := watchEnv(t)
	port := svcs[0].Port
	s.processes.entries = map[int]*managedProcess{port: {status: ProcessStatus{State: "running"}}}
	if _, err := s.pauseForRelease(); err == nil || s.processes.closed {
		t.Fatal("allowed loss of manually started process")
	}
	s.processes.entries[port].status.State = "stopped"
	s.config.Services[0].Managed = "paused"
	s.config.Programs = map[string]Program{"paused": {WithOrbit: true}}
	skip, err := s.pauseForRelease()
	if err != nil || !skip["paused"] || !s.processes.closed {
		t.Fatal("manual stop not preserved")
	}
	s.resumeAfterRelease()
	if s.processes.closed {
		t.Fatal("failed to restore launch controls")
	}
}

// The updater verifies the module and executable paths. Build the real root
// command as a fixture without launching it, then simulate the readiness checks.
func TestUpdateSwitchAndRollback(t *testing.T) {
	if runtime.GOOS == "linux" && os.Geteuid() != 0 {
		t.Skip("production updater requires root-owned Linux packages")
	}
	exe := filepath.Join(fixtureDir(t), "fixture.exe")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", exe, "../..")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build update fixture: %v\n%s", err, out)
	}
	buf, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(fixtureDir(t), "Orbit.exe")
	l := releaseLayout{live, filepath.Join(filepath.Dir(live), "updates"), releaseArtifact()}
	incoming := filepath.Join(l.root, "incoming")
	if err = os.MkdirAll(incoming, 0755); err != nil {
		t.Fatal(err)
	}
	packageFile := filepath.Join(incoming, l.artifact)
	write := func(name string, b []byte) string {
		t.Helper()
		if err := os.WriteFile(name, b, 0755); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:])
	}
	a := write(live, buf)
	b := write(packageFile, append(buf, 0))
	write(filepath.Join(incoming, "SHA256SUMS"), fmt.Appendf(nil, "%s  %s\n", b, l.artifact))
	if got, e := l.inspect("install"); e != nil || got != b {
		t.Fatal(got, e)
	}
	n := 0
	fail := false
	driver := releaseDriver{stop: func() error { n++; return nil }, start: func() error {
		n++
		if fail {
			fail = false
			return errors.New("probe failed")
		}
		return nil
	}}
	op := updateCommand{"install", b, true}
	// TOCTOU between inspection and the actual copy must not trigger a stop.
	write(packageFile, buf)
	if e := l.apply(op, driver); e == nil || n != 0 {
		t.Fatal("changed package accepted", e)
	}
	write(packageFile, append(buf, 0))
	if err = l.apply(op, driver); err != nil || n != 2 {
		t.Fatal(err, n)
	}
	if got, e := l.inspect("rollback"); got != a || e != nil {
		t.Fatal("no backup", e, got)
	}
	fail = true
	op = updateCommand{"rollback", a, true}
	if err = l.apply(op, driver); !errors.Is(err, restoredRelease) || n != 6 {
		t.Fatal("automatic rollback", err, n)
	}
	if got, e := l.inspect("rollback"); got != a || e != nil {
		t.Fatal("lost previous release on failure", e)
	}
	if err = l.apply(op, driver); err != nil || n != 8 {
		t.Fatal("explicit rollback", err, n)
	}
	if got, e := l.inspect("rollback"); got != b || e != nil {
		t.Fatal("no switch-back", e)
	}
}
