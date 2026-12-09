# 0017. HQ timelapse video, put together from one frame per photo

* Status: Superseded by RFD 0013 (2026-10-08): the hardware encoder hung making these frames; players now draw previews and Save encodes in the browser
* Date: 2026-10-03
* Related: ocellus ADR 0009 (timelapse frames)

## Context

The timelapse player was a flipbook of the 426×320 thumbnails. The owner
wanted a high-quality timelapse from the full photos, from the first photo
on, without exhausting the Pi Zero (one ARMv6 core, 512 MB). Building it in
the browser would download every 2592×1936 photo (1.08 MB each, about 156 MB
per day of footage) over the Zero's Wi-Fi; rendering the whole video on the
Pi again and again would never keep up.

Benchmarks on the Pi (the comparison page of 2026-10-03), per photo:

| | Size | Per frame | Pi work | RAM |
|---|---|---|---|---|
| Hardware H.264, QP 22 | ~1620×1210 | 215 KB | 0.5 s CPU (JPEG decode) | 10 MB |
| x264 veryfast, full resolution | 2592×1936 | 128–230 KB | 5 s CPU | 61 MB |
| x264, frames coded from the previous | 2592×1936 | −25% | 11 s CPU | 108 MB |

The hardware encoder takes at most about 1920×1088 worth of macroblocks;
~1620×1210 is the largest whole 4:3 picture in that. At equal size it kept
more soil and leaf texture than x264 at full resolution. The owner picked
the hardware encoder at its highest quality (option C). The Zero sends about
3.5 MB/s over Wi-Fi.

## Decision

* **One self-contained H.264 frame per timelapse photo**, made once by
  ocellus (`FRAME`, its ADR 0009) right after the photo, at the lowest CPU
  priority, and kept next to it: `<photos>/frames/<name>.h264`, an MP4
  sample. All frames share one SPS/PPS (`frames/params.json`).
* **A frame lives and dies with its photo**: archived and restored with it,
  deleted with it. Photos taken before frames existed get theirs in the
  background, newest first (about 2 minutes for the first 213).
* **The video is put together on request** (`GET /api/timelapse.mp4?from=&to=&n=`):
  a regular MP4 with its index first, read straight from the frame files,
  so nothing is ever re-encoded or copied, and any range (a day, the last
  24 h, everything) is just a choice of frames. Deleted and archived photos
  are never in it. Range requests work (seeking, resuming), and an ETag of
  its frames lets the browser keep a range it has played.
  `GET /api/timelapse` lists the frames, for the player's labels.
* **The player is a normal `<video>`**: no streaming server, no RTSP. The
  file is 10 frames a second; the speed chips set the playback rate. Every
  frame is a keyframe, so stepping and scrubbing are instant. "Save video"
  downloads the same file.

## Consequences

* About 30 MB per day of footage on the Pi (11 GB a year; 53 GB free).
* At 10 frames a second a first viewing needs about 2.2 MB/s, within the
  Zero's Wi-Fi; faster speeds may wait to load on a first viewing.
* The thumbnails no longer feed the player (they stay for the gallery).
* If ocellus encodes frames differently in a later version (other SPS/PPS),
  tintype drops the old frames and makes them all again.
