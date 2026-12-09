#!/bin/sh
# The CI pipeline, run here instead of on GitHub (maintainer, 2026-10-10: local CI
# first; .github/workflows/ci.yml is manual-only). Same jobs as ci.yml, run in
# parallel; each job's output goes to .ci/<job>.log.
#
#   scripts/ci.sh            every job
#   scripts/ci.sh go lint    only those jobs (commits go lint scripts dashboard build)
#
# Commit messages are checked from origin/main to HEAD (just HEAD when they
# match). golangci-lint runs in its pinned Docker image when it isn't installed.
set -eu
# Only this repository is built: a go.work file in a parent folder is ignored.
export GOWORK=off
cd "$(dirname "$0")/.."
LINT_VERSION=v2.14.0 # same as ci.yml
VERSION=${VERSION:-dev-$(git rev-parse HEAD)}

commits() {
	base=$(git rev-parse -q --verify origin/main || true)
	if [ -z "$base" ] || [ "$base" = "$(git rev-parse HEAD)" ] || ! git merge-base --is-ancestor "$base" HEAD; then
		base=HEAD~1
	fi
	tools/check-commit-msg.sh --range "$base..HEAD"
}
go_() { make -s test; }
lint() {
	if command -v golangci-lint >/dev/null && golangci-lint --version | grep -q "${LINT_VERSION#v}"; then
		golangci-lint run ./...
	else
		cache=${XDG_CACHE_HOME:-$HOME/.cache}/tintype-ci-lint && mkdir -p "$cache"
		docker run --rm -u "$(id -u):$(id -g)" -e HOME=/cache -e GOCACHE=/cache/go -e GOMODCACHE=/cache/mod \
			-e GOLANGCI_LINT_CACHE=/cache/lint -v "$cache":/cache -v "$PWD":/src -w /src \
			"golangci/golangci-lint:$LINT_VERSION" golangci-lint run ./...
	fi
}
# The Pi-side install scripts: syntax check, and shellcheck when it is installed; then the
# security report's test with a sample journal and the cert installer's test with a test CA.
scripts() {
	set -- deploy/pi/install.sh deploy/pi/extras/*.sh deploy/pi/scripts/security-report deploy/pi/scripts/tintype-cert-install \
		tools/pi-run.sh tools/security-report.test.sh tools/cert-install.test.sh
	for f in "$@"; do sh -n "$f"; done
	if command -v shellcheck >/dev/null; then shellcheck -s sh "$@"; else echo "shellcheck not installed: syntax check only"; fi
	sh tools/security-report.test.sh
	sh tools/cert-install.test.sh
}
dashboard() { make -s ui-test && make -s smoke-local; }
build() {
	make -s binary VERSION="$VERSION"
	file tintype-linux-armv6 | grep -q 'ELF 32-bit LSB executable, ARM, EABI5' || { file tintype-linux-armv6; return 1; }
}

jobs=${*:-commits go lint scripts dashboard build}
mkdir -p .ci
pids=""
for j in $jobs; do
	case $j in commits | go | lint | scripts | dashboard | build) ;; *) echo "ci: unknown job $j" >&2; exit 2 ;; esac
	fn=$j; [ "$j" = go ] && fn=go_
	( $fn >".ci/$j.log" 2>&1 ) &
	pids="$pids $!:$j"
done
status=0
for p in $pids; do
	if wait "${p%%:*}"; then echo "ok    ${p#*:}"; else echo "FAIL  ${p#*:}  (.ci/${p#*:}.log)"; tail -n 15 ".ci/${p#*:}.log" | sed 's/^/      /'; status=1; fi
done
exit $status
