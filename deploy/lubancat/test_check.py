import unittest

from check import find_board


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


if __name__ == "__main__":
    unittest.main()
