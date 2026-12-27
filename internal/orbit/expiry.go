package orbit

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

func validMinutes(minutes int) bool {
	return minutes == 0 || minutes == 30 || minutes == 120 || minutes == 1440
}

// Validate with validMinutes before accepting a change. Zero intentionally
// leaves existing permanent shares and older configuration files unchanged.
func deadlineFor(minutes int) int64 {
	if minutes == 0 {
		return 0
	}
	return time.Now().Add(time.Duration(minutes) * time.Minute).Unix()
}

// The persisted deadline is authoritative, including after a restart or sleep.
// No CLI work is needed until a non-permanent rule is due.
func (s *Server) startExpiry() func() {
	return watchExpiry(s.currentConfig, s.mutate)
}

func watchExpiry(read func() Config, mutate func(Action) error) func() {
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		type retry struct {
			at    time.Time
			delay time.Duration
		}
		retries := make(map[Mount]retry)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			cfg, now := read(), time.Now()
			for m := range retries {
				if !slices.Contains(cfg.Mounts, m) {
					delete(retries, m)
				}
			}
			for _, m := range cfg.Mounts {
				if m.Expires <= 0 || m.Expires > now.Unix() {
					continue
				}
				select {
				case <-stop:
					return
				default:
				}
				r := retries[m]
				if now.Before(r.at) {
					continue
				}
				idx := slices.IndexFunc(cfg.Services, func(v Service) bool { return v.Port == m.Local })
				if idx < 0 {
					continue
				}
				a := Action{Action: "expire", Service: cfg.Services[idx], Port: m.Local, DNS: m.DNS,
					ExpectedExpiry: &m.Expires, ExpiryRetry: r.delay > 0}
				if err := mutate(a); err != nil {
					delay := min(time.Minute, max(5*time.Second, r.delay*2))
					retries[m] = retry{at: time.Now().Add(delay), delay: delay}
				} else {
					delete(retries, m)
				}
			}
			select {
			case <-stop:
				return
			case <-ticker.C:
			}
		}
	}()
	return sync.OnceFunc(func() {
		close(stop)
		<-done
	})
}

// Called under writeMu. A queued expiry must not undo a renewal, manual
// removal or a replacement between reading the configuration and locking.
func (s *Server) expire(a Action, cfg *Config) (string, error) {
	return expireWith(a, cfg, s.port, tailRunner(tailCommand))
}

func expireWith(a Action, cfg *Config, managementPort int, run tailRunner) (string, error) {
	v := a.Service
	if a.Action != "expire" || a.ExpectedExpiry == nil || *a.ExpectedExpiry <= 0 ||
		*a.ExpectedExpiry > time.Now().Unix() || v.Port != a.Port || !validPort(v.Port) ||
		!validPort(v.Remote) || v.Port == managementPort || v.Remote == managementPort ||
		(v.Protocol != "http" && v.Protocol != "tcp" && v.Protocol != "https") {
		return "", nil
	}
	current := slices.IndexFunc(cfg.Services, func(s Service) bool { return s.Port == v.Port })
	if current < 0 || cfg.Services[current].Remote != v.Remote || cfg.Services[current].Protocol != v.Protocol {
		return "", nil
	}
	m := Mount{Local: v.Port, Remote: v.Remote, TCP: v.Protocol != "http", DNS: a.DNS, Expires: *a.ExpectedExpiry}
	idx := slices.IndexFunc(cfg.Mounts, func(current Mount) bool { current.Guard = 0; current.Account = ""; return current == m })
	if idx < 0 {
		return "", nil
	}
	m = cfg.Mounts[idx]
	for i, other := range cfg.Mounts {
		if i != idx && (other.Local == m.Local || other.DNS == m.DNS && other.Remote == m.Remote) {
			return "", nil
		}
	}
	label := fmt.Sprintf("临时共享到期 · %s :%d", cfg.Services[current].Name, m.Remote)
	r, err := run.read().routeAt(m.Remote, m.DNS)
	if err == nil {
		switch {
		case r.Remote == 0:
			// A prior removal may have succeeded but lost its confirmation.
			label += "（已关闭）"
		case !m.matches(r):
			// Retire stale ownership so a later reuse cannot be mistaken for
			// the old lease. Leave the replacement entirely untouched.
			cfg.Mounts = slices.Delete(cfg.Mounts, idx, idx+1)
			return label, errors.New("规则已被其他工具修改，仅清除本地关联，未关闭现有共享")
		default:
			// Re-check immediately before removal and verify the result.
			err = run.change(m.target(), m.Remote, false, m.DNS, m.TCP)
		}
	}
	if err != nil {
		if a.ExpiryRetry {
			return "", err
		}
		return label, fmt.Errorf("暂未确认关闭，将自动重试。%w", err)
	}
	cfg.Mounts = slices.Delete(cfg.Mounts, idx, idx+1)
	return label, nil
}
