"""Exercise the exported test policy against isolated OxiDNS and optional Mihomo.

No host DNS settings are used. Both DNS upstreams are loopback UDP fixtures.
"""
import argparse
import ipaddress
import json
import socket
import secrets
import socketserver
import struct
import subprocess
import sys
import threading
import time
from contextlib import ExitStack
from pathlib import Path
from tempfile import TemporaryDirectory

TOOL = Path(__file__).resolve().parents[1] / 'deploy' / 'dns-split' / 'orbit_dns_split.py'
LOCAL = '127.0.0.1'
DEMO = dict(version=1, gatewayDomains=['github.com'], privateDomains=['corp.example.org'])


def name_and_end(packet):
    labels, offset = [], 12
    while packet[offset]:
        size = packet[offset]
        labels.append(packet[offset + 1:offset + size + 1].decode('ascii'))
        offset += size + 1
    return '.'.join(labels).lower(), offset + 5


class Upstream(socketserver.BaseRequestHandler):
    def handle(self):
        query, sock = self.request
        hostname, end = name_and_end(query)
        self.server.queries.append(hostname)
        if hostname.startswith('timeout.'):
            return
        qtype = struct.unpack('!H', query[end-4:end-2])[0]
        if qtype == 1:
            payload = socket.inet_aton(self.server.ip)
        elif qtype == 28:
            payload = socket.inet_pton(socket.AF_INET6, '2001:db8::20')
        elif qtype in (64, 65):
            payload = bytes([0, 1, 0])
        else:
            raise AssertionError(qtype)
        answer = struct.pack('!HHHLH', 0xc00c, qtype, 1, 30, len(payload)) + payload
        header = query[:2] + struct.pack('!HHHHH', 0x8180, 1, 1, 0, 0)
        sock.sendto(header + query[12:end] + answer, self.client_address)


class Probe(socketserver.StreamRequestHandler):
    """Act as a local SOCKS upstream and confirm the recovered target."""
    def handle(self):
        self.request.settimeout(2)
        version, length = self.rfile.read(2)
        assert version == 5 and 0 in self.rfile.read(length)
        self.wfile.write(bytes([5, 0]))
        assert self.rfile.read(4) == bytes([5, 1, 0, 3])
        name = self.rfile.read(self.rfile.read(1)[0]).decode('ascii')
        assert self.rfile.read(2) == struct.pack('!H', 443)
        self.server.seen.append(name)
        self.wfile.write(bytes([5, 0, 0, 1]) + bytes(6))
        self.wfile.write(self.rfile.read(16))


def confirm_mapping(port, addr, probe):
    with socket.create_connection((LOCAL, port), timeout=3) as sock, sock.makefile('rb') as stream:
        sock.sendall(bytes([5, 1, 0]))
        assert stream.read(2) == bytes([5, 0])
        sock.sendall(bytes([5, 1, 0, 1]) + socket.inet_aton(addr) + struct.pack('!H', 443))
        version, code, _, kind = stream.read(4)
        assert (version, code) == (5, 0), (version, code)
        size = stream.read(1)[0] if kind == 3 else (4 if kind == 1 else 16)
        stream.read(size + 2)
        nonce = secrets.token_bytes(16)
        sock.sendall(nonce)
        assert stream.read(16) == nonce and probe.seen == ['api.github.com'], probe.seen


def fixture(stack, ip):
    server = stack.enter_context(socketserver.UDPServer((LOCAL, 0), Upstream))
    server.ip, server.queries = ip, []
    threading.Thread(target=server.serve_forever, args=(0.05,), daemon=True).start()
    stack.callback(server.shutdown)
    return server


def free_port():
    with socket.socket() as tcp, socket.socket(type=socket.SOCK_DGRAM) as udp:
        tcp.bind((LOCAL, 0))
        udp.bind(tcp.getsockname())
        return tcp.getsockname()[1]


