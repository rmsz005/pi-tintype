# 0013. Live video as fragmented MP4 from tintype; mediamtx dropped

* Status: Accepted
* Date: 2026-10-02
* Supersedes: [0005](0005-live-video-through-mediamtx.md)

## Context

Live view went camera → ocellus (H.264) → tintype (RTSP) → mediamtx →
WebRTC. With one viewer the Pi Zero was 76% busy; mediamtx alone took 43%
of the CPU and 32 MB of RAM (24 MB even when idle), most of it encrypting
every packet, as WebRTC requires.

## Decision

* tintype serves live video itself, as **fragmented MP4 over plain HTTP**
  (`/api/live.mp4`, one fragment per frame), played with Media Source
  Extensions (ManagedMediaSource on iPhones). The camera's H.264 is passed
  through untouched; only a few dozen bytes of boxes are added per frame,
  by a small hand-written muxer that reuses its buffer.
* One reader of ocellus's stream feeds every viewer; a slow viewer skips to
  the next keyframe instead of holding the others back.
* The browser plays ~0.5 s behind the newest frame and steers with the
  playback rate. A frame is sent when the next one arrives, so its duration
  is exact (otherwise MSE stalls on gaps and drops overlapping frames).
* RTSP for VLC and NVRs: served by tintype on :8554 (RTP over TCP).
* mediamtx is disabled on install; its files stay in /opt/mediamtx.

## Measurements (Pi Zero W, 1280×960 at 8 fps, 30 s averages)

| | WebRTC via mediamtx | MP4 from tintype |
|---|---|---|
| whole system busy, 1 viewer | 76.5% | 23.0% |
| tintype + mediamtx CPU | 12.3% + 43.4% | 5.3% |
| 2 viewers: system busy | (not measured) | 29.3% |
| RAM (mediamtx RSS) | 32 MB (24 MB idle) | 0 |
| first frame after Start | 1.7 s | 1.1 s |
| frames shown / s (camera sends ~7.5) | 7.4 | 7.1 |
| delay behind the camera | ~0.2–0.4 s | ~0.6–0.8 s (0.5 s cushion + 1 frame) |

## Consequences

* A third of the CPU and 24 MB of RAM back, one daemon less to install.
* About half a second more delay; acceptable for this camera.
* Browsers without Media Source Extensions (iPhones before iOS 17.1) get no
  live view in the dashboard; RTSP still works for them.
* Rollback: `systemctl enable --now mediamtx` and an older tintype.
