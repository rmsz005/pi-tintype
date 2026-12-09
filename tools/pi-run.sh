#!/bin/sh
# Runs one of the Pi-side install scripts (deploy/pi/install.sh, deploy/pi/extras/*.sh)
# on the Pi: sends deploy/pi and any extra files over one ssh into a temporary
# directory, runs the script there as root, removes the directory.
#
#   tools/pi-run.sh <user@pi> <script> [file...]
#
# Each file lands in ship/ on the Pi and is passed to the script, in order,
# as ship/<name>. Same scripts the install door runs from a release archive.
set -eu
[ $# -ge 2 ] || { echo "usage: tools/pi-run.sh <user@pi> <script> [file...]" >&2; exit 2; }
pi=$1 script=$2; shift 2
cd "$(dirname "$0")/.."
[ -f "$script" ] || { echo "pi-run: no $script" >&2; exit 2; }
# The names go into a shell command that runs as root on the Pi: allow only
# plain characters, so a space or a ";" cannot run anything else.
safe() {
	case "$1" in '' | -* | *[!A-Za-z0-9._/-]*) echo "pi-run: name not allowed: $1" >&2; exit 2 ;; esac
}
safe "$script"
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
mkdir -p "$stage/deploy" "$stage/ship"
cp -R deploy/pi "$stage/deploy/pi"
args=""
for f in "$@"; do
	[ -f "$f" ] || { echo "pi-run: no $f" >&2; exit 2; }
	safe "$(basename "$f")"
	cp "$f" "$stage/ship/$(basename "$f")"
	args="$args ship/$(basename "$f")"
done
tar -C "$stage" -cf - . | ssh "$pi" "d=\$(mktemp -d) && trap 'rm -rf \$d' EXIT && tar -xf - -C \$d && cd \$d && sh $script$args"
