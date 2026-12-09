# 0020. An address for every screen

* Status: Accepted
* Date: 2026-10-03
* Supersedes: the `#tab` addresses of RFD 0006

## Context

The dashboard's address only named the tab (`#photos`). Opening a photo or
the timelapse player didn't change it, so they couldn't be bookmarked,
reloaded or sent as a link, and Back left the page instead of closing them.
The owner wanted addresses like a photo app's. Old `#` links didn't need to
keep working: there's one user.

## Decision

* Clean paths, with the history API: `/live`, `/photos`, `/photos/<day>`,
  `/photos?show=<filter>`, `/timelapse`, `/settings/<page>`, and two
  screens over the others: the viewer `/photo/<name>` and the player
  `/play/<range>[?at=<photo>]` (range: `last-24h`, `last-7-days`, `all` or a
  day).
* Moving within a screen (the next photo, another range, the player's
  position when paused) updates the address without a history entry, so
  Back closes the viewer or player. Closing one opened from a link goes to
  Photos.
* tintype serves the page for these addresses; files and the API keep
  theirs (`/photos/<name>.jpg`, `/api/…`). Assets are referenced by
  absolute paths.
* Share (viewer, player) uses the share sheet on phones (HTTPS), else
  copies the link. A link to a deleted photo says so.

## Consequences

* Links work wherever the Pi is reachable (the home network); sharing
  outside needs remote access, a separate decision.
