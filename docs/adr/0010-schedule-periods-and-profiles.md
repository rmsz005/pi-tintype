# 0010. Schedule periods and named camera profiles

* Status: Accepted
* Date: 2026-10-02

## Decision

As proposed in RFD 0005, with the owner's answers (live view and manual
photos follow the active period's profile; same schedule every day; at most
5 periods), and these implementation choices:

* **Profiles** hold `look`, `lock`, `photo` (quality) and `lens` (focus
  motor). **Shared by all profiles:** framing (zoom and flips: a timelapse
  needs a stable frame, and flips restart the camera), live view settings,
  the colour profile (tuning file) and the focus box. At most 8 profiles.
* **Periods** are `[start, end)` with a profile, photos on/off, an interval
  counted from the period's start, and a darkness threshold. Validated: no
  overlaps, a whole-day period must be the only one. Time outside every
  period uses `defaultProfile` and takes no photos.
* **The camera service** keeps ocellus on the profile in force: it applies
  the difference at every period boundary, before every photo, and after
  every settings change, and sends `profile=<name>` so ocellus starts from
  that profile's last good exposure (ocellus RFD 0003).
* **Photos record their profile**; the exposure and focus checks only
  compare photos of the same profile.
* **The API replaces `profiles` and `periods` as a whole** when they're in a
  PATCH (JSON merging would keep deleted profiles and stale period fields).
  The old `look`/`lock`/`photo`/`timelapse` keys are not accepted any more:
  the dashboard is the only client and ships with the server.
* **Migration:** an old settings file becomes profile `default` and
  equivalent periods (kept as `settings.json.pre-profiles`). Undo of changes
  recorded before the migration no longer applies (their paths are gone).
* The **24-hour bar** is a view with a per-period editor below it; dragging
  boundaries on the bar itself is left for later.
