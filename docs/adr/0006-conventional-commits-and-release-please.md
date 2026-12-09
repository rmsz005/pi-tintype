# 0006. Conventional Commits, release-please, one version per repository

* Status: Accepted
* Date: 2026-10-02

## Context

Releases were first cut by hand-pushed tags, with free-form commit messages.
The goal is the current mainstream practice for open-source projects:
versions and changelogs derived from the history, and signed, attributable
commits.

## Decision

* Commit messages follow Conventional Commits (`feat`, `fix`, `perf`,
  `refactor`, `docs`, `test`, `build`, `ci`, `chore`, `revert`, `style`),
  checked in CI and by a local hook.
* release-please keeps a release PR with the next SemVer version and the
  CHANGELOG; merging it publishes the release, and CI attaches the ARMv6
  binaries and `SHA256SUMS`. It runs with a fine-grained token so CI also
  runs on its PRs.
* One version per repository (ocellus and tintype version independently;
  compatibility via ocellus's protocol version). Within a repository, scopes
  in commit messages keep the changelog readable per area.
* Commits are signed (SSH) with the personal identity.

## Consequences

* No manual version decisions; changelogs come for free.
* Commit messages must be written with care: they become the changelog.
* Releases are deployed from the LAN (`make deploy-release`); GitHub can't
  reach the Pis.

## Amendment, 2026-10-10: release-please runs locally

GitHub Actions' free minutes ran out in October and the owner won't pay for
more, so every workflow is manual-only and CI runs locally (`make ci`). The
decision stands; only where it runs changes: `make release` runs
release-please's CLI through GitHub's API (release PR, tag, GitHub release)
and attaches the locally built binary and `SHA256SUMS` with `gh release
upload`. Release PRs no longer get CI on GitHub, so `make release` runs
`make ci` first. The `RELEASE_PLEASE_TOKEN` secret is no longer needed.
