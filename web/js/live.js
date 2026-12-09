// Live view. It only runs on request: tintype reads the camera's stream only
// while someone watches, so the camera and encoder are off otherwise, which
// keeps the Zero responsive. While it's off, the player shows the latest
// photo instead.
import { $, toast } from "./dom.js";
import { dayKey, dayLabel, timeStr } from "./format.js";
import { on, emit } from "./bus.js";
import { refreshStatus } from "./status.js";
import { lastPointerWasTouch } from "./framing.js";
import { sendSettings } from "./settings.js";

const host = location.hostname;
const LIVE_MAX_MS = 10 * 60 * 1000;
let retry = null, liveTimer = null;
let latestPhoto = null, focusOn = false;

// Whether live view is wanted (read-only outside this module).
export let liveWanted = false;

$("rtsp-url").textContent = `rtsp://${host}:8554/cam`;

function setMsg(text) { const m = $("video-msg"); m.hidden = !text || !liveWanted; m.textContent = text || ""; }

function reconnectSoon(ms = 2000) {
  clearTimeout(retry);
  if (liveWanted) retry = setTimeout(startPlayer, ms);
}

function closeSession() {
  if (mp4) { mp4.abort(); mp4 = null; }
}

// ---- Live video as fragmented MP4 over HTTP (ADR 0013) ----
// tintype wraps the camera's H.264 frames in MP4 fragments and streams them
// on /api/live.mp4; Media Source Extensions play them (ManagedMediaSource on
// iPhones). No WebRTC: nothing to encrypt on the Pi, no relay daemon.
const MSE = window.ManagedMediaSource || window.MediaSource;
let mp4 = null; // AbortController of the running stream

async function startMp4() {
  const ctl = (mp4 = new AbortController()), video = $("video");
  const ms = new MSE();
  video.disableRemotePlayback = true; // required by ManagedMediaSource (iPhone)
  video.src = URL.createObjectURL(ms);
  await new Promise((r) => ms.addEventListener("sourceopen", r, { once: true }));
  URL.revokeObjectURL(video.src);
  const res = await fetch("/api/live.mp4", { signal: ctl.signal });
  if (!res.ok) throw new Error(res.status === 504 ? "camera sent no video" : `HTTP ${res.status}`);
  const sb = ms.addSourceBuffer(`video/mp4; codecs="${res.headers.get("X-Codec") || "avc1.42e01f"}"`);
  sb.mode = "segments";
  const queue = [];
  // Stay live but smooth: play ~0.5 s behind the newest frame (a cushion for
  // Wi-Fi jitter), steering with the playback speed rather than jumping;
  // jump only when far behind. Keep just the last few seconds in memory.
  const TARGET = Number(new URLSearchParams(location.search).get("cushion")) || 0.5;
  let started = false;
  const steer = () => {
    const b = sb.buffered;
    if (!b.length) return;
    const end = b.end(b.length - 1), lag = end - video.currentTime;
    if (!started) {
      if (video.currentTime < b.start(0)) video.currentTime = b.start(0); // show the first frame at once, paused
      if (end - b.start(0) < TARGET) return; // then fill the cushion before playing
      video.currentTime = end - TARGET;
      started = true;
      video.play().catch(() => {});
    }
    if (lag > 2) video.currentTime = end - TARGET;
    video.playbackRate = lag > TARGET * 2 ? 1.08 : lag < TARGET / 2 ? 0.95 : 1;
  };
  const pump = () => {
    if (sb.updating || ms.readyState !== "open") return;
    steer();
    const b = sb.buffered;
    if (b.length && video.currentTime - b.start(0) > 8) { sb.remove(b.start(0), video.currentTime - 4); return; }
    if (queue.length) sb.appendBuffer(queue.length === 1 ? queue.shift() : concat(queue.splice(0)));
  };
  sb.addEventListener("updateend", pump);
  setMsg(""); switching = false;
  const reader = res.body.getReader();
  for (;;) {
    const { value, done } = await reader.read();
    if (done || ctl.signal.aborted) break;
    queue.push(value);
    pump();
  }
  if (!ctl.signal.aborted) throw new Error("stream ended");
}
const concat = (chunks) => {
  const out = new Uint8Array(chunks.reduce((n, c) => n + c.length, 0));
  let o = 0;
  for (const c of chunks) { out.set(c, o); o += c.length; }
  return out;
};

export function startLive() {
  liveWanted = true;
  $("live-off").hidden = true; $("poster").hidden = true; $("video").hidden = false;
  $("btn-stop-live").hidden = $("btn-snap").hidden = false;
  $("btn-fs").hidden = false;
  clearTimeout(liveTimer);
  liveTimer = setTimeout(() => { stoppedHere = true; stopLive(); toast("Live view stopped after 10 minutes to save the Pi's resources"); }, LIVE_MAX_MS);
  emit("live", true);
  startPlayer();
  refreshStatus();
}

