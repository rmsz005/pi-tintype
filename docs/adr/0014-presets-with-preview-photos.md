# 0014. Camera profile presets, picked from preview photos

* Status: Accepted
* Date: 2026-10-02

## Context

Tuning a profile by sliders is guesswork; the owner tuned the day and night
profiles by picking from contact sheets of real photos (round 1, then a
round 2 around the pick). That works for everyone, not just for this setup.

## Decision

* tintype ships nine **presets** (`internal/presets`): Natural, Crisp,
  Punchy, Vivid, Soft, Bright, Moody, Black & white, Infrared. A preset sets
  only the four everyday controls (contrast, colour, sharpness, EV); the
  profile's exposure lock, white balance and the rest are kept.
* **Preview photos:** the profile editor's Presets sheet takes one full-
  resolution photo per preset of the camera's current view, with the
  profile's other settings (about 20 s for all nine on a Pi Zero), and shows
  them as a contact sheet: whole frame, or the focus spot at 100%. The latest
  set is kept in `/var/lib/tintype/previews` and survives restarts.
* While previews are taken, the camera service holds its settings lock and
  the live view shows each look; the camera is put back afterwards. Runs are
  refused within a minute of a timelapse photo. The profile name isn't sent
  to ocellus, so its exposure memory per profile isn't touched.
* Picking a preset puts its values in the draft: review and save as usual
  (ADR 0009).
* Needed ocellus #4 fixed (a photo right after SET used the old settings).

## Consequences

Looks are chosen by eye, on the user's own scene. Taking previews costs ~20 s
of camera time and ~10 MB on the SD card.