def query(port, name, tcp=False, qtype=1):
    question = b''.join(bytes([len(part)]) + part.encode('ascii') for part in name.split('.'))
    packet = struct.pack('!HHHHHH', 73, 0x100, 1, 0, 0, 0) + question + bytes([0, 0, qtype, 0, 1])
    with socket.socket(type=socket.SOCK_STREAM if tcp else socket.SOCK_DGRAM) as sock:
        sock.settimeout(2)
        sock.connect((LOCAL, port))
        if tcp:
            sock.sendall(struct.pack('!H', len(packet)) + packet)
            with sock.makefile('rb') as stream:
                data = stream.read(struct.unpack('!H', stream.read(2))[0])
        else:
            sock.send(packet)
            data = sock.recv(4096)
    assert data[:2] == packet[:2]
    if data[3] & 15:
        return data[3] & 15
    if data[6:8] == bytes(2):
        return "NODATA"
    _, end = name_and_end(data)
    assert data[6:8] == bytes([0, 1]), data.hex()
    if data[end] & 0xc0 == 0xc0:
        end += 2
    else:
        while data[end]:
            end += 1 + data[end]
        end += 1
    assert struct.unpack('!H', data[end:end+2])[0] == qtype
    if qtype == 28:
        return socket.inet_ntop(socket.AF_INET6, data[end+10:end+26])
    if qtype in (64, 65):
        return 'SVCB' if qtype == 64 else 'HTTPS'
    return socket.inet_ntoa(data[end+10:end+14])


def start(stack, folder, command, port):
    log = stack.enter_context((folder / (str(port) + '.log')).open('w+b'))
    proc = subprocess.Popen(command, cwd=folder, stdout=log, stderr=subprocess.STDOUT,
                            creationflags=getattr(subprocess, 'CREATE_NO_WINDOW', 0))
    def stop():
        if proc.poll() is None:
            proc.terminate()
        proc.wait(timeout=5)
    stack.callback(stop)
    for _ in range(100):
        if proc.poll() is not None:
            break
        try:
            with socket.create_connection((LOCAL, port), 0.1):
                return
        except OSError:
            time.sleep(.05)
    log.seek(0)
    raise AssertionError(log.read().decode('utf-8', 'replace')[-1000:])