export function stopLive() {
  liveWanted = false;
  clearTimeout(retry); clearTimeout(liveTimer);
  closeSession();
  $("video").srcObject = null;
  $("video").removeAttribute("src"); // MSE: let go of the MediaSource
  $("video").load();
  $("video").hidden = true; $("video-msg").hidden = true;
  $("live-off").hidden = false; $("btn-stop-live").hidden = $("btn-snap").hidden = true;
  $("btn-fs").hidden = true;
  if (fullscreenElement()) exitFullscreen();
  emit("live", false);
  showPoster();
}

// While live view is off, show the latest photo (focus assist shows the
// camera's current frame instead).
function showPoster() {
  if (focusOn || liveWanted) return;
  const p = latestPhoto;
  if (!p) { $("poster").hidden = true; $("poster-caption").textContent = "Live view is off, so the camera is idle."; return; }
  $("poster").src = `/photos/thumbs/${p.name}.jpg`;
  $("poster").hidden = false;
  $("poster-caption").textContent = `Live view is off, so the camera is idle. Showing the last photo (${dayLabel(dayKey(p.taken))} ${timeStr(p.taken)}).`;
}

on("photos", (list) => { latestPhoto = list[0] || null; showPoster(); renderLatest(list); });

// The latest photos under the live view; a tap opens the photo in the viewer.
function renderLatest(list) {
  const strip = $("latest");
  strip.innerHTML = "";
  for (const p of list.slice(0, matchMedia("(min-width: 600px)").matches ? 48 : 24)) {
    const a = Object.assign(document.createElement("a"), { href: `/photo/${p.name}`, title: `${dayLabel(dayKey(p.taken))} ${timeStr(p.taken)}` });
    a.innerHTML = `<img loading="lazy" alt="" src="/photos/thumbs/${p.name}.jpg"><span>${timeStr(p.taken).slice(0, 5)}</span>`;
    strip.appendChild(a);
  }
  if (!list.length) strip.innerHTML = `<span class="hint">No photos yet.</span>`;
}
on("focus", (v) => {
  focusOn = v;
  if (!v && !liveWanted) { $("live-off").hidden = false; showPoster(); }
});
on("stopped", () => { if (liveWanted) stopLive(); });
// ---- Live quality (ADR 0016) ----
// A chip on the video opens a quality menu; a pick is saved at once (with
// Undo) instead of going through Review & save: it's harmless, easy to take
// back, and judged by looking at the picture. The stream ends when the size
// changes and the player reconnects to the new one.
const Q_LABEL = { standard: "960p", high: "1088p" };
let resolution = null, switching = false;

function showQuality() {
  $("btn-quality").textContent = Q_LABEL[resolution] || "";
  $("btn-quality").hidden = !liveWanted || focusOn || !resolution;
  for (const b of $("q-menu").querySelectorAll("[data-res]")) b.setAttribute("aria-checked", String(b.dataset.res === resolution));
  if ($("btn-quality").hidden) closeQuality();
}
function closeQuality() { $("q-menu").hidden = true; $("btn-quality").setAttribute("aria-expanded", "false"); }
$("btn-quality").onclick = () => {
  const open = $("q-menu").hidden;
  $("q-menu").hidden = !open;
  $("btn-quality").setAttribute("aria-expanded", String(open));
  if (open) $("q-menu").querySelector('[aria-checked="true"]')?.focus();
};
for (const b of $("q-menu").querySelectorAll("[data-res]")) {
  b.onclick = () => {
    closeQuality();
    if (b.dataset.res !== resolution) sendSettings({ live: { resolution: b.dataset.res } });
  };
}
document.addEventListener("pointerdown", (e) => { if (!$("q-menu").hidden && !e.target.closest("#q-menu, #btn-quality")) closeQuality(); });
document.addEventListener("keydown", (e) => { if (e.key === "Escape" && !$("q-menu").hidden) { closeQuality(); $("btn-quality").focus(); } });

on("settings", (v) => {
  const s = v.settings;
  $("res-info").textContent = s ? `${s.live.fps} fps · ${(s.live.bitrateKbps / 1000).toFixed(1)} Mbps` : "";
  const r = s?.live.resolution || null;
  if (resolution && r !== resolution && liveWanted) {
    switching = true; setMsg(`Switching to ${Q_LABEL[r]}…`);
    setTimeout(() => { if (switching) { switching = false; startPlayer(); } }, 8000); // in case the stream didn't end
  }
  resolution = r;
  showQuality();
});
on("live", showQuality);
on("focus", showQuality);

$("btn-live").onclick = startLive;
$("btn-stop-live").onclick = () => { stoppedHere = true; stopLive(); };

