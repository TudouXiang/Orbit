package orbit

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestExpiryDurations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		if !validMinutes(0) || deadlineFor(0) != 0 {
			t.Fatal("permanent share should not expire")
		}
		for _, n := range []int{30, 120, 1440} {
			if !validMinutes(n) || deadlineFor(n) != time.Now().Unix()+int64(n)*60 {
				t.Errorf("incorrect duration %d", n)
			}
		}
		for _, n := range []int{-1, 1, 60, 1500, 99999999} {
			if validMinutes(n) {
				t.Errorf("unsupported duration %d", n)
			}
		}
	})
}

func expiringFixture(protocol string) (Config, Action) {
	v := Service{Name: "fixture", Port: 8080, Protocol: protocol, Remote: 443}
	m := Mount{Local: v.Port, Remote: v.Remote, DNS: tailTestDNS, TCP: protocol != "http", Expires: time.Now().Unix() - 1}
	return Config{Services: []Service{v}, Mounts: []Mount{m}},
		Action{Action: "expire", Service: v, Port: m.Local, DNS: m.DNS, ExpectedExpiry: &m.Expires}
}

func TestExpiryRemovesOnlyVerifiedRule(t *testing.T) {
	for _, tc := range []struct{ protocol, before, command string }{
		{"http", tailTestHTTPS, "serve --bg --https=443 --set-path=/ off"},
		{"https", tailTestTCP, "serve --bg --tcp=443 off"},
		{"tcp", tailTestTCP, "serve --bg --tcp=443 off"},
		{"http", "{}", ""},
	} {
		cfg, a := expiringFixture(tc.protocol)
		preserve := Mount{Local: 3001, Remote: 444, DNS: tailTestDNS}
		cfg.Mounts = append(cfg.Mounts, preserve)
		msg, err := expireWith(a, &cfg, 9780, fakeTail(t, tc.before, "{}", tc.command))
		if err != nil || msg == "" || !slices.Equal(cfg.Mounts, []Mount{preserve}) {
			t.Errorf("%s: %q, %v, %+v", tc.protocol, msg, err, cfg.Mounts)
		}
	}
}

func TestExpirySkipsStaleActions(t *testing.T) {
	for _, update := range []func(*Config, *Action){
		func(c *Config, a *Action) { c.Mounts = nil },
		func(c *Config, a *Action) { c.Services = nil },
		func(c *Config, a *Action) { c.Mounts[0].Expires = 0 },
		func(c *Config, a *Action) { c.Mounts[0].Expires++ },
		func(c *Config, a *Action) { c.Mounts[0].TCP = true },
		func(c *Config, a *Action) { c.Mounts[0].DNS = "replacement.ts.net" },
		func(c *Config, a *Action) { c.Mounts[0].Remote++ },
		func(c *Config, a *Action) { c.Mounts = append(c.Mounts, c.Mounts[0]) },
		func(c *Config, a *Action) { c.Services[0].Protocol = "https" },
		func(c *Config, a *Action) { a.ExpectedExpiry = nil },
		func(c *Config, a *Action) {
			c.Mounts[0].Expires += 60
			a.ExpectedExpiry = &c.Mounts[0].Expires
		},
	} {
		cfg, a := expiringFixture("http")
		update(&cfg, &a)
		before := slices.Clone(cfg.Mounts)
		msg, err := expireWith(a, &cfg, 9780, func(args ...string) ([]byte, error) {
			t.Fatalf("unexpected Tailscale command: %v", args)
			return nil, nil
		})
		if msg != "" || err != nil || !slices.Equal(before, cfg.Mounts) {
			t.Errorf("expiry of stale action: %s %v", msg, err)
		}
	}
}

func TestExpiryNeverModifiesReplacement(t *testing.T) {
	for _, replacement := range []string{
		tailTestTCP,
		strings.Replace(tailTestHTTPS, "8080", "3000", 1),
		strings.Replace(tailTestHTTPS, "8080", "8080/private", 1),
		strings.Replace(tailTestHTTPS, `"/":`, `"/other":{"Text":"private"},"/":`, 1),
		strings.Replace(tailTestHTTPS, `"TCP":`, `"AllowFunnel":{"unit.example.ts.net:443":true},"TCP":`, 1),
		`{"Foreground":{"other":` + tailTestHTTPS + `}}`,
	} {
		cfg, a := expiringFixture("http")
		msg, err := expireWith(a, &cfg, 9780, fakeTail(t, replacement, "", ""))
		if msg == "" || err == nil || len(cfg.Mounts) != 0 {
			t.Errorf("expected stale ownership to be retired with a warning: %s %v", msg, err)
		}
	}
}

func TestExpiryRetriesWithoutFlooding(t *testing.T) {
	for _, run := range []tailRunner{
		func(args ...string) ([]byte, error) { return nil, errors.New("offline") },
		func(args ...string) ([]byte, error) {
			if args[0] != "status" {
				t.Fatalf("unexpected command %v", args)
			}
			return []byte(`{"BackendState":"Stopped"}`), nil
		},
		fakeTail(t, "malformed", "", ""),
	} {
		cfg, a := expiringFixture("http")
		for _, retry := range []bool{false, true, true} {
			a.ExpiryRetry = retry
			msg, err := expireWith(a, &cfg, 9780, run)
			if err == nil || (msg == "") != retry || len(cfg.Mounts) != 1 {
				t.Errorf("retry=%v: %q %v", retry, msg, err)
			}
		}
	}
}

func TestExpiryWatchRestartRenewalAndBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg, _ := expiringFixture("http")
		start := time.Now()
		cfg.Services = append(cfg.Services, Service{Port: 8081}, Service{Port: 8082})
		cfg.Mounts = append(cfg.Mounts, Mount{Local: 8081}, Mount{Local: 8082, Expires: start.Unix() + 3})
		var attempts []int
		stop := watchExpiry(func() Config {
			// Simulate a renewal to a permanent share before the old deadline.
			if time.Since(start) >= time.Second {
				cfg.Mounts[2].Expires = 0
			}
			return cfg
		}, func(a Action) error {
			if a.Port != 8080 || a.Action != "expire" || a.ExpiryRetry != (len(attempts) > 0) {
				t.Errorf("unexpected action %+v", a)
			}
			attempts = append(attempts, int(time.Since(start).Seconds()))
			return errors.New("offline")
		})
		defer stop()
		time.Sleep(137 * time.Second)
		stop()
		time.Sleep(2 * time.Minute)
		want := []int{0, 5, 15, 35, 75, 135}
		if !slices.Equal(attempts, want) {
			t.Errorf("retry times %v, expected %v", attempts, want)
		}
	})
}
