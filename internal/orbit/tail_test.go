package orbit

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const (
	tailTestDNS    = "unit.example.ts.net"
	tailTestStatus = `{"BackendState":"Running","Self":{"Online":true,"DNSName":"unit.example.ts.net.","TailscaleIPs":["fd7a::1","100.64.1.2"]}}`
	tailTestHTTPS  = `{"TCP":{"443":{"HTTPS":true}},"Web":{"unit.example.ts.net:443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:8080"}}}}}`
	tailTestTCP    = `{"TCP":{"443":{"TCPForward":"127.0.0.1:8080"}}}`
)

// All tests pass a fake command runner. No daemon reads or network changes.
func fakeTail(t *testing.T, before, after, wantCommand string) tailRunner {
	t.Helper()
	written := false
	t.Cleanup(func() {
		if !written && wantCommand != "" {
			t.Errorf("missing command %q", wantCommand)
		}
	})
	return func(args ...string) ([]byte, error) {
		command := strings.Join(args, " ")
		switch command {
		case "status --json --peers=false":
			return []byte(tailTestStatus), nil
		case "serve status --json":
			if written {
				return []byte(after), nil
			}
			return []byte(before), nil
		default:
			if written || command != wantCommand {
				t.Fatalf("unexpected mutation: %s", command)
			}
			written = true
			return nil, nil
		}
	}
}

func TestTailRead(t *testing.T) {
	status := fakeTail(t, `{
		"TCP":{"443":{"HTTPS":true},"444":{"HTTPS":true},"445":{"TCPForward":"127.0.0.1:1234"}},
		"Web":{"unit.example.ts.net:443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:1234/secret"}}},
		       "unit.example.ts.net:444":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:1234"}}}},
		"Foreground":{"x":{"TCP":{"446":{"HTTP":true}}}},
		"Services":{"svc:demo":{"TCP":{"447":{"HTTPS":true}}}},
		"AllowFunnel":{"unit.example.ts.net:448":true}
	}`, "", "").read()
	if !status.Online || status.Error != "" || status.DNS != tailTestDNS || status.IP != "100.64.1.2" || len(status.Routes) != 6 {
		t.Fatalf("bad status: %+v", status)
	}
	for i, r := range status.Routes {
		if r.Remote != 443+i || r.Simple != (i == 1 || i == 2) || r.TCP != (i == 2) {
			t.Errorf("route %d: %+v", i, r)
		}
	}
	if status.Routes[0].URL != "https://"+tailTestDNS || status.Routes[1].URL != "https://"+tailTestDNS+":444" || status.Routes[2].URL != "" {
		t.Errorf("unexpected public addresses: %+v", status.Routes)
	}
	b, _ := json.Marshal(status)
	if strings.Contains(string(b), "secret") {
		t.Error("backend path leaked")
	}
}

func TestTailRejectConflict(t *testing.T) {
	for _, cfg := range []string{
		`{"TCP":{"443":{"HTTP":true}}}`,
		`{"Web":{"unit.example.ts.net:443":{}}}`,
		`{"AllowFunnel":{"unit.example.ts.net:443":true}}`,
		`{"Foreground":{"id":` + tailTestHTTPS + `}}`,
		`{"Services":{"svc:demo":` + tailTestTCP + `}}`,
		`{"TCP":{"443":{"TCPForward":"127.0.0.1:8080","TerminateTLS":"unit.example.ts.net"}}}`,
		strings.Replace(tailTestHTTPS, "8080", "8081", 1),
		strings.Replace(tailTestHTTPS, "8080", "8080/path", 1),
		strings.Replace(tailTestHTTPS, `"/":`, `"/other":{"Text":"private"},"/":`, 1),
		strings.Replace(tailTestHTTPS, `"TCP":`, `"AllowFunnel":{"unit.example.ts.net:443":true},"TCP":`, 1),
		strings.Replace(tailTestTCP, `"TCP":`, `"Foreground":{"id":`+tailTestHTTPS+`},"TCP":`, 1),
		`{"Web":{"bad":{}}}`,
		`malformed`,
	} {
		run := fakeTail(t, cfg, "", "")
		for _, tcp := range []bool{true, false} {
			for _, enable := range []bool{true, false} {
				if err := run.change(8080, 443, enable, tailTestDNS, tcp); err == nil {
					t.Errorf("accepted unsafe change to %s", cfg)
				}
			}
		}
	}
	if fakeTail(t, "{}", "", "").change(8080, 443, true, "another.example.ts.net", false) == nil {
		t.Error("allowed mutation on different node")
	}
}

func TestTailWrite(t *testing.T) {
	for _, tc := range []struct {
		tcp                bool
		cfg, flags, target string
	}{
		{false, tailTestHTTPS, "serve --bg --https=443 --set-path=/", "http://127.0.0.1:8080"},
		{true, tailTestTCP, "serve --bg --tcp=443", "tcp://127.0.0.1:8080"},
	} {
		enable := tc.flags + " " + tc.target
		disable := tc.flags + " off"
		if err := fakeTail(t, "null", tc.cfg, enable).change(8080, 443, true, tailTestDNS, tc.tcp); err != nil {
			t.Error(err)
		}
		if err := fakeTail(t, tc.cfg, "{}", disable).change(8080, 443, false, tailTestDNS, tc.tcp); err != nil {
			t.Error(err)
		}
		if fakeTail(t, "{}", "{}", enable).change(8080, 443, true, tailTestDNS, tc.tcp) == nil {
			t.Error("accepted unconfirmed addition")
		}
		if fakeTail(t, tc.cfg, tc.cfg, disable).change(8080, 443, false, tailTestDNS, tc.tcp) == nil {
			t.Error("accepted unconfirmed removal")
		}
		if fakeTail(t, tc.cfg, "", "").change(8080, 443, false, tailTestDNS, !tc.tcp) == nil {
			t.Error("removed other protocol")
		}
	}
}

func TestSnapshotMatchesRead(t *testing.T) {
	for _, cfg := range []string{tailTestHTTPS, tailTestTCP, "null", "malformed"} {
		run := fakeTail(t, cfg, "", "")
		if !reflect.DeepEqual(run.read(), run.snapshot()) {
			t.Errorf("dashboard differs from serial read for %s", cfg)
		}
	}
}
