# 0021. Log with sd-daemon priority prefixes

* Status: Accepted
* Date: 2026-10-10

## Context

tintype wrote every line with the standard `log` package, so under systemd
the journal stored them all at one priority (`info`): `journalctl -u tintype
-p err` found nothing and a failed photo looked like a routine message.
ocellus solved this in its ADR 0010; both programs should
behave alike.

## Decision

* `internal/sdlog` is the only way to log: `Errorf`, `Warnf`, `Infof` and
  `Fatalf` (error, then exit 1, like `log.Fatalf`). It writes `<3>` (error),
  `<4>` (warning) or `<6>` (info) at the start of every line (the sd-daemon
  stderr convention; journald reads it), through the standard `log` package.
* Levels: error is a real failure (photo, upload, camera/ocellus, I/O or
  hook failure, fatal start-up error); warning is something recovered from or
  expected to heal (a retry, a reconnect, a skipped optional step, an
  incompatible but running ocellus); info is the rest.
* Message text does not change, so existing greps keep working. Unlike
  ocellus, tintype has no `ERROR:` label: its messages already start with a
  module name and nothing greps for the label.
* Prefixes are on only when stderr is not a terminal (decided once at
  start-up), so a manual run stays readable.
* `main` keeps `log.SetFlags(0)`: journald adds timestamps, and a timestamp
  before the prefix would hide it.
* The unit sets `SyslogLevelPrefix=true` (the default) explicitly; it must
  never be `false`.
* New code uses `sdlog`, not `log.Printf`.

## Consequences

* `journalctl -u tintype -p warning` shows what needs attention; the Pi
  health metrics (`deploy/pi/monitoring/pi-health`) now count real errors
  and warnings.
* A line piped through something other than journald (a log file) carries
  the `<n>` prefix; only a terminal is detected.
* Nothing parses tintype's stderr.
