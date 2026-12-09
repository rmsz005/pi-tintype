// Focus assist. ocellus measures a full-resolution, uncompressed crop around the
// chosen spot (~2-4 times a second) and serves that crop; the live video isn't
// used. The focus box, as fractions of the frame: centre x, y and size w, h.
// focusBox is what you chose (saved in settings; the timelapse records
// sharpness there). trackedSpot is where ocellus measures now: it follows the
// subject if the camera shifts. While you drag, only the box on screen moves;
// the new box is sent once, when you let go.
import { $, toast, cssVar } from "./dom.js";
import { req } from "./api.js";
import { on, emit } from "./bus.js";
import { saveSettings } from "./settings.js";
import { liveWanted } from "./live.js";
import { latestLoader } from "./latest.js";
import { latestSaver } from "./boxsave.js";

const BOX_PX = { minW: 96, minH: 72 }; // ocellus's smallest box (sensor px); the largest is the whole frame
let frameSize = { w: 2592, h: 1936 };
let focusBox = { x: 0.5, y: 0.5, w: 0, h: 0 }, trackedSpot = null, focusSeq = -1, focusBest = 0,
  focusHistory = [], focusTimer = null, dragging = null;

// Whether focus assist is on (read-only outside this module).
export let focusOn = false;
let overviewAt = 0; // when the overview was last fetched
let staleSeq = null; // the reading focus assist started with (maybe an old one)

on("settings", (v) => {
  if (!focusOn && v.settings.focus?.spot) focusBox = { ...v.settings.focus.spot };
  $("btn-af").hidden = !v.camera?.autofocus;
  $("btn-focus").hidden = !!v.camera?.autofocus;
});
on("stopped", () => { if (focusOn) setFocus(false); });

$("btn-af").onclick = async () => {
  try { await req("POST", "/api/autofocus"); toast("Focusing…"); } catch (e) { toast(e.message, true); }
};

// Where the image is drawn inside an element with object-fit: contain.
function imageRect(el) {
  const iw = el.videoWidth || el.naturalWidth, ih = el.videoHeight || el.naturalHeight;
  const r = el.getBoundingClientRect();
  if (!iw || !ih) return null;
  const scale = Math.min(r.width / iw, r.height / ih);
  const w = iw * scale, h = ih * scale;
  return { left: r.left + (r.width - w) / 2, top: r.top + (r.height - h) / 2, width: w, height: h };
}
const shownImage = () => (!$("video").hidden ? $("video") : !$("poster").hidden ? $("poster") : null);

// Box size with ocellus's defaults filled in (480x360 sensor px).
function boxSize(b) {
  return { w: b.w || 480 / frameSize.w, h: b.h || 360 / frameSize.h };
}
function limits() {
  return { minW: BOX_PX.minW / frameSize.w, maxW: 1, minH: BOX_PX.minH / frameSize.h, maxH: 1 };
}
function clampBox(b) {
  const lim = limits();
  const w = Math.min(Math.max(b.w, lim.minW), lim.maxW), h = Math.min(Math.max(b.h, lim.minH), lim.maxH);
  return { x: Math.min(Math.max(b.x, w / 2), 1 - w / 2), y: Math.min(Math.max(b.y, h / 2), 1 - h / 2), w, h };
}

function placeMarker() {
  const el = shownImage(), m = $("focus-marker");
  const rect = el && imageRect(el);
  if (!focusOn || !rect) { m.hidden = true; return; }
  const b = dragging ? dragging.box : focusBox, size = boxSize(b);
  const centre = !dragging && trackedSpot ? trackedSpot : b;
  const wrap = document.querySelector(".video-wrap").getBoundingClientRect();
  const w = rect.width * size.w, h = rect.height * size.h;
  m.style.width = `${w}px`; m.style.height = `${h}px`;
  m.style.left = `${rect.left - wrap.left + centre.x * rect.width - w / 2}px`;
  m.style.top = `${rect.top - wrap.top + centre.y * rect.height - h / 2}px`;
  m.hidden = false;
}

async function commitBox(b) {
  focusImgSize = null; // re-centre the 100% view on the new box
  const r4 = (v) => +v.toFixed(4);
  const c = clampBox(b);
  focusBox = { x: r4(c.x), y: r4(c.y), w: r4(c.w), h: r4(c.h) }; // same rounding as the server copy
  trackedSpot = null;
  resetFocusBest();
  placeMarker();
  boxSaver.want(focusBox);
}

