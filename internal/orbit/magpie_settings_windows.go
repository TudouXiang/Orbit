package orbit

import "os"

func magpieAvailable() bool {
	f, err := os.Lstat(magpieShortcutPath)
	return err == nil && f.Mode().IsRegular()
}
func magpieConfigured() bool {
	_, err := magpieWebKey()
	return err == nil
}
