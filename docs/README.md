# Design documents

How tintype (and the project as a whole) decides things, in writing.

* **ADRs** ([`adr/`](adr/)), *Architecture Decision Records*: the short,
  permanent record of a decision once it's made: context, decision,
  consequences. An accepted ADR is never rewritten; a later ADR supersedes it.

Small changes need none: the commit message is enough.

This directory also holds the **cross-repository** decisions (the split into
tintype and ocellus, names, licence, release process). Camera-server
decisions live in [ocellus's design documents](https://github.com/rmsz005/pi-ocellus/tree/main/docs).

Template: [`adr/template.md`](adr/template.md).
Number files sequentially: `0022-short-title.md`.

## Index

| ADR | Decision | Status |
|---|---|---|
| [0001](adr/0001-two-projects-ocellus-and-tintype.md) | Two projects: ocellus (camera server) and tintype (the app) | Accepted |
| [0002](adr/0002-fit-a-pi-zero.md) | Every feature fits a Pi Zero W's budget | Accepted |
| [0003](adr/0003-go-modules-with-one-job.md) | Go, one binary, modules with one job; the settings store announces changes | Accepted |
| [0004](adr/0004-dashboard-es-modules-no-build.md) | The dashboard: plain ES modules, an event bus, no build step, phone first | Accepted |
| [0005](adr/0005-live-video-through-mediamtx.md) | Live video through mediamtx, pulled on demand | Superseded by 0013 |
| [0006](adr/0006-conventional-commits-and-release-please.md) | Conventional Commits, release-please, one version per repository | Accepted |
| [0007](adr/0007-apache-2-licence.md) | Apache-2.0 for ocellus and tintype; DCO sign-off | Accepted |
| [0008](adr/0008-rename-camctl-to-tintype.md) | Rename camctl to tintype; data in /var/lib/tintype | Accepted |
| [0009](adr/0009-settings-are-saved-explicitly.md) | Settings are saved explicitly, confirmed and verified | Accepted (amended by 0016) |
| [0010](adr/0010-schedule-periods-and-profiles.md) | Schedule periods and named camera profiles | Accepted |
| [0011](adr/0011-dashboard-in-four-tabs.md) | The dashboard in four tabs: Live, Photos, Timelapse, Settings | Accepted (amended by 0012) |
| [0012](adr/0012-dashboard-as-mocked-up.md) | The dashboard as mocked up: settings pages, lock in the profile, period sheet | Accepted |
| [0013](adr/0013-live-video-as-mp4-from-tintype.md) | Live video as fragmented MP4 from tintype; mediamtx dropped | Accepted |
| [0014](adr/0014-presets-with-preview-photos.md) | Camera profile presets, picked from preview photos | Accepted (amended by 0015) |
| [0015](adr/0015-look-picker.md) | The look picker: one viewer, a shared zone, a compare divider | Accepted |
| [0016](adr/0016-live-quality-from-the-live-tab.md) | Live quality from the Live tab, applied at once | Accepted |
| [0017](adr/0017-hq-timelapse-from-photo-frames.md) | HQ timelapse video, put together from one frame per photo | Accepted |
| [0018](adr/0018-https-with-a-local-certificate-authority.md) | HTTPS with tintype's own certificate authority | Accepted |
| [0019](adr/0019-release-from-the-mac-with-reproducible-builds.md) | Releasing from the Mac, with reproducible builds | Accepted |
| [0020](adr/0020-an-address-for-every-screen.md) | An address for every screen | Accepted |
| [0021](adr/0021-log-priorities.md) | Log with sd-daemon priority prefixes | Accepted |