// A box move that did not reach the camera shows on the box ("Not saved") and
// is tried again; the newest box wins.
const boxSaver = latestSaver((box) => saveSettings({ focus: { spot: box } }), (state) => {
  const failed = state === "retrying" || state === "failed";
  $("focus-marker").classList.toggle("unsaved", failed);
  $("focus-unsaved").textContent = state === "retrying" ? "Not saved · trying again" : "Not saved · move the box to try again";
  if (state === "saved" && focusOn) focusTick(); // saved first, so the next measurement uses it
});

// Pointer Events: one code path for mouse, touch and pen.
//  - drag the box to move it, drag a corner handle to resize/reshape it
//  - pinch with two fingers on the picture to scale it
//  - tap/click elsewhere on the picture to move it there
{
  const wrapEl = document.querySelector(".video-wrap"), marker = $("focus-marker");
  const pointers = new Map(); // active pointers on the picture: id -> {x, y}
  const toFrame = (e, rect) => ({ x: (e.clientX - rect.left) / rect.width, y: (e.clientY - rect.top) / rect.height });
  const startBox = () => {
    const size = boxSize(focusBox), c = trackedSpot || focusBox;
    return { x: c.x, y: c.y, w: size.w, h: size.h };
  };

  wrapEl.addEventListener("pointerdown", (e) => {
    if (!focusOn || e.target.closest("button")) return; // buttons on the picture keep working
    const el = shownImage(), rect = el && imageRect(el);
    if (!rect) return;
    pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
    wrapEl.setPointerCapture(e.pointerId);
    const p = toFrame(e, rect);
    if (pointers.size === 2) { // second finger: pinch around the box centre
      const [a, b] = [...pointers.values()];
      dragging = { mode: "pinch", rect, box: dragging ? dragging.box : startBox(), dist: Math.hypot(a.x - b.x, a.y - b.y) };
      dragging.base = { ...dragging.box };
      return;
    }
    const handle = e.target.closest?.("[data-corner]");
    if (handle) {
      const b = startBox(), cx = handle.dataset.corner.includes("e") ? -1 : 1, cy = handle.dataset.corner.includes("s") ? -1 : 1;
      // The opposite corner stays where it is.
      dragging = { mode: "resize", rect, box: b, anchor: { x: b.x + (cx * b.w) / 2, y: b.y + (cy * b.h) / 2 } };
    } else if (marker.contains(e.target)) {
      dragging = { mode: "move", rect, box: startBox(), from: p };
      dragging.base = { ...dragging.box };
    } else {
      dragging = { mode: "tap", rect, box: startBox(), from: p, start: { x: e.clientX, y: e.clientY } };
    }
    e.preventDefault();
  });

  wrapEl.addEventListener("pointermove", (e) => {
    if (!dragging || !pointers.has(e.pointerId)) return;
    pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });
    const p = toFrame(e, dragging.rect), d = dragging;
    if (d.mode === "pinch" && pointers.size >= 2) {
      const [a, b] = [...pointers.values()];
      // Scale both sides by the same factor, capped so neither crosses a limit:
      // pinching keeps the box's shape.
      const lim = limits();
      const kRaw = Math.hypot(a.x - b.x, a.y - b.y) / Math.max(d.dist, 1);
      const k = Math.min(Math.max(kRaw, lim.minW / d.base.w, lim.minH / d.base.h), lim.maxW / d.base.w, lim.maxH / d.base.h);
      d.box = clampBox({ ...d.base, w: d.base.w * k, h: d.base.h * k });
    } else if (d.mode === "move") {
      d.box = clampBox({ ...d.base, x: d.base.x + p.x - d.from.x, y: d.base.y + p.y - d.from.y });
    } else if (d.mode === "resize") {
      const w = Math.abs(p.x - d.anchor.x), h = Math.abs(p.y - d.anchor.y);
      const b = clampBox({ x: (p.x + d.anchor.x) / 2, y: (p.y + d.anchor.y) / 2, w, h });
      // Keep the anchor corner fixed even when a size limit kicks in.
      b.x = d.anchor.x + Math.sign(p.x - d.anchor.x || 1) * b.w / 2;
      b.y = d.anchor.y + Math.sign(p.y - d.anchor.y || 1) * b.h / 2;
      d.box = clampBox(b);
    } else if (d.mode === "tap" && Math.hypot(e.clientX - d.start.x, e.clientY - d.start.y) > 10) {
      d.mode = "none"; // turned into a scroll/drag on the picture: not a tap
    }
    if (d.mode !== "tap" && d.mode !== "none") { d.changed = true; placeMarker(); }
  });

  const end = (e) => {
    if (!pointers.delete(e.pointerId) || !dragging) return;
    if (pointers.size > 0) { // one finger of a pinch lifted: keep the result, wait for the last
      if (dragging.mode === "pinch") dragging = { ...dragging, mode: "none" };
      return;
    }
    const d = dragging;
    dragging = null;
    if (d.mode === "tap") {
      const p = toFrame(e, d.rect);
      if (p.x >= 0 && p.x <= 1 && p.y >= 0 && p.y <= 1) commitBox({ ...d.box, x: p.x, y: p.y });
    } else if (d.changed) {
      commitBox(d.box);
    } else {
      placeMarker();
    }
  };
  wrapEl.addEventListener("pointerup", end);
  wrapEl.addEventListener("pointercancel", (e) => { pointers.delete(e.pointerId); if (!pointers.size) { dragging = null; placeMarker(); } });
}
window.addEventListener("resize", placeMarker);
$("poster").addEventListener("load", placeMarker);
$("video").addEventListener("loadedmetadata", placeMarker);

