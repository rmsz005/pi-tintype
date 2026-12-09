# 0005. Live video through mediamtx, pulled on demand

* Status: Superseded by [0013](0013-live-video-as-mp4-from-tintype.md)
* Date: 2026-10-01

## Context

Browsers need WebRTC for low-latency video; players and recorders want RTSP.
mediamtx does both well.

## Decision

tintype serves the camera's H.264 as RTSP on 127.0.0.1:8555; mediamtx pulls it
only while someone watches (`sourceOnDemand`) and serves WebRTC (:8889) and
RTSP (:8554). mediamtx runs as a relay only, its API off.

## Consequences

* Good WebRTC and RTSP with little code.
* A second daemon to install and configure; RFD 0002 proposes serving both
  from tintype (and ocellus RFD 0001 RTSP from the camera server itself).
