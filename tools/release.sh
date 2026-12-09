#!/bin/sh
# make release: makes and ships the pending release from here, with no
# GitHub Actions (maintainer, 2026-10-10: local CI first, workflows manual-only).
# release-please runs locally through GitHub's API: it opens the release PR
# and, once that is merged, tags it and creates the GitHub release. The
# binary is built here from a fresh copy of the tag (reproducible), attached
# to the release with its SHA256SUMS, installed, and checked end to end.
# `make release-check` then confirms the Pi runs exactly the published binary.
#
#   1. main is clean, pushed, and passes the tests;
#   2. release-please (local) brings the release PR up to date with it;
#   3. merge it; release-please tags it and creates the release;
#   4. build from the tag, attach the binary, install, end-to-end checks.
set -eu
REPO=${REPO:-rmsz005/pi-tintype}
# release-please's CLI, pinned (the action v5.0.0 ran release-please 17).
rp() {
	npx -y release-please@17.11.1 "$@" --token="$(gh auth token)" --repo-url="$REPO" \
		--target-branch=main --config-file=release-please-config.json --manifest-file=.release-please-manifest.json
}
die() { echo "release: $*" >&2; exit 1; }
waitfor() { # seconds, description, command...
	t=$1 what=$2; shift 2
	i=0; until "$@" >/dev/null 2>&1; do
		i=$((i + 5)); [ $i -le "$t" ] || die "gave up waiting for $what"
		sleep 5
	done
}

[ -z "$(git status --porcelain)" ] || die "commit or stash your changes first"
[ "$(git branch --show-current)" = main ] || die "not on main"
git fetch -q origin main
[ "$(git rev-parse HEAD)" = "$(git rev-parse origin/main)" ] || die "HEAD isn't origin/main: push (or pull) first"
head=$(git rev-parse HEAD)

echo "release: checks (make ci: every CI job)"
make -s ci

# The release PR must include HEAD: its branch is main plus the version bump.
pr_ready() {
	n=$(gh pr list -R "$REPO" --label "autorelease: pending" --json number -q '.[0].number // empty')
	[ -n "$n" ] || return 1
	parent=$(gh pr view "$n" -R "$REPO" --json commits -q '.commits[-1].oid' | xargs -I{} gh api "repos/$REPO/commits/{}" -q '.parents[0].sha')
	[ "$parent" = "$head" ]
}
echo "release: release-please: updating the release PR"
rp release-pr >/dev/null
echo "release: waiting for the release PR to include $(git rev-parse --short HEAD)"
waitfor 60 "the release PR" pr_ready
n=$(gh pr list -R "$REPO" --label "autorelease: pending" --json number -q '.[0].number')
title=$(gh pr view "$n" -R "$REPO" --json title -q .title)
version="v${title##* }"
case "$version" in v[0-9]*.[0-9]*.[0-9]*) ;; *) die "can't read the version from \"$title\"" ;; esac
echo "release: merging #$n, $title"
gh pr merge "$n" -R "$REPO" --squash
git pull -q --ff-only origin main # the release commit, so the next push needs no pull
echo "release: release-please: tagging $version and creating the release"
rp github-release >/dev/null
echo "release: waiting for the tag $version"
waitfor 60 "the tag $version" sh -c "git ls-remote --exit-code --tags origin refs/tags/$version"
git fetch -q --tags origin # local tags current (git describe, release-check)

# The tag's commit alone, without tags, as actions/checkout fetches it: the
# same build info, so the same bytes as CI's build.
dir=.release/$version
rm -rf "$dir" && mkdir -p "$dir"
src=$(mktemp -d)
trap 'rm -rf "$src"' EXIT
git -C "$src" init -q
git -C "$src" fetch -q --depth 1 "$(git remote get-url origin)" "refs/tags/$version"
git -C "$src" checkout -q FETCH_HEAD
make -s -C "$src" binary VERSION="$version"
mv "$src/tintype-linux-armv6" "$dir/"
(cd "$dir" && shasum -a 256 tintype-linux-armv6 > SHA256SUMS.local)
echo "release: built $version: $(cut -c1-16 "$dir/SHA256SUMS.local")…"
cp "$dir/SHA256SUMS.local" "$dir/SHA256SUMS"
gh release upload "$version" -R "$REPO" --clobber "$dir/tintype-linux-armv6" "$dir/SHA256SUMS" "$src/THIRD_PARTY_NOTICES.md"
echo "release: attached tintype-linux-armv6, SHA256SUMS and THIRD_PARTY_NOTICES.md to $version"

# RELEASE_PRE_INSTALL: an optional command run just before the install, which
# restarts the service (for example: wait for a quiet moment between photos).
if [ -n "${RELEASE_PRE_INSTALL:-}" ]; then echo "release: pre-install: $RELEASE_PRE_INSTALL"; sh -c "$RELEASE_PRE_INSTALL"; fi
make -s install TINTYPE_BIN="$dir/tintype-linux-armv6"
make -s e2e
echo "release: $version is published and on the Pi; make release-check VERSION=$version confirms the Pi runs the published binary."
