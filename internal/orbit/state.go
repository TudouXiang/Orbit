package orbit

import (
	"encoding/json"
	"os"
	"runtime"
	"slices"
	"sync"
	"time"
)

func unitsJSON() ([]byte, error) {
	units, err := listUnits()
	if err != nil {
		return nil, err
	}
	return json.Marshal(units)
}

func (s *Server) stateJSON() ([]byte, error) {
	cfg := s.currentConfig()
	var units []string
	for _, v := range cfg.Services {
		if v.Unit != "" {
			units = append(units, v.Unit)
		}
	}
	var wg sync.WaitGroup
	var tail Tail
	var states map[string]string
	var unitLocks map[string]string
	var canPrompt []string
	var stats Metrics
	wg.Go(func() { tail = readTailSnapshot() })
	wg.Go(func() {
		states = unitStates(units)
		unitLocks = unitRestrictions(units)
		for k := range unitLocks {
			if promptUnitSupported(k) {
				canPrompt = append(canPrompt, k)
			}
		}
	})
	wg.Go(func() { stats = metrics() })
	host, _ := os.Hostname()
	listeners, err := discover()
	var warning string
	if err != nil {
		warning = err.Error()
	}
	wg.Wait()
	s.health.observe(stats)
	programs := map[int]ProcessStatus{}
	for _, svc := range cfg.Services {
		if svc.Managed != "" {
			snapshot := s.processes.Status(svc.Port)
			snapshot.ToolID = managedToolID(cfg.Programs[svc.Managed])
			snapshot.Template = snapshot.ToolID != ""
			if snapshot.Template && !s.hub.pluginEnabled(snapshot.ToolID) {
				snapshot.ToolID = ""
			}
			programs[svc.Port] = snapshot
		}
	}
	if hidden := s.views.hidden(); len(hidden) > 0 {
		listeners = slices.DeleteFunc(listeners, func(l Listener) bool { return hidden[l.Port] })
	}
	cfg.Programs = nil
	cfg.Mounts = slices.Clone(cfg.Mounts)
	for i, m := range cfg.Mounts {
		cfg.Mounts[i].Account = ""
		if m.Guard == 0 {
			continue
		}
		if _, ok := s.activeBridges.Load(m.Guard); !ok {
			warning = "仅本人转发入口异常，请立即核对 Serve 目标端口并关闭失效规则"
			continue
		}
		listeners = slices.DeleteFunc(listeners, func(l Listener) bool { return l.Port == m.Guard })
		for j, r := range tail.Routes {
			if m.DNS == tail.DNS && m.matches(r) {
				tail.Routes[j].Local = m.Local
			}
		}
	}
	access := loadTailAccess(s.file)
	magpieWeb := !cfg.Gateway && access.MagpieWeb && s.ownerDNS(access) != ""
	if cfg.Gateway || magpieWeb {
		s.markGateways(&tail, access)
	}
	return json.Marshal(map[string]any{
		"magpie":    magpieAvailable(),
		"magpieWeb": magpieWeb,
		"desktop":   s.desktopInfo(), "processes": programs, "pairedByLogin": s.loginEnabled(),
		"collectedAt": time.Now(),
		"config":      cfg, "host": host, "platform": runtime.GOOS, "metrics": stats,
		"canPrompt": canPrompt, "unitLocks": unitLocks, "ports": listeners, "warning": warning, "states": states, "tail": tail,
	})
}