function resetFocusBest() { focusBest = 0; focusHistory = []; drawFocus(); }

function drawFocus(score) {
  if (score != null) {
    focusBest = Math.max(focusBest, score);
    focusHistory.push(score);
    if (focusHistory.length > 90) focusHistory.shift();
  }
  const last = focusHistory[focusHistory.length - 1];
  $("focus-val").textContent = last != null ? last.toFixed(1) : "–";
  $("focus-best").textContent = focusBest ? focusBest.toFixed(1) : "–";
  const pct = last != null && focusBest ? (last / focusBest) * 100 : 0;
  $("focus-pct").textContent = last != null && focusBest ? `(now ${pct.toFixed(0)}% of best)` : "";
  const scale = Math.max(focusBest * 1.1, 1);
  $("focus-fill").style.width = `${((last || 0) / scale) * 100}%`;
  $("focus-fill").style.background = pct >= 97 ? "var(--ok)" : "var(--accent)";
  $("focus-peak").style.left = `${(focusBest / scale) * 100}%`;

  const c = $("focus-graph"), g = c.getContext("2d");
  const W = (c.width = c.clientWidth * devicePixelRatio), H = (c.height = c.clientHeight * devicePixelRatio);
  g.clearRect(0, 0, W, H);
  if (focusHistory.length < 2) return;
  const lo = Math.min(...focusHistory) * 0.98, hi = Math.max(...focusHistory) * 1.02;
  const y = (v) => H - ((v - lo) / Math.max(hi - lo, 1e-6)) * H;
  g.strokeStyle = cssVar("--ok");
  g.setLineDash([4 * devicePixelRatio, 4 * devicePixelRatio]);
  g.beginPath(); g.moveTo(0, y(focusBest)); g.lineTo(W, y(focusBest)); g.stroke();
  g.setLineDash([]);
  g.strokeStyle = cssVar("--accent");
  g.lineWidth = 2 * devicePixelRatio;
  g.beginPath();
  focusHistory.forEach((v, i) => {
    const x = (i / 89) * W;
    i ? g.lineTo(x, y(v)) : g.moveTo(x, y(v));
  });
  g.stroke();
}

