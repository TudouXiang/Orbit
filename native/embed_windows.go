//go:build orbit_native

// Package native contains the packaged Windows desktop client.
package native

import _ "embed"

//go:embed Orbit-Desktop.exe
var DesktopImage []byte
