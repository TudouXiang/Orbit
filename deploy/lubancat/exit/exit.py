"""Small supervisor for the optional Orbit Tailscale exit relay (Linux)."""
import ipaddress
import json
import os
import secrets
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import time
import urllib.request
from pathlib import Path


HERE = Path(__file__).resolve().parent
RUNTIME = Path("/run/orbit-exit")
SERVICE = "orbit-exit-relay.service"
FAMILIES = ("-4", "-6")
TABLE = "17933"
PRIORITY = "5190"
MARK = "0x20000000/0x20000000"
NFT = ("inet", "orbit_exit")
RULE = ("pref", PRIORITY, "iif", "tailscale0", "fwmark", MARK, "lookup", TABLE)
ROUTE = ("local", "default", "dev", "lo", "table", TABLE)
LEASE = """flush set inet orbit_exit ingress
add element inet orbit_exit ingress { "tailscale0" timeout 15s }
"""
STOP = threading.Event()
PEER_INTERVAL = 20
MAX_PEERS = 1024  # Stay below systemd's 1 MiB credential limit, even for Unicode names.
TAILNET = {4: ipaddress.ip_network("100.64.0.0/10"),
           6: ipaddress.ip_network("fd7a:115c:a1e0::/48")}


def cmd(*args, text=None, check=True, timeout=8):
    return subprocess.run(args, input=text, text=True, stdout=subprocess.PIPE,
                          timeout=timeout, check=check).stdout


def preflight():
    tables = json.loads(cmd("nft", "-j", "list", "tables"))["nftables"]
    if any((t.get("family"), t.get("name")) == NFT for t in
           (entry.get("table", {}) for entry in tables)):
        raise RuntimeError("nft table inet orbit_exit already in use")
    for family in FAMILIES:
        rules = json.loads(cmd("ip", "-j", family, "rule", "show"))
        routes = json.loads(cmd("ip", "-j", family, "route", "show", "table", "all"))
        if any(str(r.get("table")) == TABLE or str(r.get("priority")) == PRIORITY
               for r in rules) or any(str(r.get("table")) == TABLE for r in routes):
            raise RuntimeError("route table 17933 or priority 5190 already in use")
    cmd("nft", "-c", "-f", str(HERE / "exit.nft"))


def acquire():
    # A marker makes shutdown/partial-start cleanup independent of the parent.
    preflight()
    for family in FAMILIES:
        cmd("ip", family, "route", "add", *ROUTE)
        (RUNTIME / ("route" + family)).touch()
        cmd("ip", family, "rule", "add", *RULE)
        (RUNTIME / ("rule" + family)).touch()
    cmd("nft", "-f", str(HERE / "exit.nft"))
    (RUNTIME / "nft").touch()


def release():
    def drop(name, *args):
        flag = RUNTIME / name
        if flag.exists():
            cmd(*args, check=False)
            flag.unlink(missing_ok=True)

    drop("nft", "nft", "delete", "table", *NFT)
    for family in FAMILIES:
        drop("rule" + family, "ip", family, "rule", "del", *RULE)
        drop("route" + family, "ip", family, "route", "del", *ROUTE)


def smart_port():
    # This local API exposes just running and port. Ignore ambient proxy settings.
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    try:
        with opener.open("http://127.0.0.1:17930/desktop-status", timeout=1) as response:
            status = json.loads(response.read(1024))
        if not isinstance(status, dict) or status.get("running") is not True:
            return None
        port = status.get("port")
        if type(port) != int or not 1024 <= port <= 65535 or port in (17930, 17933):
            return None
        with socket.create_connection(("127.0.0.1", port), timeout=1) as sock:
            sock.sendall(b"\x05\x01\x00")
            if sock.recv(2, socket.MSG_WAITALL) == b"\x05\x00":
                return port
    except (ValueError, OSError):
        pass
    return None


def listeners_ready():
    rows = cmd("ss", "-H", "-lnut", "sport = :17933").splitlines()
    listeners = {(row.split()[0], row.split()[4]) for row in rows}
    return listeners == {(proto, addr) for proto in ("udp", "tcp")
                         for addr in ("127.0.0.1:17933", "[::1]:17933")}


def relay_ready(port, peers):
    # Exercise RFC 1929 with the same anonymous device credential as MATCH.
    # No CONNECT/ASSOCIATE is sent and no traffic leaves this machine.
    try:
        with socket.create_connection(("127.0.0.2", port), timeout=1) as sock:
            sock.sendall(b"\x05\x01\x02")
            if sock.recv(2, socket.MSG_WAITALL) != b"\x05\x02":
                return False
            username = peers.tokens[()].encode("ascii")
            password = peers.secret.encode("ascii")
            sock.sendall(bytes([1, len(username)]) + username + bytes([len(password)]) + password)
            return sock.recv(2, socket.MSG_WAITALL) == b"\x01\x00"
    except OSError:
        return False


def peer_name(peer):
    for key in ("HostName", "DNSName"):
        name = peer.get(key)
        if not isinstance(name, str):
            continue
        if key == "DNSName":
            name = name.split(".", 1)[0]
        name = "".join(c for c in name if c.isprintable() and c != "\ufffd")[:128].strip()
        if name:
            return name
    return ""


