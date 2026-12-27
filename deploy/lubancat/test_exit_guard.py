"""Offline checks for the exit supervisor. Never invoke systemctl, nft or ip."""
import importlib.util
import json
import os
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import Mock, call, patch


spec = importlib.util.spec_from_file_location("exit_guard", Path(__file__).parent / "exit" / "exit.py")
guard = importlib.util.module_from_spec(spec)
spec.loader.exec_module(guard)


class GuardTests(unittest.TestCase):
    def replace(self, obj, name, **kwargs):
        stub = patch.object(obj, name, **kwargs)
        self.addCleanup(stub.stop)
        return stub.start()

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.runtime = self.replace(guard, "RUNTIME", new=Path(tmp.name))
        self.cmd = self.replace(guard, "cmd", return_value="")
        self.connect = self.replace(guard.socket, "create_connection")
        self.opener = self.replace(guard.urllib.request, "build_opener")
        self.open = self.opener.return_value.open
        self.response = self.open.return_value.__enter__.return_value
        self.response.read.return_value = b'{"running":true,"port":17890}'

    def test_socks_handshake_required(self):
        # Windows Python may omit this Linux receive flag.
        self.replace(guard.socket, "MSG_WAITALL", new=256, create=True)
        sock = self.connect.return_value.__enter__.return_value
        sock.recv.side_effect = [b"\x05\x00", b"\x05\xff", b"\x05", TimeoutError()]
        self.assertEqual(guard.smart_port(), 17890)
        self.assertEqual(self.opener.call_args.args[0].proxies, {})
        self.open.assert_called_once_with("http://127.0.0.1:17930/desktop-status", timeout=1)
        self.connect.assert_called_once_with(("127.0.0.1", 17890), timeout=1)
        sock.sendall.assert_called_once_with(b"\x05\x01\x00")
        for _ in range(3):
            self.assertIsNone(guard.smart_port())

    def test_unavailable_or_invalid_status_never_dials(self):
        values = [None, [], {"running": False, "port": 17890}, {"running": 1, "port": 17890}]
        values += [{"running": True, "port": port}
                   for port in (None, "17890", 1023, 17930, 17933, 65536)]
        for status in values:
            with self.subTest(status=status):
                self.response.read.return_value = json.dumps(status).encode()
                self.assertIsNone(guard.smart_port())
        self.response.read.return_value = b"{"
        self.assertIsNone(guard.smart_port())
        self.open.side_effect = TimeoutError()
        self.assertIsNone(guard.smart_port())
        self.connect.assert_not_called()

    def test_relay_must_accept_authenticated_device_on_dedicated_loopback(self):
        self.replace(guard.socket, "MSG_WAITALL", new=256, create=True)
        sock = self.connect.return_value.__enter__.return_value
        peers = guard.RelayPeers()
        sock.recv.side_effect = [b"\x05\x02", b"\x01\x00"]
        self.assertTrue(guard.relay_ready(17777, peers))
        self.connect.assert_called_once_with(("127.0.0.2", 17777), timeout=1)
        self.assertEqual(sock.sendall.call_args_list, [
            call(b"\x05\x01\x02"),
            call(b"\x01\x20" + peers.tokens[()].encode() + b"\x40" + peers.secret.encode()),
        ])
        for replies in ([b"\x05\x00"], [b"\x05\xff"], [b"\x05\x02", b"\x01\x01"],
                        [b"\x05\x02", TimeoutError()], [b""]):
            sock.recv.side_effect = replies
            self.assertFalse(guard.relay_ready(17777, peers))

    def test_relay_must_listen_on_both_loopbacks_for_tcp_and_udp(self):
        rows = [f"{proto} LISTEN 0 5 {addr}:17933 *:*"
                for proto in ("udp", "tcp") for addr in ("127.0.0.1", "[::1]")]
        self.cmd.return_value = "\n".join(rows)
        self.assertTrue(guard.listeners_ready())
        for bad in (rows[:-1], rows + ["tcp LISTEN 0 5 0.0.0.0:17933 *:*"]):
            self.cmd.return_value = "\n".join(bad)
            self.assertFalse(guard.listeners_ready())

    def test_preflight_rejects_foreign_resources_before_any_change(self):
        cases = [
            (("nft", "-j", "list", "tables"),
             {"nftables": [{"table": {"family": "inet", "name": "orbit_exit"}}]}),
            (("ip", "-j", "-4", "rule", "show"), [{"priority": 5190}]),
            (("ip", "-j", "-6", "rule", "show"), [{"table": "17933"}]),
            (("ip", "-j", "-6", "route", "show", "table", "all"), [{"table": 17933}]),
        ]
        for conflict, result in cases:
            with self.subTest(conflict=conflict):
                def read_only(*args):
                    self.assertEqual(args[1], "-j")
                    if args == conflict:
                        return json.dumps(result)
                    return '{"nftables":[]}' if args[0] == "nft" else "[]"

                self.cmd.side_effect = read_only
                with self.assertRaises(RuntimeError):
                    guard.acquire()
                self.assertEqual(list(self.runtime.iterdir()), [])

    def test_partial_start_cleanup_only_removes_acquired_resources(self):
        self.replace(guard, "preflight")
        self.cmd.side_effect = ["", "", OSError("second family busy")]
        with self.assertRaises(OSError):
            guard.acquire()
        self.cmd.reset_mock(side_effect=True)
        guard.release()
        guard.release()
        self.assertEqual(self.cmd.call_args_list, [
            call("ip", "-4", "rule", "del", *guard.RULE, check=False),
            call("ip", "-4", "route", "del", *guard.ROUTE, check=False),
        ])

    def test_dual_stack_source_rules_preserve_destination_guards_and_hide_names(self):
        self.cmd.return_value = json.dumps({
            "Self": {"HostName": "server", "TailscaleIPs": ["100.64.0.4"]},
            "Peer": {
                "key1": {"HostName": "  手机\n\u202e\ufffd:evil #  ",
                         "TailscaleIPs": ["FD7A:115C:A1E0::1", "100.64.0.1", "100.64.0.1"]},
                "key2": {"DNSName": "laptop.my-tailnet.ts.net.",
                         "TailscaleIPs": ["100.64.0.2"]},
            },
        })
        peers = guard.RelayPeers()
        self.assertTrue(peers.refresh())
        self.cmd.assert_called_once_with("tailscale", "status", "--json", timeout=2)
        data = json.loads((self.runtime / "peers.json").read_text(encoding="utf-8"))
        self.assertRegex(data["secret"], "^[0-9a-f]{64}$")
        self.assertCountEqual(data["devices"].values(), ["手机:evil #", "laptop", ""])
        config = peers.config(17891)
        self.assertIn('password: "' + data["secret"] + '"', config)
        self.assertIn("server: 127.0.0.2", config)
        self.assertIn("port: 17891", config)
        self.assertNotIn("__", config)
        for ident in data["devices"]:
            self.assertRegex(ident, "^[0-9a-f]{32}$")
            self.assertEqual(config.count('username: "' + ident + '"'), 1)
        self.assertIn('username: "' + peers.tokens[()] + '"', config.split("  - <<:")[0])
        for forbidden in ("evil", "laptop", "key1", "100.64.0.4"):
            self.assertNotIn(forbidden, config)
        self.assertEqual(config.count("SRC-IP-CIDR,"), 3)
        self.assertIn("SRC-IP-CIDR,100.64.0.1/32,Peer-001", config)
        self.assertIn("SRC-IP-CIDR,fd7a:115c:a1e0::1/128,Peer-001", config)
        self.assertIn("SRC-IP-CIDR,100.64.0.2/32,Peer-002", config)
        self.assertLess(config.index("fe80::/10,REJECT"), config.index("SRC-IP-CIDR"))
        self.assertTrue(config.strip().endswith("- MATCH,SmartClash"))

    def test_ambiguous_or_invalid_addresses_fall_through_to_unknown(self):
        self.cmd.return_value = json.dumps({"Peer": {
            "a": {"HostName": "a", "TailscaleIPs": ["100.90.0.1", "fd7a:115c:a1e0::2%eth0"]},
            "b": {"HostName": "b", "TailscaleIPs": ["100.90.0.1", "::1", "192.168.0.1",
                                                    "100.90.0.2/32", "1.2.3.4\n  - MATCH,x", 8]},
            "c": None,
            "d": {"HostName": "x" * 200, "TailscaleIPs": ["100.90.0.3"]},
        }})
        self.assertEqual(guard.read_peers(), {("100.90.0.3/32",): "x" * 128})

    def test_missing_status_always_has_authenticated_unknown_source(self):
        for response in ["", "null", '{"Peer": []}', FileNotFoundError(),
                         subprocess.TimeoutExpired("tailscale", 2)]:
            self.cmd.side_effect = [response]
            peers = guard.RelayPeers()
            self.assertFalse(peers.refresh())
            data = json.loads((self.runtime / "peers.json").read_text())
            self.assertEqual(data["devices"], {peers.tokens[()]: ""})
            self.assertIn('username: "' + peers.tokens[()] + '"', peers.config(17891))
            self.assertNotIn("SRC-IP-CIDR", peers.config(17891))

    def test_only_address_changes_reload_the_relay(self):
        a = {"HostName": "alpha", "Online": False, "TailscaleIPs": ["100.65.0.1", "fd7a:115c:a1e0::1"]}
        b = {"HostName": "beta", "TailscaleIPs": ["100.65.0.2"]}
        peers = guard.RelayPeers()
        self.cmd.return_value = json.dumps({"Peer": {"a": a, "b": b}})
        self.assertTrue(peers.refresh())
        config = peers.config(17891)
        target = self.runtime / "peers.json"
        first = target.read_bytes()
        self.assertFalse(peers.refresh())
        self.assertEqual(self.cmd.call_count, 1)
        a.update(Online=True, RxBytes=1234)
        a["TailscaleIPs"].reverse()
        self.cmd.return_value = json.dumps({"Peer": {"b": b, "a": a}})
        with patch.object(guard, "publish") as publish:
            self.assertFalse(peers.refresh(force=True))
            publish.assert_not_called()
        self.assertEqual(target.read_bytes(), first)
        a["HostName"] = "renamed"
        self.cmd.return_value = json.dumps({"Peer": {"b": b, "reassigned": a}})
        self.assertFalse(peers.refresh(force=True))
        self.assertEqual(peers.config(17891), config)
        self.assertIn("renamed", target.read_text())
        self.assertNotIn("alpha", target.read_text())
        self.cmd.return_value = "{"
        self.assertFalse(peers.refresh(force=True))
        self.assertEqual(peers.config(17891), config)
        self.assertEqual(set(json.loads(target.read_bytes())["devices"].values()), {""})
        self.cmd.return_value = json.dumps({"Peer": {"b": b}})
        self.assertTrue(peers.refresh(force=True))
        self.assertNotIn("100.65.0.1/32", peers.config(17891))
        self.assertEqual(set(json.loads(target.read_bytes())["devices"].values()), {"", "beta"})

    def test_credentials_published_atomically_with_restricted_access(self):
        peers = guard.RelayPeers()
        peers.refresh()
        self.replace(guard, "listeners_ready", return_value=True)
        self.replace(guard.STOP, "wait", return_value=False)
        self.cmd.return_value = "active"
        guard.start_relay(17891, peers)
        target = self.runtime / "peers.json"
        config = self.runtime / "relay.yaml"
        self.assertEqual(config.read_text(), peers.config(17891))
        self.assertNotIn(peers.secret, str(self.cmd.mock_calls))
        if os.name == "posix":
            self.assertEqual(target.stat().st_mode & 0o777, 0o640)
            self.assertEqual(config.stat().st_mode & 0o777, 0o600)
        original = target.read_bytes()
        with patch.object(guard.os, "replace", side_effect=OSError("busy")):
            with self.assertRaises(OSError):
                guard.publish("peers.json", "stale", 0o640)
        self.assertEqual(target.read_bytes(), original)
        self.assertCountEqual(self.runtime.iterdir(), [target, config])

    def test_service_uses_credentials_directory_supported_by_systemd_249(self):
        unit = (guard.HERE / "orbit-exit-relay.service").read_text()
        self.assertIn("LoadCredential=relay.yaml:/run/orbit-exit/relay.yaml", unit)
        self.assertIn("-f ${CREDENTIALS_DIRECTORY}/relay.yaml", unit)
        self.assertNotIn("%d/", unit)
        self.assertIn("DynamicUser=yes", unit)
        supervisor = (guard.HERE / "orbit-exit.service").read_text()
        self.assertIn("Group=orbit", supervisor)
        self.assertIn("RuntimeDirectoryMode=0750", supervisor)
        drop_in = (guard.HERE / "exit-relay.conf").read_text()
        self.assertIn("Environment=SMARTCLASH_EXIT_RELAY=1", drop_in)

    def test_missing_runtime_map_can_be_republished_after_failed_handshake(self):
        peers = guard.RelayPeers()
        peers.refresh()
        target = self.runtime / "peers.json"
        initial = target.read_bytes()
        target.unlink()
        self.assertFalse(peers.refresh(force=True))
        self.assertEqual(target.read_bytes(), initial)

    def test_pause_before_changing_ports_or_stopping_then_resume(self):
        ports = [None, 17890, 17890, 17892, 17892, None, 17892, 17892]
        stop = self.replace(guard, "STOP")
        stop.is_set.side_effect = lambda: stop.wait.call_count >= len(ports)
        self.replace(guard.signal, "signal")
        self.replace(guard, "acquire")
        self.replace(guard, "smart_port", side_effect=ports)
        self.replace(guard, "relay_ready", side_effect=[True, True, True, False, True, True])
        self.replace(guard, "listeners_ready", return_value=True)
        peers = self.replace(guard, "RelayPeers").return_value
        peers.refresh.side_effect = [True, False, False, True, False, True]
        actions = Mock()
        actions.attach_mock(self.cmd, "cmd")
        actions.attach_mock(self.replace(guard, "start_relay"), "start")
        with patch("builtins.print"):
            guard.supervise()
        grant = call.cmd("nft", "-f", "-", text=guard.LEASE)
        pause = call.cmd("nft", "flush", "set", "inet", "orbit_exit", "ingress")
        self.assertEqual(actions.mock_calls, [
            call.start(17890, peers), grant, grant,
            pause, call.start(17892, peers), grant,
            pause, call.cmd("systemctl", "stop", guard.SERVICE),
            call.start(17892, peers), grant,
            pause, call.start(17892, peers), grant,
        ])


if __name__ == "__main__":
    unittest.main()
