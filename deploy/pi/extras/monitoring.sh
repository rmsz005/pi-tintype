#!/bin/sh
# Optional Pi health metrics for Prometheus on :9100 and a journal that
# survives a reboot (deploy/pi/monitoring). Doesn't touch tintype or ocellus.
#
#   sh deploy/pi/extras/monitoring.sh <path-to-node_exporter>
#
# The argument is the official linux-armv6 node_exporter build
# (github.com/prometheus/node_exporter; check it against its sha256sums.txt).
# It is not in the repository. Runs as root on the Pi, with the current
# directory at the repository root. Safe to run again.
set -eu
[ $# -eq 1 ] && [ -f "$1" ] || { echo "usage: sh deploy/pi/extras/monitoring.sh <path-to-node_exporter (linux-armv6)>" >&2; exit 2; }
m=deploy/pi/monitoring
[ -f "$m/pi-health" ] || { echo "monitoring.sh: run it from the repository root" >&2; exit 2; }
# pi-health runs without root and reads the unit states over D-Bus.
[ -S /run/dbus/system_bus_socket ] || { echo "monitoring.sh: needs D-Bus (apt install dbus)" >&2; exit 2; }

# pi-health's own system user (no login, no home); see pi-health.service.
getent group pi-health >/dev/null || groupadd --system pi-health
getent passwd pi-health >/dev/null ||
	useradd --system --gid pi-health --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin pi-health

install -m 755 "$1" /usr/local/bin/node_exporter.new
mv /usr/local/bin/node_exporter.new /usr/local/bin/node_exporter
install -m 755 "$m/pi-health" /usr/local/sbin/pi-health
install -m 755 "$m/kernlog" /usr/local/sbin/kernlog
for f in node-exporter.service pi-health.service pi-health.timer journal-persist.service kernlog.service; do
	cp "$m/$f" "/etc/systemd/system/$f"
done
mkdir -p /etc/systemd/journald.conf.d
cp "$m/journald-persist.conf" /etc/systemd/journald.conf.d/persist.conf
systemctl daemon-reload
systemctl enable -q journal-persist
systemctl start journal-persist
cp "$m/panic-reboot.conf" /etc/sysctl.d/90-panic-reboot.conf
sysctl -q -p /etc/sysctl.d/90-panic-reboot.conf
systemctl daemon-reload
systemctl enable -q --now pi-health.timer
systemctl start pi-health.service
systemctl enable -q node-exporter
systemctl restart node-exporter
systemctl enable -q kernlog
systemctl restart kernlog

i=0
while [ "$i" -lt 20 ]; do
	if curl -sf http://127.0.0.1:9100/metrics | grep -q "^pi_unit_active"; then echo "node_exporter ready"; exit 0; fi
	i=$((i + 1)); sleep 0.5
done
echo "node_exporter not answering" >&2
exit 1
