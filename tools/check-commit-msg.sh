#!/bin/sh
# Checks commit messages follow Conventional Commits (https://www.conventionalcommits.org),
# which release-please reads to pick the next version and write the changelog.
#   tools/check-commit-msg.sh FILE         one message (the commit-msg hook)
#   tools/check-commit-msg.sh --range A..B every commit in a range (CI)
#
#   <type>[(scope)][!]: <description>
#   types: feat fix perf refactor docs test build ci chore revert style
#   feat -> minor version, fix/perf -> patch, "!" or "BREAKING CHANGE:" -> major
set -eu

pattern='^(feat|fix|perf|refactor|docs|test|build|ci|chore|revert|style)(\([a-z0-9._/-]+\))?!?: [^ ].{0,99}$'

check() { # $1 = subject line, $2 = where it came from
	case "$1" in
	"Merge "*) return 0 ;; # merge commits made by git/GitHub
	esac
	if printf '%s\n' "$1" | grep -Eq "$pattern"; then
		return 0
	fi
	echo "✗ $2: \"$1\"" >&2
	echo "  expected: <type>[(scope)][!]: <description>  (types: feat fix perf refactor docs test build ci chore revert style)" >&2
	return 1
}

if [ "${1:-}" = "--range" ]; then
	status=0
	for sha in $(git rev-list --no-merges "$2"); do
		check "$(git log -1 --format=%s "$sha")" "commit $(git rev-parse --short "$sha")" || status=1
	done
	exit $status
fi

# The hook gets the message file; skip comment lines git adds.
subject=$(grep -v '^#' "$1" | sed -n '/./{p;q;}')
check "$subject" "commit message"
