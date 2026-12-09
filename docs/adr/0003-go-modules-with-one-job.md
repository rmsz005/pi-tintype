# 0003. Go, one binary, modules with one job; the settings store announces changes

* Status: Accepted
* Date: 2026-10-02

## Context

The app grew as a single flat Go package where HTTP handlers mixed camera,
settings and timelapse logic. Adding features meant touching everything.

## Decision

* Go, cross-compiled to one static binary for ARMv6.
* `cmd/camctl` (to become `cmd/tintype`, RFD 0004) only wires parts together; each `internal/` package has one
  job: `settings` (model, validation, atomic store, history, undo), `camd`
  (protocol client), `camera` (keeps the camera in line with the settings),
  `photos` (library on disk, focus and exposure checks), `timelapse`
  (schedule only), `live`, `dashboards`, `host`, and `api` (the only package
  that knows HTTP).
* Dependencies only point down (api → services → protocol client / settings).
* The settings store is the single source of truth: every change is
  validated, saved atomically, recorded (who, old → new) and announced to
  subscribers, which apply it; nobody pushes settings around by hand.

## Consequences

* Parts are testable alone (fake camera, fake camd socket).
* New behaviour that reacts to settings subscribes instead of being wired
  into handlers.
* Every change is attributable and undoable.
