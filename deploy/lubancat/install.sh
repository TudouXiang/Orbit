#!/bin/sh
# Run as root from the unpacked, verified bundle on this LubanCat.
set -eu
umask 077
test "$(id -u)" = 0
test "$(uname -m)" = aarch64
test "$(hostname | tr '[:upper:]' '[:lower:]')" = lubancat
test -f orbit
test -x /usr/bin/tailscale
test -x /usr/bin/sudo
test -x /usr/bin/python3
test -x /usr/bin/systemctl
command -v curl >/dev/null
command -v runuser >/dev/null
sha256sum -c SHA256SUMS
/usr/sbin/visudo -cf orbit.sudoers
test "$(systemctl show -p LoadState --value orbit.service)" = not-found
if getent passwd orbit >/dev/null || getent group orbit >/dev/null; then echo "Orbit login already exists"; exit 1; fi
for path in /usr/local/sbin/orbit-magpie-key /var/lib/orbit /opt/orbit /etc/systemd/system/orbit.service /etc/sudoers.d/orbit;do
    if [ -e "$path" ] || [ -L "$path" ]; then echo "Already present: $path";exit 1;fi
done
python3 -IS - <<'PY'
import hashlib,json,re,socket,subprocess
from pathlib import Path
def ts(*args):
    return json.loads(subprocess.check_output(['/usr/bin/tailscale',*args]))
st=ts('status','--json','--peers=false')
node=st['Self']
login=st['User'][str(node['UserID'])]['LoginName']
assert login and node['Online'] and not node.get('Tags')
dns=node['DNSName'].rstrip('.')
assert node["HostName"].lower() == "lubancat" and node["TailscaleIPs"]
assert re.fullmatch(r"lubancat(?:-[0-9]+)?[.](?:[A-Za-z0-9-]+[.])+ts[.]net",dns)
host=dns+':9780'
before=ts('serve','status','--json')
assert not before.get('TCP') and not before.get('Web') and not before.get('AllowFunnel') and not before.get('Foreground') and not before.get('Services')
with socket.socket() as sock: sock.bind(('127.0.0.1',9780))
Path('owner.json').write_text(json.dumps(dict(host=host,account=hashlib.sha256(login.lower().encode()).hexdigest())))
services=[]
for name,port,proto,icon,unit in [
('Magpie',3430,'http','globe','magpie.service'),
('Magpie API',3425,'http','code','magpie.service'),
('Mihomo',7890,'tcp','globe','mihomo.service')]:
    subprocess.run(['/usr/bin/systemctl','is-active','--quiet',unit],check=True)
    with socket.create_connection(('127.0.0.1',port),timeout=1):pass
    services.append(dict(name=name,port=port,remote=port,protocol=proto,icon=icon,unit=unit))
Path('seed.json').write_text(json.dumps(dict(services=services,mounts=[],events=[])))
PY
useradd --system --create-home --home-dir /var/lib/orbit --shell /usr/sbin/nologin --user-group orbit
install -d -m 0700 -o orbit -g orbit /var/lib/orbit
install -d -o root -g root -m 0755 /opt/orbit /opt/orbit/commands
install -m 0755 orbit /opt/orbit/orbit
install -o root -g root -m 0755 orbit-magpie-key /usr/local/sbin/orbit-magpie-key
install -m 0755 serve-control /opt/orbit/serve-control
install -m 0755 systemctl tailscale /opt/orbit/commands/
install -o orbit -g orbit -m 0600 seed.json /var/lib/orbit/services.json
install -o orbit -g orbit -m 0600 owner.json /var/lib/orbit/services.json.owner
install -m 0440 orbit.sudoers /etc/sudoers.d/orbit
install -m 0644 orbit.service /etc/systemd/system/orbit.service
systemctl daemon-reload
systemctl enable --now orbit.service
systemctl is-active orbit.service
for i in 1 2 3 4 5; do
    http=$(curl -s --noproxy '*' -o /dev/null --max-time 3 -w '%{http_code}' http://127.0.0.1:9780/ || true)
    [ "$http" = 200 ] && break
    sleep 1
done
[ "$http" = 200 ]
runuser -u orbit -- /opt/orbit/commands/tailscale serve status --json >/dev/null
echo "Orbit ready on loopback. Configure Tailscale Serve for owner access."
