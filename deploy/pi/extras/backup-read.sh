#!/bin/sh
# Optional: installs the read-only backup reader for a backup key
# (deploy/pi/scripts/tintype-backup-read). The key itself is added by hand to
# authorized_keys, as the script's header shows.
#
#   sh deploy/pi/extras/backup-read.sh
#
# No arguments. Runs as root on the Pi, with the current directory at the
# repository root. Safe to run again.
set -eu
src=deploy/pi/scripts/tintype-backup-read
[ -f "$src" ] || { echo "backup-read.sh: run it from the repository root" >&2; exit 2; }
install -m 755 "$src" /usr/local/sbin/tintype-backup-read
echo "tintype-backup-read installed"
