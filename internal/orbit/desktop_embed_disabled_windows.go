//go:build !orbit_native

package orbit

import "os"

// Standalone Go builds retain the Win32 fallback. A separate companion
// requires a link-time hash outside non-elevated development builds.
func resolveDesktop(exe, pin string, _ bool) *os.File {
	if pin == "" && (buildVersion != "dev" || elevated()) {
		return nil
	}
	return desktopSibling(exe, pin)
}
