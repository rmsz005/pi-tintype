#!/bin/sh
# Optional: installs the read-only security report for an audit key
# (deploy/pi/scripts/security-report). The key itself is added by hand to
# authorized_keys, as the script's header shows.
#
#   sh deploy/pi/extras/security-report.sh
#
# No arguments. Runs as root on the Pi, with the current directory at the
# repository root. Safe to run again.
set -eu
src=deploy/pi/scripts/security-report
[ -f "$src" ] || { echo "security-report.sh: run it from the repository root" >&2; exit 2; }
install -m 755 "$src" /usr/local/sbin/security-report
echo "security-report installed"
