package orbit

import "errors"

func localBindingStates(names []string) map[string]string {
	out := make(map[string]string, len(names))
	for _, name := range names {
		out[name] = "unknown"
	}
	return out
}

func localBindingControl(unit, action string) error {
	return errors.New("这项本机启动配置仅适用于 Windows")
}
