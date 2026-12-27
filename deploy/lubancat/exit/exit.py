"""Small supervisor for the optional Orbit Tailscale exit relay (Linux)."""
import json
import signal
import socket
import subprocess
import sys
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


def cmd(*args, text=None, check=True):
    return subprocess.run(args, input=text, text=True, stdout=subprocess.PIPE,
                          timeout=8, check=check).stdout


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


def start_relay(port):
    target = RUNTIME / "relay.yaml"
    config = (HERE / "relay.yaml").read_text().replace("__SMART_PORT__", str(port))
    target.write_text(config)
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
    while not STOP.is_set():
        port = smart_port()
        if port != current or (port and not listeners_ready()):
            if granted:
                cmd("nft", "flush", "set", *NFT, "ingress")
                granted = False
                print("Relay paused. Returning new flows to Tailscale routing.")
            if port is None:
                cmd("systemctl", "stop", SERVICE)
            else:
                start_relay(port)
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
