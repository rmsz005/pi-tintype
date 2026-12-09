# 0016. Live quality from the Live tab, applied at once

* Status: Accepted
* Date: 2026-10-03
* Amends: [0009](0009-settings-are-saved-explicitly.md)

## Context

The live resolution (Standard 1280×960 or High 1440×1088) was only in
Settings, where every change waits for Review & save (ADR 0009). It is
something you choose while watching, and judge by looking at the picture, so
the owner wanted it on the Live tab. Video players solve this with a quality
menu over the video that switches at once.

## Decision

* A **quality chip** on the live video (`960p` or `1088p`), next to Frame,
  Stop and Full screen, also in full screen. It opens a menu of the two
  sizes, the current one ticked.
* A pick is **saved at once**, not drafted: an exception to ADR 0009, for the
  live resolution only. It's harmless (no photo or timelapse changes),
  undone in one tap (the change notice has Undo, and it's in the change
  history like any other) and judged by eye, which a Review dialog can't help
  with. Settings keeps the same control, under Review & save as before.
* It's **one setting for every viewer**: the camera makes one live stream.
  The menu says so. A size per viewer would need two encoder streams on the
  Pi.
* When the picture size changes, tintype **ends each live stream** (a new
  size needs a new MP4 initialization segment) and the players reconnect at
  once, showing "Switching to 1088p…" meanwhile.

## Consequences

* Another dashboard sees the change notice with Undo, as with any change.
* Further exceptions to ADR 0009 need the same case: harmless, instantly
  reversible, judged by watching.
