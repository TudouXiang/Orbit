package orbit

import "errors"

func promptUnitSupported(name string) bool { return false }
func promptUnit(name, action string) error { return errors.New("仅 Windows 支持单次授权") }
