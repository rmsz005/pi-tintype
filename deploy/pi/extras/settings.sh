#!/bin/sh
# Reads and changes tintype's settings through its own settings API on this
# host, so every change is checked like a dashboard change and shows in the
# Change history as "<agent> (agent)". It touches no file, no unit and no
# secret: only the API.
#
#   sh deploy/pi/extras/settings.sh get
#   sh deploy/pi/extras/settings.sh history
#   sh deploy/pi/extras/settings.sh set '<json>'   partial settings, e.g. '{"focus":{"spot":{"x":0.5}}}'
#   sh deploy/pi/extras/settings.sh undo <id>      puts back what change <id> replaced
#
# The author name comes from $TINTYPE_AGENT (a-z, 0-9, '-'; default "agent").
# $TINTYPE_URL overrides the address (default http://127.0.0.1:8080).
# Prints the HTTP status, then the body. Exit 0 on a 2xx answer, 1 otherwise,
# 2 on bad arguments.
set -eu
url=${TINTYPE_URL:-http://127.0.0.1:8080}
agent=${TINTYPE_AGENT:-agent}
case $agent in
	'' | *[!a-z0-9-]*) echo "settings.sh: TINTYPE_AGENT must be a-z, 0-9, '-'" >&2; exit 2 ;;
esac
[ ${#agent} -le 32 ] || { echo "settings.sh: TINTYPE_AGENT is longer than 32" >&2; exit 2; }

usage() { echo "usage: settings.sh get | history | set '<json>' | undo <id>" >&2; exit 2; }

# call METHOD PATH [BODY]: prints "HTTP <code>" and the body.
call() {
	out=$(mktemp)
	trap 'rm -f "$out"' EXIT
	if [ $# -ge 3 ]; then
		code=$(printf '%s' "$3" | curl -sS -o "$out" -w '%{http_code}' -X "$1" \
			-A "tintype-agent/$agent" -H "X-Dashboard-Id: agent-$agent" \
			-H 'Content-Type: application/json' --data-binary @- "$url$2")
	else
		code=$(curl -sS -o "$out" -w '%{http_code}' -X "$1" \
			-A "tintype-agent/$agent" -H "X-Dashboard-Id: agent-$agent" "$url$2")
	fi
	echo "HTTP $code"
	cat "$out"
	echo
	case $code in 2??) return 0 ;; *) return 1 ;; esac
}

[ $# -ge 1 ] || usage
cmd=$1
shift
case $cmd in
	get)
		[ $# -eq 0 ] || usage
		call GET /api/settings ;;
	history)
		[ $# -eq 0 ] || usage
		call GET /api/state ;;
	set)
		[ $# -eq 1 ] || usage
		[ ${#1} -le 16384 ] || { echo "settings.sh: JSON is larger than 16 KB" >&2; exit 2; }
		case $1 in '{'*'}') ;; *) echo "settings.sh: set takes one JSON object" >&2; exit 2 ;; esac
		call PATCH /api/settings "$1" ;;
	undo)
		[ $# -eq 1 ] || usage
		case $1 in '' | *[!0-9]*) echo "settings.sh: undo takes a change id (a number)" >&2; exit 2 ;; esac
		call POST /api/settings/undo "{\"id\":$1}" ;;
	*) usage ;;
esac
