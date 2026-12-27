import unittest
from unittest.mock import call, patch

from check import check, find_board


class BoardDiscoveryTests(unittest.TestCase):
    def setUp(self):
        self.peer = dict(HostName="LubanCat", DNSName="lubancat.example.ts.net.",
                         UserID=1, TailscaleIPs=["100.64.0.9"])
        self.status = {"Self": {"UserID": 1}, "Peer": {"a": self.peer}}

    def test_find_only_owner(self):
        self.status["Peer"]["other"] = dict(self.peer, UserID=2)
        self.assertEqual(find_board(self.status), ("https://lubancat.example.ts.net:9780", "100.64.0.9"))

    def test_reject_ambiguous_nodes(self):
        self.status["Peer"]["b"] = dict(self.peer)
        with self.assertRaises(ValueError):
            find_board(self.status)

    def test_reject_unknown_targets(self):
        for patch in (dict(Tags=["tag:board"]), dict(UserID=2), dict(DNSName="untrusted.example.org"),
                      dict(TailscaleIPs=[]), dict(DNSName="wrong:443/path.example.ts.net")):
            with self.subTest(patch=patch), self.assertRaises(ValueError):
                find_board({"Self": self.status["Self"], "Peer": {"a": dict(self.peer, **patch)}})


class BoardEntranceTests(unittest.TestCase):
    root = "https://lubancat.example.ts.net"
    original = root + ":9780"

    def setUp(self):
        self.routes = [dict(remote=9780, local=9780, url=self.original, simple=True)]
        self.state = dict(host="lubancat", tail=dict(online=True, routes=self.routes),
                          config=dict(services=[dict(port=p) for p in (3430, 3425, 7890)]))
        self.client = object()
        client = patch("check.urllib.request.build_opener", return_value=self.client)
        api = patch("check.read_api", side_effect=self.read_api)
        for stub in (client, api, patch("builtins.print")):
            stub.start()
            self.addCleanup(stub.stop)

    def read_api(self, client, url, path):
        self.assertIs(client, self.client)
        self.assertEqual(url, self.original)
        return self.state if path.startswith("state") else {"ready": True}

    @patch("check.check_home")
    def test_root_check_is_opt_in(self, home):
        self.assertEqual(check(self.original), 0)
        home.assert_called_once_with(self.client, self.original)
        home.reset_mock()
        self.routes.append(dict(remote=443, local=9780, url=self.root, simple=True))
        self.assertEqual(check(self.original, True), 0)
        self.assertEqual(home.call_args_list, [call(self.client, self.original), call(self.client, self.root)])

    @patch("check.check_home")
    def test_skip_unverified_root(self, home):
        route = dict(remote=443, local=9780, url=self.root, simple=True)
        for edit in (None, dict(simple=False), dict(local=9090), dict(url="https://other.example.ts.net")):
            with self.subTest(edit=edit):
                home.reset_mock()
                self.routes[1:] = [dict(route, **edit)] if edit else []
                with self.assertRaisesRegex(ValueError, "443"):
                    check(self.original, True)
                home.assert_called_once_with(self.client, self.original)


if __name__ == "__main__":
    unittest.main()