def read_peers():
    """Group the unambiguous source addresses of each peer, independent of order."""
    try:
        status = json.loads(cmd("tailscale", "status", "--json", timeout=2))
    except (OSError, ValueError, subprocess.SubprocessError):
        return None
    if not isinstance(status, dict) or not isinstance(status.get("Peer"), dict):
        return None
    owners = {}
    peers = status["Peer"]
    for key, peer in peers.items():
        if not isinstance(peer, dict) or not isinstance(peer.get("TailscaleIPs"), list):
            continue
        for raw in peer["TailscaleIPs"]:
            if not isinstance(raw, str) or "%" in raw:
                continue
            try:
                ip = ipaddress.ip_address(raw)
            except ValueError:
                continue
            if ip in TAILNET[ip.version] and owners.setdefault(ip, key) != key:
                owners[ip] = None
    groups = {}
    for ip, key in owners.items():
        if key is not None:
            groups.setdefault(key, []).append(f"{ip}/{ip.max_prefixlen}")
    return {tuple(sorted(groups[key])): peer_name(peers[key]) for key in sorted(groups)[:MAX_PEERS]}


def publish(filename, content, mode):
    # Files belong to root:orbit via the supervisor's Group=orbit. Never expose
    # a partial map to SmartClash, or put credentials in command arguments.
    tmp = tempfile.NamedTemporaryFile(dir=RUNTIME, delete=False)
    try:
        with tmp:
            tmp.write(content.encode("utf-8"))
        os.chmod(tmp.name, mode)
        os.replace(tmp.name, RUNTIME / filename)
    finally:
        Path(tmp.name).unlink(missing_ok=True)


class RelayPeers:
    def __init__(self):
        self.secret = secrets.token_hex(32)
        self.tokens = {(): secrets.token_hex(16)}  # Authenticated MATCH for unknown sources.
        self.names = None
        self.deadline = 0

    def refresh(self, force=False):
        if not force and time.monotonic() < self.deadline:
            return False
        self.deadline = time.monotonic() + PEER_INTERVAL
        names = read_peers()
        if names is None:
            # A missing daemon must not interrupt traffic or leave stale labels.
            names = {key: "" for key in self.tokens}
        names[()] = ""
        if names == self.names and (RUNTIME / "peers.json").is_file():
            return False
        changed = names.keys() != self.tokens.keys()
        self.tokens = {key: self.tokens.get(key) or secrets.token_hex(16) for key in names}
        self.names = names
        devices = {token: names[key] for key, token in self.tokens.items()}
        publish("peers.json", json.dumps({"secret": self.secret, "devices": devices},
                                         ensure_ascii=False), 0o640)
        return changed

    def config(self, port):
        proxies, rules = [], []
        for index, key in enumerate(sorted(self.tokens)[1:], start=1):
            alias = f"Peer-{index:03d}"
            proxies.append(f'  - <<: *smartclash\n    name: {alias}\n    username: "{self.tokens[key]}"')
            rules.extend(f"  - SRC-IP-CIDR,{cidr},{alias}" for cidr in key)
        # Only normalized CIDRs, generated aliases and opaque hex IDs reach YAML.
        return ((HERE / "relay.yaml").read_text(encoding="utf-8")
                .replace("__SMART_PORT__", str(port))
                .replace("__UNKNOWN_ID__", self.tokens[()])
                .replace("__SHARED_SECRET__", self.secret)
                .replace("  # __PEER_PROXIES__", "\n".join(proxies))
                .replace("  # __PEER_RULES__", "\n".join(rules)))


def start_relay(port, peers):
    publish("relay.yaml", peers.config(port), 0o600)
    cmd("systemctl", "restart", SERVICE)
    for _ in range(25):
        if STOP.wait(0.2):
            return
        if listeners_ready() and cmd("systemctl", "is-active", SERVICE, check=False).strip() == "active":
            return
    raise RuntimeError("relay did not open its four loopback sockets")


def supervise():
    signal.signal(signal.SIGTERM, lambda *_: STOP.set())
    signal.signal(signal.SIGINT, lambda *_: STOP.set())
    acquire()
    current = None
    granted = False
    peers = RelayPeers()
    while not STOP.is_set():
        port = smart_port()
        changed = port and peers.refresh(force=current is None)
        if port and not relay_ready(port, peers):
            port = None
            changed = False
        if port != current or changed or (port and not listeners_ready()):
            if granted:
                cmd("nft", "flush", "set", *NFT, "ingress")
                granted = False
                print("Relay paused. Returning new flows to Tailscale routing.")
            if port is None:
                cmd("systemctl", "stop", SERVICE)
            else:
                start_relay(port, peers)
            current = port
        if current and not STOP.is_set():
            # One atomic transaction. If this process stalls, the lease expires
            # and new packets continue through the existing exit node NAT rules.
            cmd("nft", "-f", "-", text=LEASE)
            if not granted:
                print(f"Forwarding public TCP/UDP to SmartClash on loopback port {port}.")
            granted = True
        STOP.wait(4)


if __name__ == "__main__":
    if sys.argv[1:] == ["--cleanup"]:
        release()
    elif sys.argv[1:] == ["--check"]:
        preflight()
    elif not sys.argv[1:]:
        supervise()
    else:
        raise SystemExit("usage: exit.py [--check|--cleanup]")