// One reading request at a time, held by the server until a newer reading
// exists (?after=): about one round trip per update. The image loads alongside
// and never delays the next request.
let focusGen = 0, lastSeq = null;
// Only a picture that loaded counts as an update: after a failed one the
// liveness badge turns grey instead of the score moving on without a picture.
const focusPicture = latestLoader((r, done) => {
  const img = $("focus-img");
  img.onload = () => {
    done();
    if (!focusOn) return;
    $("focus-wait").hidden = true;
    focusFrameArrived();
    if (r.stable) drawFocus(r.score); // wobbling frames don't count
  };
  img.onerror = done;
  img.src = `/api/focus.jpg?seq=${r.seq}`;
});
async function focusTick() {
  clearTimeout(focusTimer);
  if (!focusOn) return;
  const gen = ++focusGen; // a newer focusTick call retires this loop
  let pause = 250; // after an error or a reply with nothing new: don't spin
  try {
    const r = await req("GET", lastSeq === null ? "/api/focus" : `/api/focus?after=${lastSeq}`, null, 6000);
    if (gen !== focusGen || !focusOn) return;
    lastSeq = r.seq;
    // The box lives on the server: adopt it, so every open dashboard shows the
    // same box (one changed elsewhere appears here too).
    if (!dragging && r.box && (r.box.x !== focusBox.x || r.box.y !== focusBox.y || r.box.w !== focusBox.w || r.box.h !== focusBox.h)) {
      focusBox = { x: r.box.x, y: r.box.y, w: r.box.w, h: r.box.h };
      trackedSpot = null;
      focusImgSize = null;
      resetFocusBest();
      placeMarker();
    }
    if (r.frameWidth && (r.frameWidth !== frameSize.w || r.frameHeight !== frameSize.h)) {
      frameSize = { w: r.frameWidth, h: r.frameHeight };
      placeMarker();
    }
    if (r.width) setFocusImageSize(r.width, r.height);
    $("focus-scale").textContent = r.width
      ? `${r.width}×${r.height} px · ${r.previewScale > 1 ? `1/${r.previewScale} size preview (a box up to 640 px shows every pixel)` : "100%"}`
      : "";
    // The first reply of a session may carry the previous session's last
    // reading (ocellus keeps it): skip it, show only readings newer than that.
    if (staleSeq === null) staleSeq = r.seq;
    if (r.seq > 0 && r.seq !== focusSeq && r.seq !== staleSeq) {
      focusSeq = r.seq;
      const st = $("focus-stable");
      if (r.tracking === 2) {
        st.className = "focus-stable moving";
        st.textContent = "Lost the spot: tap the subject again";
      } else {
        const first = !r.stable && r.motion === 0; // new box: nothing to compare with yet
        st.className = "focus-stable " + (r.stable ? "ok" : first ? "" : "moving");
        st.textContent = r.stable ? "Steady" : first ? "Measuring…" : "Hold still… (camera moving)";
      }
      // Follow the subject if the camera shifted (ocellus tracks it).
      if (!dragging && r.tracking === 1 && (Math.abs(r.x - focusBox.x) > 0.002 || Math.abs(r.y - focusBox.y) > 0.002)) {
        trackedSpot = { x: r.x, y: r.y };
        placeMarker();
      }
      // While live view is off, show the camera's current frame instead of the last photo,
      // so the spot you click is the spot being measured.
      if (!liveWanted && (Date.now() - overviewAt >= 1000 || $("poster").dataset.focus !== "1")) {
        overviewAt = Date.now(); // ocellus renews it about once a second
        $("poster").dataset.focus = "1";
        $("poster").src = `/api/focus-overview.jpg?seq=${r.seq}`;
        $("poster").hidden = false;
        $("poster").style.opacity = "1";
        $("poster-caption").textContent = "";
        $("live-off").hidden = true;
      }
      // Not awaited. A picture still loading finishes first; then the newest
      // reading's picture loads.
      focusPicture.want(r);
      pause = 0;
    }
  } catch (e) {
    if (gen !== focusGen) return;
    $("focus-wait").hidden = false;
    $("focus-wait").textContent = `Waiting for camera (${e.message})…`;
  }
  if (focusOn) focusTimer = setTimeout(focusTick, pause);
}

export function setFocus(on) {
  focusOn = on;
  $("focus").hidden = !on;
  $("btn-focus").setAttribute("aria-pressed", String(on));
  document.querySelector(".video-wrap").classList.toggle("picking", on);
  clearInterval(focusLiveTimer);
  focusFrameTimes = [];
  renderFocusLive();
  if (on) focusLiveTimer = setInterval(renderFocusLive, 500);
  if (on) {
    focusSeq = -1;
    staleSeq = null;
    lastSeq = null;
    focusPicture.reset();
    trackedSpot = null;
    $("focus-wait").hidden = false;
    $("focus-wait").textContent = "Starting camera…";
    resetFocusBest();
    focusTick();
  } else {
    clearTimeout(focusTimer);
    if ($("focus").classList.contains("fs")) setFocusFullscreen(false);
    $("focus-stable").textContent = "–";
    delete $("poster").dataset.focus;
    $("poster").style.opacity = "";
  }
  emit("focus", on);
  placeMarker();
}
$("btn-focus").onclick = () => setFocus(!focusOn);
document.addEventListener("visibilitychange", () => { if (document.hidden && focusOn) setFocus(false); });

