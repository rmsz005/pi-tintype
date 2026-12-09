# 0019. Releasing from the Mac, with reproducible builds

* Status: Accepted
* Date: 2026-10-03

## Context

The Pi runs official releases: release-please tags them, CI builds the
binary, `make deploy-release` downloads and installs it. Every release
waited about 5 minutes on GitHub: CI on the release PR, then the release
build, then the upload. The owner wanted that time back, done properly.

Both builds turned out to be reproducible: built on the Mac from a fresh
copy of the tag fetched the way `actions/checkout` fetches it (the commit
alone, no tags), tintype v0.17.0 and ocellus v0.5.0 came out byte-for-byte
identical to the published binaries. Go records the commit and whether the
tree was modified, and no tag when none was fetched; ocellus is built in
the same Debian clang image against the same sysroot.

## Decision

* `make release` (in each repo): main clean, pushed and passing
  `make test`; wait until the release PR includes the latest commit; merge
  it; wait for the tag; build the tag here from a fresh copy; install it on
  the Pi; run the end-to-end checks.
* The release itself doesn't change: release-please names and tags it, CI
  builds and publishes the binary and SHA256SUMS. Nothing built on the Mac
  is uploaded.
* `make release-check VERSION=…` confirms the Pi runs exactly the
  published binary. A mismatch means a toolchain drifted (Go version, or
  ocellus's cross-compiler image): install the published binary with
  `make deploy-release` and refresh the toolchain.
* The release PR is merged without waiting for its own CI run: the same
  code ran the tests locally, CI still runs on `main` and in the release
  build, and `release-check` fails if the release build didn't publish.

## Consequences

* A release reaches the Pi in about a minute and a half instead of about
  six.
* The Mac's Go must match `go.mod`'s version, and ocellus's cross-compiler
  image must match CI's; `release-check` catches either drifting.
