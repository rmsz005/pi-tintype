#!/bin/sh
# Installs tintype on the Pi: the binary, the sandboxed systemd units, the path
# units for restart and reboot, and net-watchdog. No unit runs as root
# (docs/runbooks/sandbox-units.md). Install ocellus's sandboxed
# unit first; tintype-setup stops if it is not there.
#
#   sh deploy/pi/install.sh <path-to-tintype-binary>
#
# Runs as root on the Pi, with the current directory at the root of the
# unpacked repository (an archive of a release tag). make install and the
# install door both run this one file. Safe to run again.
set -eu
[ $# -eq 1 ] && [ -f "$1" ] || { echo "usage: sh deploy/pi/install.sh <path-to-tintype-binary>" >&2; exit 2; }
bin=$1
here=deploy/pi
[ -f "$here/scripts/tintype-setup" ] || { echo "install.sh: run it from the repository root" >&2; exit 2; }

install -m 755 "$bin" /usr/local/bin/tintype.new
sh "$here/scripts/tintype-setup"
for f in ocellus-restart.path ocellus-restart.service tintype-reboot.path tintype-reboot.service tintype.service; do
	cp "$here/systemd/$f" "/etc/systemd/system/$f"
done
systemctl daemon-reload
systemctl enable -q --now ocellus-restart.path tintype-reboot.path
# net-watchdog: its old log was /root/net-watchdog.log, kept as it is.
install -m 755 "$here/scripts/net-watchdog" /usr/local/sbin/net-watchdog
cp "$here/systemd/net-watchdog.service" /etc/systemd/system/net-watchdog.service
systemctl daemon-reload
systemctl enable -q net-watchdog
systemctl restart net-watchdog
mv /usr/local/bin/tintype.new /usr/local/bin/tintype
# mediamtx relayed live video before tintype served it (ADR 0013): turn it off,
# leaving its files in /opt/mediamtx (systemctl enable --now mediamtx brings it back).
if systemctl is-enabled -q mediamtx 2>/dev/null; then systemctl disable --now mediamtx; fi
systemctl daemon-reload
systemctl enable -q tintype
systemctl restart tintype

# Done only when the dashboard answers again, so scripts can use it right away.
i=0
# Up to 2 min: a Pi Zero with ~9000 photos takes ~40 s to start.
while [ "$i" -lt 240 ]; do
	if curl -sf -o /dev/null http://127.0.0.1:8080/api/state; then ready=1; break; fi
	i=$((i + 1)); sleep 0.5
done
[ "${ready:-0}" = 1 ] || { echo "tintype not answering" >&2; exit 1; }
echo "tintype ready"
echo "sha256:  $(sha256sum /usr/local/bin/tintype | cut -d' ' -f1)"
ver=$(curl -sf http://127.0.0.1:8080/api/state | grep -o '"tintype": *"[^"]*"' | head -n 1 | sed 's/.*: *"//; s/"$//' || true)
echo "version: ${ver:-unknown}"
echo "active:  $(systemctl is-active tintype || true)"
