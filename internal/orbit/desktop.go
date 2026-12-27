package orbit

import "sync"

// The Win32 worker owns the native handles. Web requests see only its status.
type desktopState struct {
	mu              sync.RWMutex
	enabled         bool
	hotkey, problem string
}

func (s *Server) desktopInfo() map[string]any {
	d := &s.desktop
	d.mu.RLock()
	defer d.mu.RUnlock()
	return map[string]any{"enabled": d.enabled, "hotkey": d.hotkey, "error": d.problem}
}

func (s *Server) setDesktopStatus(enabled bool, hotkey, problem string) {
	d := &s.desktop
	d.mu.Lock()
	d.enabled, d.hotkey, d.problem = enabled, hotkey, problem
	d.mu.Unlock()
	s.states.invalidate()
}