// Focus liveness: pulse on every new image, show the update rate, and turn grey
// with the age of the last update when nothing new arrives.
const FOCUS_STALE_MS = 3000;
let focusFrameTimes = [], focusLiveTimer = null;
function focusFrameArrived() {
  const now = performance.now();
  const last = focusFrameTimes[focusFrameTimes.length - 1];
  if (last && now - last > FOCUS_STALE_MS) focusFrameTimes = []; // after a pause, don't average the gap in
  focusFrameTimes.push(now);
  if (focusFrameTimes.length > 6) focusFrameTimes.shift();
  const b = $("focus-live");
  b.classList.remove("tick");
  void b.offsetWidth; // restart the pulse animation
  b.classList.add("tick");
  renderFocusLive();
}
function renderFocusLive() {
  const b = $("focus-live"), t = focusFrameTimes;
  if (!focusOn || !t.length) { b.hidden = true; return; }
  b.hidden = false;
  const age = performance.now() - t[t.length - 1];
  if (age > FOCUS_STALE_MS) {
    b.classList.add("stale");
    $("focus-live-text").textContent = `PAUSED · last update ${Math.round(age / 1000)} s ago`;
  } else {
    b.classList.remove("stale");
    const rate = t.length > 1 ? ((t.length - 1) * 1000) / (t[t.length - 1] - t[0]) : 0;
    $("focus-live-text").textContent = rate ? `LIVE · ${rate.toFixed(1)}/s` : "LIVE";
  }
}

// 100% display: the image is drawn at the box's size in sensor pixels.
let focusImgSize = null;
function setFocusImageSize(w, h) {
  const img = $("focus-img");
  if (focusImgSize && focusImgSize.w === w && focusImgSize.h === h) return;
  focusImgSize = { w, h };
  img.style.width = `${w}px`; img.style.height = `${h}px`;
  sizeFocusView();
  centreFocusView();
}
// The view is as tall as the image, but at most 4:3 of its width and 75% of the
// screen: an image bigger than the view pans both horizontally and vertically.
function sizeFocusView() {
  if (!focusImgSize) return;
  const view = $("focus-view");
  const maxH = Math.min(Math.round(view.clientWidth * 0.75), Math.round(innerHeight * 0.75));
  view.style.height = `${Math.min(focusImgSize.h, maxH)}px`;
}
function centreFocusView() {
  const sc = $("focus-scroll");
  requestAnimationFrame(() => {
    sc.scrollLeft = (sc.scrollWidth - sc.clientWidth) / 2;
    sc.scrollTop = (sc.scrollHeight - sc.clientHeight) / 2;
  });
}
window.addEventListener("resize", sizeFocusView);
// Mouse: click-and-drag pans (touch and trackpads scroll natively).
{
  const sc = $("focus-scroll");
  let drag = null;
  sc.addEventListener("pointerdown", (e) => {
    if (e.pointerType !== "mouse" || e.button !== 0) return;
    drag = { x: e.clientX, y: e.clientY, l: sc.scrollLeft, t: sc.scrollTop };
    sc.setPointerCapture(e.pointerId);
    sc.classList.add("panning");
    e.preventDefault();
  });
  sc.addEventListener("pointermove", (e) => {
    if (!drag) return;
    sc.scrollLeft = drag.l - (e.clientX - drag.x);
    sc.scrollTop = drag.t - (e.clientY - drag.y);
  });
  const stop = () => { drag = null; sc.classList.remove("panning"); };
  sc.addEventListener("pointerup", stop);
  sc.addEventListener("pointercancel", stop);
}

// Full-screen focus view (see .focus.fs).
function setFocusFullscreen(on) {
  const panel = $("focus");
  panel.classList.toggle("fs", on);
  document.body.style.overflow = on ? "hidden" : "";
  drawFocus();
  centreFocusView();
}
$("btn-focus-fs").onclick = () => setFocusFullscreen(!$("focus").classList.contains("fs"));
document.addEventListener("keydown", (e) => {
  if (e.key === "Escape" && $("focus").classList.contains("fs")) setFocusFullscreen(false);
});
$("focus-reset").onclick = resetFocusBest;
