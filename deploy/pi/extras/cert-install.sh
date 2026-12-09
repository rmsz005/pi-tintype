#!/bin/sh
# Optional: installs the certificate installer for a cert key
# (deploy/pi/scripts/tintype-cert-install), for when another machine renews
# tintype's own certificate. The key itself and /etc/default/tintype-cert-install
# (NAME=...) are added by hand, as the script's header shows.
#
#   sh deploy/pi/extras/cert-install.sh
#
# No arguments. Runs as root on the Pi, with the current directory at the
# repository root. Safe to run again.
set -eu
src=deploy/pi/scripts/tintype-cert-install
[ -f "$src" ] || { echo "cert-install.sh: run it from the repository root" >&2; exit 2; }
command -v openssl > /dev/null || { echo "cert-install.sh: needs openssl" >&2; exit 2; }
install -m 755 "$src" /usr/local/sbin/tintype-cert-install
echo "tintype-cert-install installed"
