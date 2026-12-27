package orbit

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	magpieSampleOld = "sample-only_1234"
	magpieSampleNew = "Changed.12345~_sample"
)

func sampleMagpieShortcut(key string) string {
	return "\ufeff[InternetShortcut]\r\nURL=http://127.0.0.1:3430/?k=" + key + "\r\nIconIndex=0\r\n"
}

func tempMagpieShortcut(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "Magpie.url")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	// On Windows a file can already be absent from ReadDir but still keep
	// its parent directory delete-pending. Remove only the expected file,
	// then wait for the directory to become removable. Leaked temporary
	// files still fail this check, before TempDir's recursive cleanup runs.
	t.Cleanup(func() {
		deadline := time.Now().Add(2 * time.Second)
		for {
			err := os.Remove(path)
			if err == nil || errors.Is(err, os.ErrNotExist) {
				err = os.Remove(dir)
				if err == nil {
					return
				}
			}
			if time.Now().After(deadline) {
				t.Errorf("shortcut fixture or temporary file left behind: %v", err)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	return path
}

func TestMagpieShortcutValidation(t *testing.T) {
	for _, key := range []string{magpieSampleOld, magpieSampleNew, strings.Repeat("z", 4096)} {
		for _, data := range []string{sampleMagpieShortcut(key), "[InternetShortcut]\n" + magpieShortcutURL + key} {
			got, start, err := parseMagpieShortcut(data)
			if err != nil || got != key || !strings.HasPrefix(data[start:], key) {
				t.Fatal("failed to parse local shortcut")
			}
			if launched, err := bindingMagpieKey(data); err != nil || launched != got {
				t.Fatal("launcher and settings disagree")
			}
		}
	}
	valid := sampleMagpieShortcut(magpieSampleOld)
	for _, data := range []string{
		"", valid + valid, valid + "url=irrelevant", valid + "\x00",
		strings.Replace(valid, "127.0.0.1", "127.0.0.1@example.com", 1),
		strings.Replace(valid, "3430", "3425", 1),
		strings.Replace(valid, "?k=", "?k=first&k=", 1),
		strings.Replace(valid, "URL=", " URL=", 1),
		sampleMagpieShortcut(""), sampleMagpieShortcut(strings.Repeat("a", 15)),
		sampleMagpieShortcut(strings.Repeat("a", 4097)),
		sampleMagpieShortcut(magpieSampleOld + "&admin=1"),
		sampleMagpieShortcut(magpieSampleOld + " "),
		sampleMagpieShortcut(magpieSampleOld + "中"),
	} {
		if key, _, err := parseMagpieShortcut(data); key != "" || err == nil || strings.Contains(err.Error(), magpieSampleOld) {
			t.Fatal("accepted a malformed shortcut or exposed key")
		}
	}
}

func TestMagpieKeyTransaction(t *testing.T) {
	before := sampleMagpieShortcut(magpieSampleOld)
	after := sampleMagpieShortcut(magpieSampleNew)
	for _, tc := range []struct {
		name, key, initial, failureState, actions, final string
		failRecovery, concurrentEdit, wantErr            bool
	}{
		{"stopped", magpieSampleNew, "stopped", "", "", after, false, false, false},
		{"running", magpieSampleNew, "running", "", "restart", after, false, false, false},
		{"unchanged", magpieSampleOld, "running", "", "", before, false, false, false},
		{"invalid", magpieSampleNew + "\n", "running", "", "", before, false, false, true},
		{"ambiguous", magpieSampleNew, "unknown", "", "", before, false, false, true},
		{"stop failed", magpieSampleNew, "running", "running", "restart", before, false, false, true},
		{"restart failed", magpieSampleNew, "running", "stopped", "restart,start", before, false, false, true},
		{"recovery failed", magpieSampleNew, "running", "stopped", "restart,start", before, true, false, true},
		{"port conflict", magpieSampleNew, "running", "unknown", "restart", before, false, false, true},
		{"external edit", magpieSampleNew, "running", "stopped", "restart", "changed externally", false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := tempMagpieShortcut(t, before)
			check := func(want string) {
				t.Helper()
				if data, err := readMagpieShortcut(path); err != nil || data != want {
					t.Fatal("unexpected shortcut contents")
				}
			}
			state := tc.initial
			var actions []string
			err := updateMagpieShortcut(path, tc.key, func() string { return state }, func(action string) error {
				actions = append(actions, action)
				switch action {
				case "restart":
					check(after)
					if tc.concurrentEdit {
						if err := os.WriteFile(path, []byte(tc.final), 0600); err != nil {
							t.Fatal(err)
						}
					}
					if tc.failureState != "" {
						state = tc.failureState
						return errors.New("synthetic failure " + magpieSampleNew)
					}
				case "start":
					check(before)
					if tc.failRecovery {
						return errors.New("synthetic failure " + magpieSampleOld)
					}
				default:
					t.Fatal("unexpected process operation")
				}
				return nil
			})
			if (err != nil) != tc.wantErr || strings.Join(actions, ",") != tc.actions {
				t.Fatal("unexpected process lifecycle or result")
			}
			if err != nil && (strings.Contains(err.Error(), magpieSampleOld) || strings.Contains(err.Error(), magpieSampleNew)) {
				t.Fatal("error exposes sample key")
			}
			check(tc.final)
		})
	}
}

func TestMagpieShortcutConcurrentChange(t *testing.T) {
	path := tempMagpieShortcut(t, "newer file")
	if replaceMagpieShortcut(path, sampleMagpieShortcut(magpieSampleOld), sampleMagpieShortcut(magpieSampleNew)) == nil {
		t.Fatal("replaced a changed shortcut")
	}
	if got, err := readMagpieShortcut(path); err != nil || got != "newer file" {
		t.Fatal("external edits lost")
	}
}

func TestMagpieHarborManualProfile(t *testing.T) {
	harbor := localApps[localHarbor]
	header := "Set-Location $PSScriptRoot\r\n$node='" + bindingNode + "'\r\n"
	comment := "# " + harbor.line
	if !harbor.matchesScript(header+comment) || !harbor.matchesScript(header+harbor.line) ||
		harbor.matchesScript(header+comment+"\r\n"+harbor.line) ||
		harbor.matchesScript(header+comment+" extra") || harbor.matchesScript(header) {
		t.Fatal("manual Harbor profile should accept exactly one matching launch declaration")
	}
	panel := localApps[localPanel]
	if panel.matchesScript(header + "# " + panel.line) {
		t.Fatal("commented launch must be restricted to Harbor")
	}
}