def exercise(args, refuse):
    with ExitStack() as stack:
        root = Path(stack.enter_context(TemporaryDirectory(prefix='orbit-dns-')))
        real = fixture(stack, '203.0.113.21')
        private = fixture(stack, '10.0.0.23')
        fake = fixture(stack, '198.18.0.18') if not args.mihomo else None
        gateway = free_port() if args.mihomo else fake.server_address[1]
        port, exit_port = free_port(), free_port()
        policy = root / 'policy.json'
        if args.policy:
            assert json.loads(args.policy.read_text(encoding='utf-8')) == DEMO, 'use only the browser test fixture'
            policy.write_bytes(args.policy.read_bytes())
        else:
            policy.write_text(json.dumps(DEMO), encoding='utf-8')
        real_addr = f'{LOCAL}:{real.server_address[1]}'
        command = [sys.executable, '-B', str(TOOL), 'generate', '--policy', str(policy), '--out', str(root),
                   '--listen', f'{LOCAL}:{port}', '--real-dns', real_addr, '--timeout-ms', '350',
                   '--mihomo-dns', f'{LOCAL}:{gateway}', '--exit-listen', f'{LOCAL}:{exit_port}']
        if not refuse:
            command.extend(['--private-dns', f'{LOCAL}:{private.server_address[1]}'])
        subprocess.run(command, check=True, stdout=subprocess.DEVNULL)
        if args.mihomo:
            patch = (root / 'mihomo-dns.patch.yaml').read_text('utf-8')
            probe = stack.enter_context(socketserver.TCPServer((LOCAL, 0), Probe))
            probe.seen = []
            threading.Thread(target=probe.serve_forever, args=(.05,), daemon=True).start()
            stack.callback(probe.shutdown)
            socks = free_port()
            core = root / 'config.yaml'
            core.write_text(patch.rstrip() + chr(10) + f'''  nameserver: ["{real_addr}"]
  default-nameserver: ["{real_addr}"]
mode: rule
socks-port: {socks}
proxies:
  - name: loopback
    type: socks5
    server: 127.0.0.1
    port: {probe.server_address[1]}
rules:
  - DOMAIN-SUFFIX,github.com,loopback
  - MATCH,REJECT
allow-lan: false
tun:
  enable: false
''', encoding='utf-8')
            start(stack, root, [str(args.mihomo.resolve()), '-d', str(root), '-f', str(core)], gateway)
        start(stack, root, [str(args.oxidns.resolve()), 'start', '-c', str(root / 'oxidns.yaml')], port)
        for name in ['nas', 'nas.ts.net', 'mail.corp.example.org', 'corp.example.org', 'admin.tailscale.com', 'box.lan']:
            result = query(port, name)
            assert result == (5 if refuse else private.ip), (name, result, private.queries, real.queries)
        if not refuse:
            try:
                result = query(port, 'timeout.corp.example.org')
                assert result in (2, 5), result
            except TimeoutError:
                pass
            assert 'timeout.corp.example.org' in private.queries
        assert not real.queries, real.queries
        for name in ['github.com', 'api.github.com']:
            result = query(port, name)
            assert ipaddress.ip_address(result) in ipaddress.ip_network('198.18.0.0/16'), (name, result)
        if args.mihomo:
            confirm_mapping(socks, result, probe)
            print('PASS Fake-IP to same Mihomo SOCKS, recovered domain, loopback nonce echo')
        if fake:
            try:
                assert query(port, 'timeout.github.com') in (2, 5)
            except TimeoutError:
                pass
            assert 'timeout.github.com' in fake.queries and not real.queries
        for tcp in (False, True, False):
            assert query(port, 'notgithub.com', tcp) == real.ip
        assert real.queries == ['notgithub.com'], real.queries
        assert query(exit_port, 'mail.corp.example.org') == (5 if refuse else private.ip)
        assert query(exit_port, 'single') == (5 if refuse else private.ip)
        assert query(exit_port, 'api.github.com') == real.ip
        assert query(exit_port, 'api.github.com', True) == real.ip
        assert query(exit_port, 'notgithub.com') == real.ip
        assert real.queries == ['notgithub.com', 'api.github.com', 'notgithub.com'], real.queries
        assert query(port, 'api.github.com') != real.ip
        for qtype, answer in [(28, '2001:db8::20'), (64, 'SVCB'), (65, 'HTTPS')]:
            assert query(port, 'public.example.org', qtype=qtype) == answer
            assert query(exit_port, 'api.github.com', qtype=qtype) == answer
            before = list(real.queries)
            assert query(port, 'private.corp.example.org', qtype=qtype) == (5 if refuse else answer)
            assert query(exit_port, 'private.corp.example.org', qtype=qtype) == (5 if refuse else answer)
            assert real.queries == before, (qtype, real.queries)
            if args.mihomo:
                # With this IPv4-only Fake-IP pool, additional address hints
                # must not bypass the gateway via the real resolver.
                assert query(port, 'api.github.com', qtype=qtype) == 'NODATA'
                assert real.queries == before
        print('PASS AAAA, SVCB and HTTPS response isolation')
        assert bool(private.queries) != refuse
        print('PASS private', 'REFUSED' if refuse else 'resolver + timeout', 'gateway Fake-IP, separate exit, private boundaries, per-view UDP/TCP cache')


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('--oxidns', type=Path, required=True)
    parser.add_argument('--mihomo', type=Path)
    parser.add_argument('--policy', type=Path)
    options = parser.parse_args()
    for reject_private in (True, False):
        exercise(options, reject_private)
