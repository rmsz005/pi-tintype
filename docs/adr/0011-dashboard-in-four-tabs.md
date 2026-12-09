# 0011. The dashboard in four tabs

* Status: Accepted
* Date: 2026-10-02

## Context

The dashboard was one long page mixing health, live view, focus assist, the
schedule, the exposure lock, every camera setting, the gallery and a global
Save bar. The owner found it cluttered and overwhelming.

## Decision

* Four tabs with one question each: **Live** (home), **Photos**,
  **Timelapse**, **Settings**. Bottom tab bar on phones, side rail from
  900 px. The URL hash names the tab.
* Live: video with the profile and exposure on it, one status line that
  expands into the Pi's numbers, big actions, the latest photos.
* Photos: the library; the timelapse player opens from it. While selecting
  on a phone, the action bar takes the tab bar's place.
* Timelapse: the day bar with periods as compact rows that open into their
  editor, health, the exposure lock.
* Settings: profiles as chips with four everyday controls; the rest under
  "More profile settings", whose title names any changed from the default;
  camera and live view; Pi and system.
* Leaving Live stops live view and focus assist (ADR 0002).
* ADR 0009 holds: one draft, one reviewed and verified save. The Save bar
  only appears on Timelapse and Settings while there are unsaved edits, and
  the tabs holding edits carry a dot.
* Dark only, amber accent.

## Consequences

* Each subject has one home; health stays one line until something is wrong.
* Element ids are unchanged, so the modules and test tools kept working;
  tests open the tab they exercise.
* Light theme and a multi-Pi switcher are left for later.
