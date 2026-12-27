package orbit

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	phoneHost  = "unit.example.ts.net:10443"
	phoneToken = "isolated-test-only-mobile-token"
	phoneWeb   = `{"TCP":{"10443":{"HTTPS":true}},"Web":{"unit.example.ts.net:10443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:9798"}}}}}`
	phoneOn    = "serve --bg --https=10443 --set-path=/ http://127.0.0.1:9798"
	phoneOff   = "serve --bg --https=10443 --set-path=/ off"
)

type phoneCLI struct {
	status, rules string
	commands      []string
	failReadback  bool
	probes, reads int
}

func (cli *phoneCLI) run(args ...string) ([]byte, error) {
	cmd := strings.Join(args, " ")
	switch cmd {
	case "status --json --peers=false":
		cli.reads++
		return []byte(cli.status), nil
	case "serve status --json":
		cli.reads++
		if cli.failReadback && len(cli.commands) > 0 {
			return nil, errors.New("mock readback timeout")
		}
		return []byte(cli.rules), nil
	case phoneOn:
		cli.rules = phoneWeb
	case phoneOff:
		cli.rules = "{}"
	default:
		panic("unexpected Serve command: " + cmd)
	}
	cli.commands = append(cli.commands, cmd)
	return nil, nil
}

func phoneFixture(t testing.TB) (*fleetManager, *phoneCLI) {
	f := fleetFixture(t)
	cli := &phoneCLI{status: tailTestStatus, rules: "{}"}
	f.tail = cli.run
	f.probePortal = func(tail Tail, r Route) ProbeResult {
		cli.probes++
		if !tail.Online || tail.DNS != tailTestDNS || tail.IP != "100.64.1.2" || r.Local != 9798 || r.Remote != 10443 || r.TCP || !r.Simple {
			t.Fatal("wrong HTTPS probe target")
		}
		return ProbeResult{State: "auth", Code: 403}
	}
	f.portal = &http.Server{} // readiness stub, no real listener or network
	f.data.Mobile = &fleetMobile{fleetPortal: fleetPortal{phoneHost, "demo@example.org"}, Digest: fleetDigest(phoneToken)}
	return f, cli
}

func phoneAction(f *fleetManager, op string) (fleetServeStatus, error) {
	return f.manageServe(fleetServeAction{ID: f.data.Mobile.revision(), Op: op, Confirm: true})
}

