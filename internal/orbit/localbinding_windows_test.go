package orbit

import (
	"os"
	"strings"
	"testing"
)

func TestLocalBindingProfiles(t *testing.T) {
	if localBindingUnit("orbit-local:other") || localBindingControl("orbit-local:other", "start") == nil || localBindingControl(localPanel, "exec") == nil {
		t.Fatal("unrecognized input accepted")
	}
	for name, app := range localApps {
		if localBindingPort(name) != app.port || !localBindingUnit(name) {
			t.Fatal(name)
		}
		if _, s := app.owner(nil); s != "unknown" {
			t.Fatal("missing kernel data")
		}
		if _, s := app.owner(bindingListeners{}); s != "stopped" {
			t.Fatal("stopped")
		}
		owners := bindingListeners{app.port: 100}
		if app.web != 0 {
			owners[app.web] = 200
			if _, s := app.owner(owners); s != "unknown" {
				t.Fatal("different Magpie listeners")
			}
			owners[app.web] = 100
		}
		if pid, s := app.owner(owners); s != "running" || pid != 100 {
			t.Fatal("listener not found")
		}
		owners[app.port] = 0
		if _, s := app.owner(owners); s != "unknown" {
			t.Fatal("ambiguous owner")
		}
		if app.matchesScript("Set-Location $PSScriptRoot\nStart-LocalApp 9098 other") {
			t.Fatal("unexpected script")
		}
	}
	app := localApps[localPanel]
	script := "Set-Location $PSScriptRoot\r\n$node='" + bindingNode + "'\r\n" + app.line
	if !app.matchesScript(script) || app.matchesScript(script+"\n"+app.line) || app.matchesScript(strings.ReplaceAll(script, "9098", "9097")) {
		t.Fatal("script recognition")
	}
	line := `"` + bindingNode + `" "panel.cjs"`
	if !app.matchesCommand(line, false) || app.matchesCommand(line+" --flag", false) || app.matchesCommand(strings.ReplaceAll(line, "panel", "other"), false) || app.matchesCommand(strings.ReplaceAll(line, "node.exe", "other.exe"), false) {
		t.Fatal("must identify exact executable and arguments")
	}
	if key, err := bindingMagpieKey("[InternetShortcut]\r\nURL=http://127.0.0.1:3430/?k=test-value\r\n"); err != nil || key != "test-value" {
		t.Fatal("shortcut parse")
	}
	for _, v := range []string{"URL=http://localhost", "URL=http://localhost?k=", "URL=http://localhost?k=fixture\nURL=http://localhost?k=fixture"} {
		if _, err := bindingMagpieKey(v); err == nil || strings.Contains(err.Error(), "fixture") {
			t.Fatal("invalid configuration or unsafe error")
		}
	}
}

func TestLocalBindingIsolatedProcess(t *testing.T) {
	port, p := runnerSample(t, "serve")
	app := localApp{port: port, exe: p.Executable, args: p.Args}
	if port < 10000 {
		t.Skip("test requires an ephemeral port")
	}
	if err := app.start(p.Dir, os.Environ()); err != nil {
		t.Fatal(err)
	}
	if app.start(p.Dir, os.Environ()) == nil {
		t.Fatal("double start")
	}
	// Only our test helper can match this process identity. A different
	// argument list must be rejected, despite matching both exe and port.
	wrong := app
	wrong.args = []string{"other"}
	if wrong.stop() == nil {
		t.Fatal("unrelated process stopped")
	}
	if err := app.stop(); err != nil {
		t.Fatal(err)
	}
	ports, _ := bindingPorts(app.port)
	if _, s := app.owner(ports); s != "stopped" {
		t.Fatal("fixture did not exit")
	}
}

var bindingTestNames = []string{localPaseo, localHarbor, localPanel, localMagpie}

func TestLocalBindingLiveReadOnly(t *testing.T) {
	if os.Getenv("ORBIT_LOCAL_BINDING_CHECK") != "1" {
		t.Skip("requires the local installation")
	}
	states := localBindingStates(bindingTestNames)
	ports, err := bindingPorts(0)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range bindingTestNames {
		t.Run(name, func(t *testing.T) {
			app := localApps[name]
			if states[name] != "running" {
				t.Fatal("not running")
			}
			if err := app.checkProfile(); err != nil {
				t.Fatal(err)
			}
			// Query/synchronize only. Do not request terminate access, launch an
			// application, or read Magpie's credential.
			id, err := app.verify(ports[app.port], false)
			if err != nil {
				t.Fatal(err)
			}
			id.close()
		})
	}
}

func BenchmarkLocalBindingStates(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		localBindingStates(bindingTestNames)
	}
}

func BenchmarkLocalBindingCold(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		collectBindingStates()
	}
}

func TestLocalBindingStateIsolation(t *testing.T) {
	original := localBindingStates(bindingTestNames)
	original[localPaseo] = "changed"
	single := localBindingStates([]string{localPaseo})
	if len(single) != 1 || single[localPaseo] == "changed" {
		t.Fatal("caller's result shared across reads")
	}
	invalidateBindingStates()
	if localBindingStates([]string{"orbit-local:missing"})["orbit-local:missing"] != "unknown" {
		t.Fatal("unrecognized name must not appear controllable")
	}
}
