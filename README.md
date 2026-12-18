<div align="center">

# tintype

**A camera you run from a browser, made for a Raspberry Pi Zero.** Live view, 5 MP photos with a proper library, scheduled timelapse with day and night profiles, and a focus assist that reads the full-resolution sensor. One Go binary, no database, no relay daemon.

[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)
[![Release](https://img.shields.io/github/v/release/rmsz005/pi-tintype?include_prereleases&sort=semver)](https://github.com/rmsz005/pi-tintype/releases)
[![CI](https://img.shields.io/github/actions/workflow/status/rmsz005/pi-tintype/ci.yml?branch=main&label=CI)](https://github.com/rmsz005/pi-tintype/actions/workflows/ci.yml)
[![Go](https://img.shields.io/github/go-mod/go-version/rmsz005/pi-tintype)](go.mod)
[![Raspberry Pi Zero W](https://img.shields.io/badge/Raspberry%20Pi-Zero%20W%20%7C%20Zero%202%20W%20%7C%203%20%7C%204-c51a4a.svg)](#requirements)
[![PRs welcome](https://img.shields.io/badge/PRs-welcome-brightgreen.svg)](CONTRIBUTING.md)

[Features](#features) ·
[Screenshots](#screenshots) ·
[Quick start](#quick-start) ·
[Configuration](#configuration) ·
[Benchmarks](#benchmarks) ·
[Architecture](#how-it-fits-together) ·
[FAQ](#faq) ·
[Docs](#documentation) ·
[Contributing](#contributing)

<img src="docs/img/photos.png" alt="tintype's Photos tab: a library grouped by day, with a play-timelapse banner and filters" width="900">

<sub>The Photos tab, on demo photos (a drawn seedling on a window sill, made for this README).</sub>

</div>

The whole Pi is 5% busy at rest and 22% busy while you watch.

*Tintypes (1850s) made photography fast and cheap for everyone.*

tintype is the app; **[ocellus](https://github.com/rmsz005/pi-ocellus)** (its own
repository) is the camera server underneath, the only process that touches the
camera. They talk over a small, versioned socket protocol and are released
separately. You need both.

## Features

* :video_camera: **Live view** about half a second behind the camera, over plain HTTP as
  MP4, and over **RTSP** for VLC, NVRs and ffmpeg. Pinch, scroll or draw a box to frame part
  of the scene.
* :framed_picture: **A photo library** grouped by day, with filters, a date scrubber, select to
  favourite, archive or delete, and a swipeable full-size viewer.
* :alarm_clock: **Scheduled timelapse** with up to 5 periods a day, each with its own
  camera profile (say *day*, and *night* for infrared) and interval. The camera wakes 4 s
  before each photo.
* :mag: **Focus assist** that reads the full-resolution sensor, twice a second.
* :seedling: **Plant tracking:** start a planting and its "Day N" is stamped on the picture.
* :art: **Looks as real photos of your scene:** pick a preset by swiping through previews of
  your own picture and compare two with a divider.
* :floppy_disk: **Safe settings:** nothing reaches the camera until you review it and press
  Save; every change can be undone from the change history.
* :package: **No database, no build step in the dashboard:** one Go binary, plain HTML,
  CSS and ES modules, about 200 kB of dashboard served from the binary.

## Screenshots

On demo photos: a seedling drawn for this README, no real camera involved.

| Timelapse player | Settings |
|---|---|
| ![Timelapse tab with the player, speed and range controls](docs/img/timelapse.png) | ![Settings tab with camera profile controls](docs/img/settings.png) |

<div align="center">
<img src="docs/img/phone-photos.png" alt="The Photos tab on a phone" width="260">
<br><sub>The same dashboard on a phone: a bar of tabs at the bottom.</sub>
</div>

These captures come from a local tintype run with no camera attached, so the
Live tab, which needs ocellus, is not shown.

## Requirements

* A **Raspberry Pi Zero W or Zero 2 W** (also fine on a Pi 3 or 4; not a Pi 5,
  which has no hardware H.264 encoder) with **Raspberry Pi OS or Debian
  trixie** and a 6.x kernel.
* A **camera module** on the CSI port: Camera Module v2 (IMX219), OV5647
  (also NoIR), HQ (IMX477) or Camera Module 3 (IMX708, autofocus untested).
* **Both** programs on the Pi: ocellus (camera server) and tintype (this repo).
* A browser on the same network. The dashboard has no login by default: see
  [SECURITY.md](SECURITY.md) before you put the Pi on a shared network.

## Quick start

Everything below runs **on the Pi, as root** (`sudo -i`). Nothing here builds
code: you download the programs from the GitHub release pages, on a stock
Raspberry Pi OS (trixie). Set `V` to the newest release tag of each
(`vX.Y.Z`, see the Releases page).

**1. Camera settings** (once, then reboot). In `/boot/firmware/config.txt`:
`camera_auto_detect=1`. In `/boot/firmware/cmdline.txt` add `cma=128M` to the
single line (full-resolution buffers need it).

**2. Install ocellus first.**

```sh
OC=rmsz005/pi-ocellus; V=v0.10.0        # the newest ocellus release
cd "$(mktemp -d)"
curl -fLO https://github.com/$OC/releases/download/$V/ocellus-linux-armv6
curl -fLO https://github.com/$OC/releases/download/$V/SHA256SUMS
sha256sum -c SHA256SUMS            # must say: ocellus-linux-armv6: OK
curl -fL https://github.com/$OC/archive/refs/tags/$V.tar.gz | tar xz --strip-components=1
install -m 755 ocellus-linux-armv6 /usr/local/bin/ocellus
getent group ocellus >/dev/null || groupadd --system ocellus
id -u ocellus >/dev/null 2>&1 || useradd --system --gid ocellus --no-create-home --home-dir /nonexistent --shell /usr/sbin/nologin ocellus
usermod -a -G video ocellus
install -m 644 deploy/udev/60-ocellus-dma-heap.rules /etc/udev/rules.d/
install -m 644 deploy/systemd/ocellus.service deploy/systemd/dma-heap-alias.service /etc/systemd/system/
systemctl daemon-reload && systemctl enable --now dma-heap-alias ocellus
systemctl is-active ocellus
```

**3. Install tintype.**

```sh
TT=rmsz005/pi-tintype; V=v0.41.0        # the newest tintype release
cd "$(mktemp -d)"
curl -fLO https://github.com/$TT/releases/download/$V/tintype-linux-armv6
curl -fLO https://github.com/$TT/releases/download/$V/SHA256SUMS
sha256sum -c SHA256SUMS            # must say: tintype-linux-armv6: OK
curl -fL https://github.com/$TT/archive/refs/tags/$V.tar.gz | tar xz --strip-components=1
install -m 755 tintype-linux-armv6 /usr/local/bin/tintype
sh deploy/pi/scripts/tintype-setup   # user, groups, /var/lib/tintype, /etc/tintype
for f in ocellus-restart.path ocellus-restart.service tintype-reboot.path tintype-reboot.service tintype.service; do
  install -m 644 deploy/pi/systemd/$f /etc/systemd/system/
done
systemctl daemon-reload
systemctl enable --now ocellus-restart.path tintype-reboot.path tintype
systemctl restart ocellus          # now it can write photos below /var/lib/tintype
```

**4. Open the dashboard:** `http://pi.local:8080/` (or the Pi's address,
for example `http://192.0.2.10:8080/`). Live video also plays at
`rtsp://pi.local:8554/cam`. `journalctl -u ocellus -u tintype -b` shows the
logs. To update, repeat step 2 or 3 with the new tag. Why the order, what the
setup changes and how to roll back: [sandbox units runbook](docs/runbooks/sandbox-units.md).

The optional extras in `deploy/pi/` (IPv6 firewall, network watchdog, health
metrics, backup reader) are described under "Pi setup notes" below.

## What you get

| Tab | What it does |
|---|---|
| **Live** | Live video, about half a second behind the camera, with the profile and exposure shown on it. Pinch, scroll or draw a box to **frame part of the scene** (say, just the plant); each device remembers its framing, and a double tap shows the whole picture. Take a full-resolution photo, run focus assist, or grab a snapshot. One status line says whether everything is fine and when the next photo is due; tap it for the Pi's temperature, memory and SD card. |
| **Photos** | The library, grouped by day, with filters, a date scrubber and select (one by one, by range, or a whole day) to favourite, archive or delete. A swipeable viewer opens photos you've already seen at full size instantly and fetches the next one ahead. Play any day or range as a timelapse, and save it as a video. |
| **Timelapse** | Up to 5 periods across the day, each with its own camera profile (say *day*, and *night* for infrared) and its own interval. The camera wakes 4 s before each photo, so every frame is on time and settled. Health tiles check exposure and focus against previous frames and warn when something drifts. |
| **Settings** | Camera profiles: pick a look from **presets shown as real photos of your scene** (Natural, Crisp, Vivid, Black & white, Infrared, …): swipe through them on the whole frame, the focus spot at 100% or any area you zoom to, and compare two with a divider, or tune 4 everyday controls (the rest one tap away), exposure lock for flicker-free timelapses, camera and live-view options, the Pi's health, and a change history where every change can be undone. Nothing reaches the camera until you review it and press Save, and the Pi confirms it saved, applied and read back each value. |

A tab left open in the background catches up by itself when you come back to it, and reloads itself after an update (unless you have unsaved edits).

On a desktop the tabs become a side rail, focus assist sits beside the video,
and the keyboard works too (`1`–`4` switch tabs, `L` live view, `F` focus
assist, `P` take a photo, `?` lists them):

Live video also goes out over **RTSP** (`rtsp://<pi>:8554/cam`) for VLC, NVRs
and ffmpeg.

## Configuration

The dashboard holds the camera settings. The server itself is set with flags
(or the matching environment variable, set in the unit or a drop-in). The most
common ones; `tintype -help` lists all.

| Flag | Environment | Default | What it does |
|---|---|---|---|
| `-listen` | | `:8080` | Dashboard HTTP address |
| `-https` | | `:443` | Dashboard HTTPS address (`""` = no HTTPS) |
| `-rtsp` | | `:8554` | RTSP address for live video |
| `-photos` | | `/var/lib/tintype/photos` | Photo directory |
| `-settings` | | `/var/lib/tintype/settings.json` | Settings file |
| `-token-file` | `TINTYPE_TOKEN_FILE` | none | Login token file: every change then needs it ([Login token](#login-token-optional)) |
| `-token-reads` | `TINTYPE_TOKEN_READS=1` | off | With a token file: photos and live video need it too |
| `-allowed-hosts` | `TINTYPE_ALLOWED_HOSTS` | | More host names the dashboard may be opened by |
| `-host-check` | `TINTYPE_HOST_CHECK` | `report` | Unknown host name: `report`, `enforce` or `off` |
| `-trusted-origins` | `TINTYPE_TRUSTED_ORIGINS` | | Other origins allowed to change settings (for example a reverse proxy) |
| `-s3-endpoint`, `-s3-region`, `-s3-bucket` | `AWS_ENDPOINT_URL`, `AWS_REGION`, `S3_BUCKET` | none | S3-compatible storage to copy photos to (empty = no copies) |
| `-camera-name` | `TINTYPE_CAMERA_NAME` | the host name | This camera's folder in the bucket |
| `-hook-url`, `-hook-body`, `-hook-lead` | `TINTYPE_HOOK_URL`, `TINTYPE_HOOK_BODY`, `TINTYPE_HOOK_LEAD` | none | A URL to POST to before each photo, for example to pause a fan that shakes the camera |
| `-heal` | `TINTYPE_HEAL=1` | off | Self-healing: restart ocellus, then reboot the Pi (at most once an hour) when the camera keeps failing |
| `-tls-dir`, `-tls-names`, `-tls-cert`, `-tls-key` | `TINTYPE_TLS_NAMES`, `TINTYPE_TLS_CERT`, `TINTYPE_TLS_KEY` | | HTTPS: a local certificate authority by default, or your own certificate |

Photos in S3-compatible storage use the layout in
[docs/storage-layout.md](docs/storage-layout.md); a companion app,
[darkroom](https://github.com/rmsz005/darkroom-timelapse), reads it to make
day videos.

## Benchmarks

![Benchmarks on a Raspberry Pi Zero W, before and after](docs/img/benchmarks.svg)

Raspberry Pi Zero W (one ARMv6 core at 1 GHz, 512 MB), OV5647 camera at
2592×1936 for photos and 1280×960 at 8 fps for live view, on Wi-Fi.

**Live view, one viewer** (30 s averages)

| | WebRTC via mediamtx (tintype 0.3) | MP4 from tintype (0.6) |
|---|---|---|
| Whole Pi busy | 76.5% | **22.3%** |
| mediamtx CPU | 43.4% | not needed |
| tintype CPU | 12.3% | **4.4%** |
| ocellus CPU (camera, ISP, H.264 encoder) | 7.9% | 8.2% |
| RAM: ocellus + tintype (+ mediamtx) | 62 MB | **30 MB** |
| Second viewer | – | +6% (both share one camera stream) |
| First picture after Start | 1.7 s | **0.42 s** (0.9 s from cold) |
| Frames shown per second (camera sends ~7.5) | 7.4 | 7.0 |
| Delay behind the camera | ~0.3 s | ~0.7 s |

**Focus assist** (928×768 box, nobody watching live)

| | before | now |
|---|---|---|
| Readings per second | ~1 | **2** |
| CPU per reading | 340 ms | **135 ms** |
| Wait for a full-resolution frame | 645 ms | **258 ms** |
| First reading after you tap Focus assist | – | 1.3 s |

**Photos and the dashboard**

| | before | now |
|---|---|---|
| Scheduled timelapse photo (camera idle before) | 3.3 s | **1.64 s**, on time |
| Photo with the camera already running | 2.0 s | **1.8 s** |
| Back to a photo you already viewed | ~0.7 s (thumbnail first) | **3 ms** |
| Dashboard usable after opening | | 0.2 s (15 kB once cached) |
| API replies (`/api/state`, `/api/settings`, …) | | 15–80 ms |
| Idle: whole Pi busy | | 5% |

How these were measured:

* CPU and memory: [`tools/pi-cpu.sh`](tools/pi-cpu.sh) reads each process's
  CPU time and the system's busy time from `/proc` over 30 s, while headless
  Chrome on another machine on the Wi-Fi watches live view or runs focus
  assist through the dashboard. Percentages are of the Pi's single core.
* Frame rate, first picture and photo-viewer times: measured in that browser
  (`requestVideoFrameCallback`, `performance.now()`); photo times through
  tintype's API with `curl`; ocellus's own log timings for the internals.
* Each change was measured before it was adopted. The reasoning and the raw
  numbers are in the commit messages and in [ADR 0013](docs/adr/0013-live-video-as-mp4-from-tintype.md).

What made the difference: live video packaged as MP4 over plain HTTP instead
of encrypted WebRTC, by a small hand-written muxer that allocates nothing per
frame; JPEGs on the Pi's hardware encoder kept open between frames; integer
maths where ARMv6 floating point was the bottleneck; and fewer frames queued
ahead of a full-resolution capture.

## How it fits together

```mermaid
flowchart LR
    B["Browser"] -->|"HTTP :8080"| T["tintype (Go)<br/>dashboard, settings, photos,<br/>timelapse, live video"]
    V["VLC, NVRs, ffmpeg"] -->|"RTSP :8554"| T
    T <-->|"unix socket<br/>/run/ocellus/ocellus.sock"| O["ocellus (C++)<br/>the only process that<br/>touches the camera"]
    O --> C[("Camera")]
    T -.->|"optional copies"| S3[("S3-compatible<br/>storage")]
```


* **tintype** (`cmd/`, `internal/`, `web/`): one settings file
  (`/var/lib/tintype/settings.json`, next to `photos/`) that is validated,
  saved and applied on every change; the photo library; the timelapse
  scheduler; the dashboard; live video, read from ocellus only while someone
  watches and shared by every viewer.
* **The dashboard** is plain HTML, CSS and ES modules with no build step and
  no framework, served from the binary: 200 kB of HTML, CSS and JavaScript
  (56 kB gzipped) plus 60 kB of fonts, all cached by the browser after the
  first visit. Design decisions: [ADR 0011](docs/adr/0011-dashboard-in-four-tabs.md),
  [ADR 0012](docs/adr/0012-dashboard-as-mocked-up.md).

## Layout

Each module has one job; dependencies only point down (api → services →
ocellus client / settings), never sideways or up.

| Path | What |
|---|---|
| `cmd/tintype/` | the `main`: builds the parts below and connects them; nothing else |
| `internal/settings/` | the settings model, validation, and the store (atomic saves; history and undo; tells subscribers what changed) |
| `internal/ocellus/` | client for the ocellus socket protocol, typed replies, protocol version check |
| `internal/camera/` | keeps ocellus in line with the settings, colour profiles, photos and focus readings |
| `internal/photos/` | the photo library on disk and the focus and exposure checks (doesn't know how photos are taken) |
| `internal/timelapse/` | the schedule (doesn't know cameras or HTTP) |
| `internal/presets/` | ready-made looks and their preview photos (doesn't know HTTP) |
| `internal/live/` | live video: one reader of ocellus's stream feeding browsers (fragmented MP4) and RTSP players |
| `internal/dashboards/` | registry of open dashboards (browser tabs) |
| `internal/host/` | Pi health stats |
| `internal/api/` | all of HTTP: JSON API, photo files, the dashboard's static files |
| `web/` | the dashboard: `index.html` (markup), `app.css`, `js/` (ES modules, one per part, talking through `bus.js` events; no build step) |
| `deploy/pi/systemd/` | units: tintype, net-watchdog, ipv6-firewall, watchdog.conf (ocellus ships its own) |
| `deploy/pi/scripts/` | net-watchdog, wifi-powersave-off, ipv6-firewall, and the read-only report and backup scripts for forced-command SSH keys |
| `deploy/pi/monitoring/` | optional Pi health metrics for Prometheus (node_exporter unit, `pi-health` script and timer) and a journal kept on disk (`make install-monitoring`) |

## Build from source

You need Go (the version in `go.mod`); no Pi is needed to build.

```sh
make test            # gofmt + go vet + go test
make lint            # golangci-lint (config: .golangci.yml)
make ui-test         # touch-gesture tests of the dashboard against a local tintype
make smoke-local     # the smoke test, against a local tintype
make build           # test, then cross-compile tintype (Go) for the Pi
make ci              # all of the above that CI runs, in parallel
```

ocellus itself is built, tested and released in its own repository.

### Maintainer tools

These targets log in to a Pi over `ssh` as root (`PI=root@pi`) or need push
rights on the GitHub repository. You do not need them for the quick start.

```sh
make install         # copy the binary and units to $(PI) over ssh and restart (the quick start, remotely)
make deploy          # ui-test + build + install + smoke test
make e2e             # headless-Chrome check against the real camera (focus, live view, gallery)
make deploy-release VERSION=v1.2.3  # download a release with gh, verify checksums, install on the Pi
make release         # maintainers only: ship the pending release (merge, tag, build, install, e2e)
make release-check VERSION=v1.2.3   # the Pi runs exactly the binary GitHub published
```

The browser tests find Chrome on macOS or Linux (`tools/chrome.mjs`); set
`CHROME=/path/to/chrome` to use another.

### Login token (optional)

By default anyone on your network can change settings. To ask for a login
on every change, make a strong token and point tintype at it:

```sh
(umask 077; head -c 24 /dev/urandom | base64 > /etc/tintype/token)
# in the unit or its drop-in:
Environment=TINTYPE_TOKEN_FILE=/etc/tintype/token
```

tintype refuses to start when the file is shorter than 16 characters or
other users may read it. The dashboard then asks for the token once per
browser (a cookie that lasts a year). Set `TINTYPE_TOKEN_READS=1` to need
it for photos and live view too. The browser tests read `TINTYPE_TOKEN`.

## CI & releases

CI runs on GitHub-hosted runners for pushes to `main` and for pull requests.

* **CI**: `make ci` (`scripts/ci.sh`) runs the jobs of `.github/workflows/ci.yml`
  here, in parallel: commit messages, gofmt, go vet, `go test -race`;
  golangci-lint (in its pinned Docker image if not installed); the dashboard
  touch and smoke tests against a local tintype in headless Chrome; tintype
  cross-compiled for linux/arm/v6. Logs in `.ci/<job>.log`.
* **Commit messages** (`make ci` + `.githooks/commit-msg`, enable with `make hooks`):
  every commit must follow [Conventional Commits](https://www.conventionalcommits.org)
  (`tools/check-commit-msg.sh`).
* **Releases** (maintainers; each release has `tintype-linux-armv6`, `SHA256SUMS` and `THIRD_PARTY_NOTICES.md`): `make release` (`tools/release.sh`).
  [release-please](https://github.com/googleapis/release-please)'s CLI runs
  here through GitHub's API: it reads the commit types on `main` and opens
  the release PR with the next version and the CHANGELOG; the script merges
  it, release-please tags `vX.Y.Z` and creates the GitHub release, and the
  script builds the tag (reproducible), attaches `tintype-linux-armv6` and
  `SHA256SUMS`, installs it and runs the end-to-end checks.
  `make release-check VERSION=vX.Y.Z` confirms the Pi runs the published binary.
* **Dependabot**: one grouped PR a month for Go modules and for Actions.

### Commit messages and versions

```
<type>[(scope)][!]: <description>      e.g.  fix(timelapse): skip a slot after a clock change
```

| Type | Use for | Version bump |
|---|---|---|
| `feat` | a new feature | minor (0.1.0 → 0.2.0) |
| `fix`, `perf` | a bug fix, a speed-up | patch (0.1.0 → 0.1.1) |
| `refactor`, `docs`, `test`, `build`, `ci`, `chore`, `style`, `revert` | everything else | none on their own |
| `feat!:` / `BREAKING CHANGE:` in the body | an incompatible change (settings file, ocellus protocol, deploy steps) | major (minor while below 1.0) |

Scopes in use: `api`, `dashboard`, `focus`, `timelapse`. Versions follow
[SemVer](https://semver.org); below 1.0.0, breaking changes bump the minor version.

To ship a release, after pushing to `main`:

```sh
make release                          # merge the release PR, build the tag here, install, e2e
make release-check VERSION=vX.Y.Z     # later: the Pi runs exactly the published binary
```

`make release` doesn't wait for GitHub's build (ADR 0019). It checks that
`main` is clean, pushed and passes `make test`; waits until the release PR
includes the latest commit; merges it; waits for the tag; then builds the
tag on this machine, from a fresh copy fetched the way CI fetches it, so the
binary is byte-for-byte the one CI publishes (the Go build is reproducible:
same commit, same Go version from `go.mod`). It installs it and runs
`make e2e`. GitHub still publishes the release and its binary as usual, and
`release-check` compares the two. The slow way still works:

```sh
gh pr merge <number> --squash         # tags, publishes, builds the binaries
make deploy-release VERSION=vX.Y.Z    # once the binaries are up: install it on the Pi
```

Deploys stay local: GitHub can't reach the Pi. `deploy-release` downloads the
binary with `gh`, checks `SHA256SUMS`, installs it the same way `deploy`
does (unless the Pi already runs it), runs the smoke test, and prints the
running tintype and ocellus versions.

Lint: golangci-lint runs the `standard` set (govet, staticcheck, unused,
ineffassign) plus a few cheap checks, but not `errcheck`. tintype deliberately
ignores errors from best-effort calls, and about 20 sites would need `_ =` or
real handling first: `internal/api` (response writes, `api.go`, `state.go`;
the JSON decode in `settings.go:79`), `internal/ocellus/ocellus.go` (`SetDeadline`),
`internal/camera/camera.go` (`Sscanf`), `internal/live/rtsp.go`
(`WritePacketRTP`), `internal/photos/photos.go` and
`internal/settings/settings.go` (`json.Unmarshal`), `internal/settings/store.go`
(writing `.invalid`), tests in `internal/ocellus`, `internal/photos` and
`internal/settings`,.

## Pi setup notes (not in this repo's files)

* Raspberry Pi OS / Debian trixie, a 6.x kernel, armv6 (Pi Zero). Set the
  time zone you want the photo times in (`timedatectl set-timezone …`).
* `/boot/firmware/config.txt`: `camera_auto_detect=1` (legacy `start_x=1` commented out).
* `/boot/firmware/cmdline.txt`: `cma=128M` (needed for full-resolution buffers).
  This renames the CMA dma-heap, hence `dma-heap-alias.service`.
* Wi-Fi: if the Pi knows several networks, give the one you want a higher
  `priority` in `wpa_supplicant.conf`, so it does not fall back to another.
* Pi health metrics (optional, `make install-monitoring NODE_EXPORTER=…`):
  node_exporter on `:9100` (temperature, memory, disk, load, Wi-Fi) plus
  `pi-health`, which adds every minute `pi_unit_active`,
  `pi_unit_restarts_total`, `pi_journal_lines_10m{unit,priority}` (error and
  warning lines of ocellus and tintype in the last 10 minutes) and
  `pi_throttled{flag}`. About 14 MB of memory. tintype's own numbers stay on
  `:8080/metrics`.
  The same target keeps the system journal on disk (`journal-persist`,
  `/var/lib/journal`, 64 MB at most), so a crash's logs survive the reboot;
  the size limit applies from the next boot.
* Hardware watchdog (`watchdog.conf`) and `net-watchdog` reboot the Pi if it
  hangs or loses the router for ~3 minutes; log in `/var/lib/net-watchdog/log`.
  `net-watchdog` runs without root: it exits with 10 and systemd reboots
  (`deploy/pi/systemd/net-watchdog.service`).
  Each reboot that does not bring the router back doubles the wait before the
  next one, up to 48 minutes (a reboot cannot fix a router that is down).
  `net-watchdog` pings the default route's gateway; to watch another address,
  set `GATEWAY=<address>` in `/etc/default/net-watchdog`.
* IPv6 firewall (optional, `make install-ipv6-firewall`): the dashboard and the
  live stream have no login, and a Pi often has a public IPv6 address. The
  `ipv6-firewall` unit drops new IPv6 connections on every interface except
  loopback, `tailscale0` and link-local, before the network comes up. IPv4 is
  not touched. Other trusted interfaces: `TRUSTED="tailscale0 wg0"` in
  `/etc/default/ipv6-firewall`. Undo: `ip6tables -D INPUT -j pi-in6`.
* Backup reader (optional, `make install-backup-read`): installs
  `/usr/local/sbin/tintype-backup-read`, the forced command of a read-only
  SSH key. Its default list of paths is in the script; override it in
  `/etc/default/tintype-backup-read`.
* Tailscale tag (optional): a Pi logged in as you has all your rights on the
  tailnet. An ACL tag (for example `tag:pi`) with a narrow rule limits what a
  taken-over Pi can reach. A tagged device keeps the tag only if you change
  its settings with `tailscale set`, or give `--advertise-tags=<tag>` to every
  `tailscale up`; a plain `tailscale up` asks for a new login and drops the
  tag. If a lab name the Pi calls resolves to a tailnet address the tag may
  not reach, the call fails; give the name its LAN address in `/etc/hosts`.

## Lessons learned

The camera-side lessons (encoder limits, uncached camera memory, sensor
restarts, exposure) are in the lessons-learned section of the ocellus README.

## Limits

* Early software, tested on a Pi Zero W with an OV5647 camera. Other boards and
  cameras have had little or no testing; no Raspberry Pi 5.
* Built for a network you trust. Read [SECURITY.md](SECURITY.md) before use.

## FAQ

**Do I need ocellus too?**
Yes. tintype never touches the camera; ocellus does. Install ocellus first
(quick start, step 2).

**Is there a login?**
Not by default: the dashboard is built for a network you trust. You can add a
token ([Login token](#login-token-optional)). Read [SECURITY.md](SECURITY.md)
before you put the Pi on a shared network.

**Does it work on a Pi 5, or with a USB webcam?**
No to both. The Pi 5 has no hardware H.264 encoder, and ocellus drives CSI
cameras through libcamera.

**Where do the photos go?**
To `/var/lib/tintype/photos` on the Pi. With an S3-compatible bucket
configured, they are copied there too.

**Why Go, with no database?**
One small static binary fits the Pi Zero, and a settings file plus photo files
on disk are enough. See the [ADRs](docs/adr/).

## Documentation

The [`docs/`](docs/README.md) folder holds the design documents (ADRs and
RFDs), runbooks such as the [sandbox units runbook](docs/runbooks/sandbox-units.md),
and the [storage layout](docs/storage-layout.md). Versions and what changed:
the [GitHub Releases](https://github.com/rmsz005/pi-tintype/releases) page.

## Contributing

Bug reports, ideas and pull requests are welcome. Read
[CONTRIBUTING.md](CONTRIBUTING.md) first, and follow the
[Code of Conduct](CODE_OF_CONDUCT.md).

## Security

Report vulnerabilities privately: see [SECURITY.md](SECURITY.md).

## License

[Apache License 2.0](LICENSE). Third-party licenses (Go modules, IBM Plex
fonts): [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

## Acknowledgements

Built with [ocellus](https://github.com/rmsz005/pi-ocellus) and
[libcamera](https://libcamera.org); fonts by IBM Plex; releases by
[release-please](https://github.com/googleapis/release-please).

This project was built with AI coding agents.
