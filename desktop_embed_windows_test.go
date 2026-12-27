//go:build orbit_native

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Windows can keep a newly scanned executable in delete-pending state.
// Retry only this test's private directory before t.TempDir's final cleanup.
func desktopInstallTemp(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Cleanup(func() {
		for limit := time.Now().Add(2 * time.Second); time.Now().Before(limit); {
			if os.RemoveAll(dir) == nil {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	})
	return dir
}

func TestDesktopEmbeddedInstall(t *testing.T) {
	dir := desktopInstallTemp(t)
	exe := filepath.Join(dir, "Orbit.exe")
	alias := filepath.Join(dir, "Orbit-Desktop.exe")
	version := filepath.Join(dir, "Orbit-Desktop-"+desktopDigest()[:24]+".exe")

	// Looking up an existing instance may not install new files. An invalid
	// release pin must fail closed even if a valid image was compiled in.
	if resolveDesktop(exe, "", false) != nil || resolveDesktop(exe, "bad-pin", true) != nil {
		t.Fatal("accepted missing or mismatched client")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("lookup or invalid pin created files")
	}
	old := []byte("older installed companion")
	if err := os.WriteFile(alias, old, 0600); err != nil {
		t.Fatal(err)
	}
	f := resolveDesktop(exe, strings.ToUpper(desktopDigest()), true)
	if f == nil {
		t.Fatal("embedded image did not install")
	}
	defer f.Close()
	if f.Name() != version {
		t.Fatal("selected the wrong version")
	}
	if err := os.Remove(version); err == nil {
		t.Fatal("client was not locked for launch")
	}
	f.Close()
	if data, err := os.ReadFile(alias); err != nil || !bytes.Equal(data, old) {
		t.Fatal("overwrote the user's other desktop client")
	}
	if data, err := os.ReadFile(version); err != nil || !bytes.Equal(data, desktopImage) {
		t.Fatal("published file does not match embedded bytes")
	}
	reused := resolveDesktop(exe, "", false)
	if reused == nil || reused.Name() != version {
		t.Fatal("read-only lookup did not find released version")
	}
	reused.Close()

	// A pre-existing file at the reserved name must be left untouched, even
	// if it appeared between the existence check and the atomic publication.
	if err := os.WriteFile(version, old, 0600); err != nil {
		t.Fatal(err)
	}
	publishDesktop(version)
	if f := resolveDesktop(exe, "", true); f != nil {
		f.Close()
		t.Fatal("executed an unverified image")
	}
	if data, err := os.ReadFile(version); err != nil || !bytes.Equal(data, old) {
		t.Fatal("replaced a conflicting version")
	}
	if err := os.WriteFile(alias, desktopImage, 0600); err != nil {
		t.Fatal(err)
	}
	match := resolveDesktop(exe, "", true)
	if match == nil || match.Name() != alias {
		t.Fatal("failed to reuse matching portable executable")
	}
	match.Close()
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
		t.Fatal("temporary file leaked")
	}
}

func TestDesktopEmbeddedConcurrentInstall(t *testing.T) {
	dir := desktopInstallTemp(t)
	exe := filepath.Join(dir, "Orbit.exe")
	start := make(chan struct{})
	var workers sync.WaitGroup
	for range 4 {
		workers.Go(func() {
			<-start
			f := resolveDesktop(exe, "", true)
			if f == nil {
				t.Error("concurrent installation did not resolve to the verified image")
				return
			}
			f.Close()
		})
	}
	close(start)
	workers.Wait()
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), "Orbit-Desktop-") {
		t.Fatal("concurrent startup created duplicate files")
	}
}

func TestDesktopEmbeddedRejectLocations(t *testing.T) {
	for _, exe := range []string{"Orbit.exe", "\\\\example.invalid\\dir\\Orbit.exe"} {
		if resolveDesktop(exe, "", true) != nil {
			t.Fatal("accepted an untrusted installation directory")
		}
	}
	root := t.TempDir()
	outside := t.TempDir()
	linked := filepath.Join(root, "redirect")
	if os.Symlink(outside, linked) == nil {
		if resolveDesktop(filepath.Join(linked, "Orbit.exe"), "", true) != nil {
			t.Fatal("accepted directory symlink")
		}
		if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
			t.Fatal("wrote through a directory symlink")
		}
	}
}
