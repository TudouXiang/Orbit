package main

import "orbit/internal/orbit"

// Keep the release linker flags stable for existing packaging scripts.
var buildVersion = "dev"
var desktopSHA256 string

func main() {
	orbit.Run(buildVersion, desktopSHA256)
}
