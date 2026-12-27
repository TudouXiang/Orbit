//go:build orbit_native

package orbit

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"

	"orbit/native"
)

var desktopDigest = sync.OnceValue(func() string {
	return fmt.Sprintf("%x", sha256.Sum256(native.DesktopImage))
})

// Prefer a matching portable client, then the private version for this
// build. Older clients remain untouched so older servers can still run.
func resolveDesktop(exe, pin string, install bool) *os.File {
	if len(native.DesktopImage) == 0 || len(native.DesktopImage) > maxUpdateBytes {
		return nil
	}
	digest := desktopDigest()
	if pin != "" && !strings.EqualFold(pin, digest) {
		return nil
	}
	dir := desktopDirectory(exe)
	if dir == "" {
		return nil
	}
	if f := checkedDesktop(filepath.Join(dir, "Orbit-Desktop.exe"), digest); f != nil {
		return f
	}

	// A short version suffix keeps installation paths manageable. Always
	// verify the entire SHA-256 before executing, regardless of the name.
	target := filepath.Join(dir, "Orbit-Desktop-"+digest[:24]+".exe")
	if install {
		if _, err := os.Lstat(target); os.IsNotExist(err) {
			publishDesktop(target)
		}
	}
	return checkedDesktop(target, digest)
}

// MoveFileW on the same volume publishes only a complete file and never
// replaces an existing destination. Concurrent starters can race to publish;
// every caller independently opens and verifies the winning file.
func publishDesktop(target string) {
	stage, err := os.CreateTemp(filepath.Dir(target), ".orbit-desktop-*.tmp")
	if err != nil {
		return
	}
	_, err = stage.Write(native.DesktopImage)
	if err == nil {
		err = stage.Sync()
	}
	if closeErr := stage.Close(); err != nil || closeErr != nil ||
		syscall.MoveFile(trayString(stage.Name()), trayString(target)) != nil {
		_ = os.Remove(stage.Name())
	}
}
