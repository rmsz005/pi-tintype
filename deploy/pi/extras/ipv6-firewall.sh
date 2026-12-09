#!/bin/sh
# Optional IPv6 firewall for the Pi (deploy/pi/scripts/ipv6-firewall): the
# dashboard has no login, so new IPv6 connections are dropped. Doesn't touch
# IPv4, tintype or ocellus.
#
#   sh deploy/pi/extras/ipv6-firewall.sh
#
# No arguments. Runs as root on the Pi, with the current directory at the
# repository root. Safe to run again.
set -eu
[ -f deploy/pi/scripts/ipv6-firewall ] || { echo "ipv6-firewall.sh: run it from the repository root" >&2; exit 2; }
install -m 755 deploy/pi/scripts/ipv6-firewall /usr/local/sbin/ipv6-firewall
cp deploy/pi/systemd/ipv6-firewall.service /etc/systemd/system/ipv6-firewall.service
systemctl daemon-reload
systemctl enable --now ipv6-firewall.service
