# 0009. Settings are saved explicitly, confirmed and verified

* Status: Accepted
* Date: 2026-10-02

## Context

Settings used to be saved and applied the moment a control changed. A finger
scrolling past sliders on a phone changed exposure, contrast and saturation
without anyone noticing, and the timelapse photos came out washed out. Scroll
protection and Undo helped, but the owner wants no setting to reach the Pi
without an explicit decision, and proof that it arrived.

## Decision

* Every settings control (picture, advanced, colour profile, zoom, timelapse
  schedule, "reset to defaults") edits a **local draft**. Edited rows are
  marked "unsaved"; a Save bar shows how many edits are waiting.
* **Save** is enabled only when the draft differs from the saved settings. It
  opens a dialog listing each change (old → new, flagged if the value was
  changed on another device meanwhile). Confirming sends the draft as **one**
  change.
* The dialog then reports the Pi's answer: saved (with the change number),
  **applied** by each part concerned (the camera, the timelapse schedule; an
  error is shown with its reason, the change stays saved), and a **read-back**
  of the settings proving every value persisted as sent. "Undo this save" is
  offered. Discard drops the draft; leaving the page with unsaved edits asks
  first.
* The server reports how each subscriber applied a change (`applied` in the
  reply).
* Not settings edits, so still immediate: moving the focus box (a measuring
  tool; it must take effect for the next reading), the exposure Lock/Unlock
  actions (they take a photo), and Undo (itself an explicit action).

## Consequences

* No accidental changes; every change is deliberate, reviewed and verified.
* The live view no longer previews a slider while it moves: the effect shows
  after Save. A "preview without saving" mode can be added if that's missed.