// Autoplay (setting live.autoplay): live view starts when the Live tab is
// opened, or the page comes back to it, unless it was stopped here meanwhile
// (Stop, L, the 10-minute limit): then it waits until the tab is opened again.
let autoplay = false, onLive = false, stoppedHere = false;
function maybeAutoplay() {
  if (autoplay && onLive && !liveWanted && !focusOn && !stoppedHere && !document.hidden) startLive();
}
on("settings", (v) => {
  const was = autoplay;
  autoplay = !!v.settings?.live.autoplay;
  if (autoplay && !was) maybeAutoplay();
});
on("tab", (t) => { onLive = t === "live"; stoppedHere = false; maybeAutoplay(); });
document.addEventListener("visibilitychange", () => { if (!document.hidden) { stoppedHere = false; maybeAutoplay(); } });
document.addEventListener("visibilitychange", () => { if (document.hidden && liveWanted) stopLive(); });
window.addEventListener("pagehide", closeSession);

// Red LIVE badge: shown only while video frames are actually arriving (checked
// per decoded frame), not merely while live view is requested.
const VIDEO_STALE_MS = 1500;
let lastVideoFrameAt = 0;
{
  const v = $("video");
  if ("requestVideoFrameCallback" in HTMLVideoElement.prototype) {
    const onFrame = () => { lastVideoFrameAt = performance.now(); v.requestVideoFrameCallback(onFrame); };
    v.requestVideoFrameCallback(onFrame);
  } else {
    v.addEventListener("timeupdate", () => { lastVideoFrameAt = performance.now(); });
  }
  setInterval(() => {
    const live = liveWanted && !v.hidden && !v.paused && v.readyState >= 2 &&
      performance.now() - lastVideoFrameAt < VIDEO_STALE_MS;
    $("live-badge").hidden = !live;
  }, 500);
}

// Full screen: the whole player goes full screen (not just <video>), so status
// messages stay visible. iPhone Safari only supports it on the <video> itself.
const fullscreenElement = () => document.fullscreenElement || document.webkitFullscreenElement;
function exitFullscreen() {
  (document.exitFullscreen || document.webkitExitFullscreen)?.call(document);
}
function toggleFullscreen() {
  if (!liveWanted) return;
  if (fullscreenElement()) return exitFullscreen();
  const wrap = document.querySelector(".video-wrap"), v = $("video");
  if (wrap.requestFullscreen) wrap.requestFullscreen().catch(() => {});
  else if (wrap.webkitRequestFullscreen) wrap.webkitRequestFullscreen();
  else if (v.webkitEnterFullscreen) v.webkitEnterFullscreen();
}
function updateFsIcon() {
  $("fs-icon").innerHTML = fullscreenElement()
    ? '<path d="M9 4v5H4M15 4v5h5M9 20v-5H4M15 20v-5h5"/>'   // exit
    : '<path d="M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5"/>';  // enter
  $("btn-fs").title = fullscreenElement() ? "Exit full screen (Esc)" : "Full screen (double-click the video)";
}
$("btn-fs").onclick = toggleFullscreen;

// Theater mode (wide screens, like a video site's): remembered on this device.
function setTheater(on) {
  document.body.classList.toggle("theater", on);
  $("btn-theater").setAttribute("aria-pressed", String(on));
  $("btn-theater").title = on ? "Default view (T)" : "Theater mode (T)";
  try { localStorage.setItem("tintype.theater", on ? "on" : "off"); } catch {}
}
try { setTheater(localStorage.getItem("tintype.theater") === "on"); } catch { setTheater(false); }
$("btn-theater").onclick = () => setTheater(!document.body.classList.contains("theater"));
$("video").addEventListener("dblclick", () => { if (!lastPointerWasTouch()) toggleFullscreen(); }); // touch: framing.js
document.addEventListener("fullscreenchange", updateFsIcon);
document.addEventListener("webkitfullscreenchange", updateFsIcon);

// Snapshot: save the current video frame (full-resolution photos: Take photo).
$("btn-snap").onclick = () => {
  const v = $("video");
  if (!liveWanted || !v.videoWidth) return toast("Start live view first (or use Take photo for a full-resolution still)", true);
  const c = Object.assign(document.createElement("canvas"), { width: v.videoWidth, height: v.videoHeight });
  c.getContext("2d").drawImage(v, 0, 0);
  c.toBlob((b) => {
    const a = document.createElement("a");
    const ts = new Date().toISOString().slice(0, 19).replace(/[:T]/g, "-");
    a.href = URL.createObjectURL(b); a.download = `tintype-${ts}.jpg`; a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  }, "image/jpeg", 0.92);
};

async function startPlayer() {
  clearTimeout(retry);
  if (!liveWanted) return;
  closeSession();
  if (!MSE) return setMsg("This browser can't play live video. Open the RTSP address below in VLC, or use a current browser.");
  setMsg(switching ? `Switching to ${Q_LABEL[resolution]}…` : "Starting camera…");
  try { await startMp4(); } catch (e) {
    if (e.name === "AbortError" || !liveWanted) return;
    setMsg(switching ? `Switching to ${Q_LABEL[resolution]}…` : `Reconnecting (${e.message})…`);
  }
  if (liveWanted && mp4 && !mp4.signal.aborted) reconnectSoon(switching ? 300 : 1500);
}
