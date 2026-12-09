# 0008. Rename camctl to tintype; data in /var/lib/tintype

* Status: Accepted
* Date: 2026-10-02

## Decision

* Binary `/usr/local/bin/tintype`, service `tintype.service`, Go module
  `github.com/rmsz005/pi-tintype`, entry point `cmd/tintype`, release asset
  `tintype-linux-armv6`.
* Data (settings, change history, photos) in `/var/lib/tintype` (the
  filesystem convention for program state; `StateDirectory=` in the unit),
  not in `/opt`.
* The ocellus client package is `internal/ocellus`; it connects to
  `/run/ocellus/ocellus.sock` and falls back to camd's old socket and focus
  images, so tintype also works with an ocellus from before its rename.
* `/api/state` reports `versions.tintype` and `versions.ocellus`.

## Migration

On start, tintype moves `settings.json`, `settings.history.json` and
`photos/` from `/opt/camctl` to its data paths if they aren't there yet (same
filesystem, so renames; never overwrites). `make install` disables
`camctl.service`. Roll back by moving the three back and re-enabling
`camctl.service`.

## Consequences

`/opt/camctl` keeps only the old binaries and can be deleted once the new
install has run for a while.
