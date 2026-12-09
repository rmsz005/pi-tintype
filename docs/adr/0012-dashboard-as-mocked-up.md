# 0012. The dashboard as mocked up

* Status: Accepted
* Date: 2026-10-02
* Amends: [0011](0011-dashboard-in-four-tabs.md)

## Context

The first build of the four tabs (ADR 0011) drifted from the agreed mockup:
Settings was a page of cards, periods expanded inline, the exposure lock had
its own card, and the Live tab's photo strip scrolled sideways. The owner
asked for the mockup.

## Decision

* **Settings** is a list of pages (Camera profiles, Camera & live view,
  Pi & system, Change history, Open dashboards), each with a one-line
  summary; `#settings/<page>` opens one. Phones show the list or a page;
  wide screens show both.
* The **profile page** is titled with the profile and when it's used. It
  holds Exposure *Auto / Locked*: locking measures the light now, so it's
  offered for the profile in force (an immediate action, as before);
  another profile can only be unlocked (an ordinary edit). Four everyday
  controls; "More settings (7)" opens the rest and names the changed ones.
* **Timelapse**: periods open in a sheet (Cancel restores the period, Done
  keeps the edit in the draft); health is four tiles (last photo, storage
  days, exposure check, focus check; the checks open their graph); the
  profiles in use are chips linking to their page.
* **Photos**: a Select button, a "Play timelapse" card, square tiles (four
  a row on phones), a date scrubber on the right edge.
* **Live**: latest photos as a vertical grid; status line "night profile
  until 18:00 · last photo 16:50 · checks OK".
* IBM Plex Sans and Mono, served by the Pi (60 KB, SIL OFL).
* "The Pi isn't answering" only after 15 s of failed polls; failures are
  retried after 3 s instead of backing off for a minute.

## Consequences

The dashboard matches what was agreed. The exposure lock has one home, next
to the settings it freezes.
