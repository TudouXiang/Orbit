"""Exercise the root helper without sudo, a daemon or any network access."""
from pathlib import Path
import runpy
import sys
import unittest
from unittest.mock import patch


HELPER = str(Path(__file__).with_name("serve-control"))
validate = runpy.run_path(HELPER)["validate"]


class TailscaleControlTests(unittest.TestCase):
    def test_plugin_commands(self):
        for args in (["up"], ["down"], ["set", "--exit-node=", "--exit-node-allow-lan-access=false"],
                     ["set", "--exit-node=100.64.0.2"], ["set", "--exit-node=100.127.255.254"],
                     ["set", "--exit-node=fd7a:115c:a1e0::2"]):
            self.assertTrue(validate(args), args)
        for name in ("exit-node-allow-lan-access", "accept-dns", "accept-routes", "shields-up", "advertise-exit-node"):
            for value in ("true", "false"):
                self.assertTrue(validate(["set", f"--{name}={value}"]))

    def test_reject_extra_or_privileged_flags(self):
        for args in ([], ["set"], ["up", "--reset"], ["down", "--accept-risk=all"],
                     ["set", "--ssh=true"], ["set", "--accept-dns=1"], ["set", "--exit-node="],
                     ["set", "--exit-node=", "--exit-node-allow-lan-access=true"],
                     ["set", "--exit-node=100.64.1.2", "--shields-up=false"],
                     ["set", "--accept-routes=true", "--accept-dns=true"],
                     ["set", "--advertise-routes=0.0.0.0/0"], ["logout"], ["funnel", "reset"],
                     ["debug", "prefs"], ["status", "--json"], ["serve", "status", "--json"]):
            self.assertFalse(validate(args), args)

    def test_reject_non_tailnet_addresses_and_injection(self):
        for value in ("auto:any", "router", "127.0.0.1", "100.63.255.255", "100.128.0.0",
                      "100.64.0.1/32", "100.64.0.2:9780", "100.64.0.2 --reset",
                      "100.64.0.2\n", "100.64.0.2;id", "::1", "::ffff:100.64.0.1",
                      "fd7a:115c:a1e1::1", "fd7a:115c:a1e0::2%eth0"):
            self.assertFalse(validate(["set", "--exit-node=" + value]), value)

    def test_preserve_serve_boundary(self):
        https = ["serve", "--bg", "--https=443", "--set-path=/"]
        tcp = ["serve", "--bg", "--tcp=5432"]
        magpie = ["serve", "--bg", "--https=3430", "--set-path=/"]
        self.assertTrue(validate(magpie + ["http://127.0.0.1:9780"]))
        self.assertFalse(validate(magpie + ["http://127.0.0.1:9780/extra"]))
        self.assertFalse(validate(magpie + ["http://localhost:9780"]))
        for args in (https + ["http://127.0.0.1:8080"], tcp + ["tcp://127.0.0.1:5432"],
                     https + ["off"], tcp + ["off"]):
            self.assertTrue(validate(args), args)
        for args in (https + ["http://127.0.0.1:9780"], https + ["http://192.168.1.2:80"],
                     tcp + ["tcp://127.0.0.1:9780"], ["serve", "--bg", "--tcp=9780", "off"],
                     ["serve", "--bg", "--https=9780", "--set-path=/", "off"], ["serve", "reset"]):
            self.assertFalse(validate(args), args)

    def test_fixed_executable_and_sanitized_environment(self):
        with patch("os.execve") as execute:
            with patch.object(sys, "argv", [HELPER, "up", "--reset"]), self.assertRaises(SystemExit):
                runpy.run_path(HELPER, run_name="__main__")
            execute.assert_not_called()
            with patch.object(sys, "argv", [HELPER, "set", "--accept-dns=true"]):
                runpy.run_path(HELPER, run_name="__main__")
            execute.assert_called_once_with(
                "/usr/bin/tailscale", ["/usr/bin/tailscale", "set", "--accept-dns=true"],
                {"PATH": "/usr/sbin:/usr/bin:/sbin:/bin", "HOME": "/root"})


if __name__ == "__main__":
    unittest.main()
