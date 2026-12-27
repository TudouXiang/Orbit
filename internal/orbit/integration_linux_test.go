package orbit

import (
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// Stub both CLI tools in a private PATH. No machine services or tailnet
// settings are modified, even when this test is run as root.
func TestIsolatedControls(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("WORK", dir)
	save := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	save("systemctl", `#!/bin/sh
[ "$1" = "--no-ask-password" ] && [ "$3" = "--" ] && [ "$4" = "orbit-fixture.service" ] || exit 2
echo "$2" > "$WORK/unit"
`)
	save("tailscale", `#!/bin/sh
case "$1 $2" in
 "status --json") echo '{"BackendState":"Running","Self":{"Online":true,"DNSName":"test.ts.net.","UserID":23},"User":{"23":{"LoginName":"user@example.test"}}}';;
 "serve status")
  if [ -s "$WORK/tail" ]; then read -r x < "$WORK/tail"; echo "$x"; else echo '{}'; fi;;
 "serve --bg")
  [ "$3" = "--https=8443" ] && [ "$4" = "--set-path=/" ] || exit 1
  if [ "$5" = "off" ]; then echo '{}' > "$WORK/tail"
  else printf '{"TCP":{"8443":{"HTTPS":true}},"Web":{"test.ts.net:8443":{"Handlers":{"/":{"Proxy":"%s"}}}}}\n' "$5" > "$WORK/tail"; fi;;
 *) exit 2;;
esac
`)
	ls, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ls.Close()
	go http.Serve(ls, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "test.ts.net:8443" {
			http.Error(w, "Invalid Host header", 403)
			return
		}
		io.WriteString(w, "example app")
	}))
	p := ls.Addr().(*net.TCPAddr).Port
	v := Service{Name: "Fixture", Icon: "globe", Port: p, Protocol: "http", Unit: "orbit-fixture", Remote: 8443}
	app := Server{port: 9780, file: filepath.Join(dir, "orbit.json"), config: Config{Services: []Service{v}}}
	for _, cmd := range []string{"start", "restart", "stop", "mount", "unmount"} {
		err := app.mutate(Action{Action: cmd, Service: v, Port: p, DNS: "test.ts.net"})
		if err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
		switch cmd {
		case "mount":
			if len(app.config.Mounts) != 1 {
				t.Fatal("missing mount")
			}
		case "unmount":
			if len(app.config.Mounts) != 0 {
				t.Fatal("unmount failed")
			}
		default:
			data, _ := os.ReadFile(filepath.Join(dir, "unit"))
			if string(data) != cmd+"\n" {
				t.Fatalf("missing service action %s", cmd)
			}
		}
	}

	defer app.closeBridges()
	action := func(cmd string, private bool) {
		if err := app.mutate(Action{Action: cmd, SelfOnly: private, Service: v, Port: p, DNS: "test.ts.net"}); err != nil {
			t.Fatal(cmd, err)
		}
	}
	action("mount", false)
	action("repair", false)
	m := app.currentConfig().Mounts[0]
	if m.Guard == 0 || !m.matches(readTail().Routes[0]) || m.Account != accountID("user@example.test") {
		t.Fatal("guard configuration mismatch")
	}
	app.closeBridges()
	app.restoreBridges()
	for _, identity := range []string{"user@example.test", ""} {
		req, _ := http.NewRequest("GET", "http://"+serveLoopback(m.Guard)+"/", nil)
		req.Host = m.authority()
		if identity != "" {
			req.Header.Set("Tailscale-User-Login", identity)
		}
		res, e := http.DefaultClient.Do(req)
		if e != nil {
			t.Fatal(e)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if identity == "" && res.StatusCode != 403 || identity != "" && string(body) != "example app" {
			t.Fatal("restored proxy", res.StatusCode)
		}
	}
	action("unmount", false)
	action("mount", true)
	if app.currentConfig().Mounts[0].Guard == 0 {
		t.Fatal("direct proxy selected instead of isolated listener")
	}
	app.stopSharing()
	if len(app.guards) > 0 || len(readTail().Routes) > 0 {
		t.Fatal("leaked guarded proxy")
	}
}
