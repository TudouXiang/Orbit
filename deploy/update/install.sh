#!/bin/sh
# Install an independent copy, so a failed Orbit build cannot replace its own recovery helper.
set -eu
umask 022
test "$(id -u)" = 0
test "$(uname -m)" = aarch64
test -x /opt/orbit/orbit
test -d /var/lib/orbit
test -x /usr/bin/systemctl
cd "$(dirname "$0")"
for d in /opt /opt/orbit /opt/orbit/updates /opt/orbit/updates/incoming /opt/orbit/updates/previous; do
    if [ -e "$d" ] || [ -L "$d" ]; then
        test ! -L "$d"
        test -d "$d"
        test "$(stat -c '%u' "$d")" = 0
        test -z "$(find "$d" -maxdepth 0 -perm /022 -print)"
    fi
done
test ! -L /opt/orbit/orbit
test "$(stat -c '%u' /opt/orbit/orbit)" = 0
test -z "$(find /opt/orbit/orbit -maxdepth 0 -perm /022 -print)"
install -d -m 0755 /opt/orbit/updates /opt/orbit/updates/incoming /opt/orbit/updates/previous
install -m 0755 /opt/orbit/orbit /opt/orbit/update-worker
install -m 0644 orbit-update.service orbit-update.path /etc/systemd/system/
/usr/bin/systemctl daemon-reload
/usr/bin/systemctl enable --now orbit-update.path
/usr/bin/systemctl is-active --quiet orbit-update.path