func TestFleetServeScopedLifecycle(t *testing.T) {
	f, cli := phoneFixture(t)
	id := f.data.Mobile.revision()
	request := fmt.Sprintf(`{"op":"open","id":%q,"confirm":true}`, id)
	if w := fleetCall(f, "POST", "/serve", request, ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	w := httptest.NewRecorder()
	f.route(w, httptest.NewRequest("POST", "/api/fleet/serve", strings.NewReader(request)), "mobile:test")
	if w.Code != 403 {
		t.Fatal("phone altered Serve", w.Code)
	}
	for _, req := range []string{strings.Replace(request, id, "stale", 1), strings.Replace(request, "true", "false", 1), strings.Replace(request, "open", "reset", 1)} {
		if w := fleetCall(f, "POST", "/serve", req, f.server.operator); w.Code != 400 {
			t.Fatal(w.Code)
		}
	}
	if cli.reads != 0 || len(cli.commands) != 0 {
		t.Fatal("unauthorized CLI call")
	}
	if w := fleetCall(f, "POST", "/serve", request, f.server.operator); w.Code != 200 || !strings.Contains(w.Body.String(), "HTTPS") || !strings.Contains(w.Body.String(), "owned") {
		t.Fatal(w.Code, w.Body.String())
	}
	if !f.data.Mobile.Owned || len(cli.commands) != 1 || cli.commands[0] != phoneOn || cli.probes != 1 {
		t.Fatal("open or verify failed")
	}
	if _, err := phoneAction(f, "open"); err == nil {
		t.Fatal("opened twice")
	}
	disable := fmt.Sprintf(`{"disable":true,"portalID":%q}`, id)
	if w := fleetCall(f, "POST", "/mobile", disable, f.server.operator); w.Code != 400 || f.data.Mobile == nil || f.portal == nil {
		t.Fatal("released live gateway", w.Code)
	}
	f.data = fleetData{}
	if err := f.load(); err != nil || !f.data.Mobile.Owned || f.data.Mobile.revision() != id {
		t.Fatal("missing persisted ownership", err)
	}
	if s, err := phoneAction(f, "verify"); err != nil || s.State != "owned" || cli.probes != 2 {
		t.Fatal(s, err)
	}
	if s, err := phoneAction(f, "close"); err != nil || !s.CanDisable || f.data.Mobile.Owned || len(cli.commands) != 2 || cli.commands[1] != phoneOff {
		t.Fatal(s, err)
	}
	if w := fleetCall(f, "POST", "/mobile", strings.Replace(disable, id, "old", 1), f.server.operator); w.Code != 400 {
		t.Fatal("stale disable")
	}
	if w := fleetCall(f, "POST", "/mobile", disable, f.server.operator); w.Code != 200 || f.data.Mobile != nil || f.portal != nil {
		t.Fatal("disable failed", w.Code)
	}
}

func TestFleetServeExternalRules(t *testing.T) {
	for name, rules := range map[string]string{
		"manual":        phoneWeb,
		"otherTarget":   strings.Replace(phoneWeb, ":9798", ":8081", 1),
		"extraPath":     strings.Replace(phoneWeb, `"/":`, `"/nested":{"Text":"admin"},"/":`, 1),
		"funnel":        strings.Replace(phoneWeb, `"TCP":`, `"AllowFunnel":{"unit.example.ts.net:10443":true},"TCP":`, 1),
		"otherHost":     strings.Replace(phoneWeb, "unit.example", "other.example", 1),
		"nested":        `{"Foreground":{"x":` + phoneWeb + `}}`,
		"service":       `{"Services":{"svc:site":` + phoneWeb + `}}`,
		"otherPort":     strings.ReplaceAll(phoneWeb, "10443", "10999"),
		"subpath":       strings.Replace(phoneWeb, `"/":`, `"/only":`, 1),
		"tcp":           `{"TCP":{"10999":{"TCPForward":"127.0.0.1:9798"}}}`,
		"wrongProtocol": strings.Replace(phoneWeb, "HTTPS", "HTTP", 1),
		"malformed":     `{"TCP":`,
	} {
		t.Run(name, func(t *testing.T) {
			f, cli := phoneFixture(t)
			cli.rules = rules
			f.data.Mobile.Owned = name != "manual"
			if _, err := phoneAction(f, "open"); err == nil {
				t.Fatal("opened over existing rule")
			}
			if _, err := phoneAction(f, "close"); err == nil {
				t.Fatal("removed external rule")
			}
			if name != "otherTarget" {
				if _, err := f.configure("mobile", fleetSettings{Disable: true, PortalID: f.data.Mobile.revision()}); err == nil {
					t.Fatal("released referenced listener")
				}
			}
			if len(cli.commands) > 0 || cli.probes != 0 {
				t.Fatal("external side effect")
			}
		})
	}
}

func TestFleetServeMissingOwnershipAndRevocation(t *testing.T) {
	f, cli := phoneFixture(t)
	f.portal = nil
	if _, err := phoneAction(f, "open"); err == nil {
		t.Fatal("opened without listener")
	}
	f.portal = &http.Server{}
	cli.status = strings.Replace(tailTestStatus, "unit.example", "changed.example", 1)
	if _, err := phoneAction(f, "open"); err == nil {
		t.Fatal("opened at wrong host")
	}
	cli.status = tailTestStatus
	f.server.config.Mounts = []Mount{{Remote: 10443, Local: 8080, DNS: tailTestDNS}}
	if _, err := phoneAction(f, "open"); err == nil {
		t.Fatal("conflict with saved mount")
	}
	f.server.config.Mounts = nil
	cli.failReadback = true
	if _, err := phoneAction(f, "open"); err == nil || f.data.Mobile.Owned {
		t.Fatal("unconfirmed ownership")
	}
	cli.failReadback = false
	if s, err := phoneAction(f, "status"); err != nil || s.State != "manual" {
		t.Fatal(s, err)
	}
	if _, err := phoneAction(f, "close"); err == nil {
		t.Fatal("took ownership of uncertain rule")
	}
	cli.status = "{}"
	req := httptest.NewRequest("GET", "https://"+phoneHost+"/api/fleet", nil)
	req.RemoteAddr = "127.0.0.1:3333"
	for k, v := range map[string]string{"Authorization": "Bearer " + phoneToken, "X-Orbit": "1", "X-Forwarded-Proto": "https", "X-Forwarded-Host": phoneHost, "Tailscale-User-Login": "demo@example.org"} {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	f.serveMobile(w, req)
	if w.Code != 200 || strings.Contains(w.Body.String(), f.data.Mobile.revision()) {
		t.Fatal("phone authorization or response scope")
	}
	if _, err := phoneAction(f, "revoke"); err != nil || !f.data.Mobile.Revoked {
		t.Fatal("offline revoke failed", err)
	}
	w = httptest.NewRecorder()
	f.serveMobile(w, req)
	if w.Code != 403 {
		t.Fatal("revoked credential accepted")
	}
	if len(cli.commands) != 1 || cli.probes != 0 {
		t.Fatal("unexpected side effect")
	}
}

func TestFleetServeRuleChangedSincePreview(t *testing.T) {
	f, cli := phoneFixture(t)
	if status, err := phoneAction(f, "status"); err != nil || status.State != "free" {
		t.Fatal(status, err)
	}
	// A different operator created a rule between preview and acceptance.
	cli.rules = phoneWeb
	if _, err := phoneAction(f, "open"); err == nil || len(cli.commands) != 0 {
		t.Fatal("overwrote late external rule")
	}
	cli.rules = "{}"
	if _, err := phoneAction(f, "open"); err != nil {
		t.Fatal(err)
	}
	cli.rules = strings.Replace(phoneWeb, ":9798", ":8111", 1)
	if _, err := phoneAction(f, "close"); err == nil || len(cli.commands) != 1 {
		t.Fatal("closed modified route")
	}
	if status, err := phoneAction(f, "status"); err != nil || status.State != "blocked" || f.data.Mobile.Owned {
		t.Fatal("kept stale ownership", status, err)
	}
	cli.rules = phoneWeb
	if _, err := phoneAction(f, "close"); err == nil || len(cli.commands) != 1 {
		t.Fatal("adopted re-created manual rule")
	}
}

func BenchmarkFleetServe(b *testing.B) {
	for _, op := range []string{"verify", "open", "close"} {
		b.Run(op, func(b *testing.B) {
			f, cli := phoneFixture(b)
			var reads int
			b.ReportAllocs()
			for b.Loop() {
				f.data.Mobile.Owned = op != "open"
				cli.rules = phoneWeb
				if op == "open" {
					cli.rules = "{}"
				}
				cli.commands = nil
				if _, err := phoneAction(f, op); err != nil {
					b.Fatal(err)
				}
				reads += cli.reads
				cli.reads = 0
			}
			b.ReportMetric(float64(reads)/float64(b.N), "cli-reads/op")
		})
	}
}
