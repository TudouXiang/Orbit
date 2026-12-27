package orbit

import "testing"

func TestHostLinuxCgroups(t *testing.T) {
	cases := map[string]string{
		"0::/system.slice/nginx.service":                                            "nginx.service",
		"0::/system.slice/system-node.slice/node@1.service/worker":                  "node@1.service",
		"1:name=systemd:/system.slice/smbd.service":                                 "smbd.service",
		"0::/user.slice/user-1000.slice/user@1000.service/app.slice/worker.service": "",
		"0::/machine.slice/container.scope/system.slice/nginx.service":              "",
		"0::/system.slice/docker-012345.scope":                                      "",
	}
	for input, want := range cases {
		if actual := systemUnit(input); actual != want {
			t.Errorf("%q => %q, want %q", input, actual, want)
		}
	}
	for _, name := range []string{"*.service", "--user", "app.service;echo", "../test", "bad service"} {
		if validUnit(name) {
			t.Errorf("allowed %q", name)
		}
	}
}

func TestHostLinuxStates(t *testing.T) {
	states := map[string]string{"nginx": "unknown", "sshd.service": "unknown", "missing": "unknown"}
	data := "Id=nginx.service\nLoadState=loaded\nActiveState=active\n\n" +
		"Id=ssh.service\nNames=ssh.service sshd.service\nLoadState=loaded\nActiveState=inactive\n\n" +
		"Id=missing.service\nLoadState=not-found\nActiveState=inactive\n"
	parseUnitStates(states, data)
	if states["nginx"] != "running" || states["sshd.service"] != "stopped" || states["missing"] != "unknown" {
		t.Errorf("got %v", states)
	}
}
