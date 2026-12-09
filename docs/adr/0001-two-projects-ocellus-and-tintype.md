# 0001. Two projects: ocellus (camera server) and tintype (the app)

* Status: Accepted
* Date: 2026-10-02

## Context

The code started as one repository for one camera (one timelapse). The
camera daemon (camd) turned out to be useful on its own: one shared camera
pipeline, fast full-resolution stills, focus assist, light enough for a Pi
Zero. The plan is several Pis in different roles (timelapse, handheld, CCTV),
and to publish what's built as open source that others can combine with
their own tools. Nothing in the code is specific to growing plants.

## Decision

* **ocellus** (repository `rmsz005/pi-ocellus`): the camera server. Knows nothing
  about the app; useful alone; its protocol is versioned and documented.
* **tintype** (repository `rmsz005/pi-tintype`): the browser camera app
  (dashboard, live view, photos, timelapse, focus assist UI). Talks to ocellus
  only through its public protocol, like any other client.
* Each repository has its own history, CI, versions and releases. camd's
  history moved to ocellus with it.
* Names: an *ocellus* is the small, simple eye insects have next to their main
  eyes; *tintypes* made photography fast and cheap for everyone in the 1850s.
  Both were nearly unused on GitHub.

## Consequences

* ocellus can be adopted on its own (and needs standard endpoints to shine:
  ocellus RFD 0001).
* Changes that span both need two pull requests and a protocol that stays
  compatible; tintype checks the protocol version on connect and warns on a
  mismatch.
* Wording stays use-case neutral.
