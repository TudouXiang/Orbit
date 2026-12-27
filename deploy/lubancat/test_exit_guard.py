"""Offline checks for the exit supervisor. Never invoke systemctl, nft or ip."""
import importlib.util
import json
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

    def test_pause_before_changing_ports_or_stopping_then_resume(self):
        ports = [None, 17890, 17890, 17891, None, None, 17891]
        stop = self.replace(guard, "STOP")
        stop.is_set.side_effect = lambda: stop.wait.call_count >= len(ports)
        self.replace(guard.signal, "signal")
        self.replace(guard, "acquire")
        self.replace(guard, "smart_port", side_effect=ports)
        self.replace(guard, "listeners_ready", return_value=True)
        actions = Mock()
        actions.attach_mock(self.cmd, "cmd")
        actions.attach_mock(self.replace(guard, "start_relay"), "start")
        with patch("builtins.print"):
            guard.supervise()
        grant = call.cmd("nft", "-f", "-", text=guard.LEASE)
        pause = call.cmd("nft", "flush", "set", "inet", "orbit_exit", "ingress")
        self.assertEqual(actions.mock_calls, [
            call.start(17890), grant, grant,
            pause, call.start(17891), grant,
            pause, call.cmd("systemctl", "stop", guard.SERVICE),
            call.start(17891), grant,
        ])


if __name__ == "__main__":
    unittest.main()
