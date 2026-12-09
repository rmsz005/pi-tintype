// Framing: zoom a video to part of the scene (say, just the plant) and keep
// it framed, the "digital zoom" of camera apps. Pinch or scroll to zoom, drag
// to pan, or press Frame and draw a box; the chip shows the zoom and goes
// back to the whole picture. The framing is kept per device (a phone and a
// desktop want different ones). It's done in the browser, no work for the
// Pi; zooming in enlarges the video's pixels, so a 3× framing is softer than
// the camera.
//
// createFraming() makes one for a video in a box: the live view (here) and
// the timelapse player (player.js).
import { $ } from "./dom.js";
import { on } from "./bus.js";

const MAX_ZOOM = 6;

// wrap: the element the video fills (object-fit: contain), clipping it;
// key: where the framing is kept; chip, button, box, hint: its controls;
// enabled(): whether framing applies now; doubleTap: a touch double tap
// switches between the framing and the whole picture; scrollable: the page
// may scroll by a vertical drag on the video while it isn't framed.
export function createFraming({ wrap, video, key, chip, button, box, hint, enabled, doubleTap = false, scrollable = false, drawClass = "framing-draw", wheelNeedsCtrl = false }) {
  let frame = load(), drawing = false;
  let shown = { s: 1, tx: 0, ty: 0, ox: 0, oy: 0, cw: 0, ch: 0 }; // the transform in use

  function load() {
    try {
      const f = JSON.parse(localStorage.getItem(key) || "null");
      if (f && f.w > 0 && f.h > 0) return f;
    } catch {}
    return null;
  }
  function save() {
    try { frame ? localStorage.setItem(key, JSON.stringify(frame)) : localStorage.removeItem(key); } catch {}
  }

  const active = () => enabled() && frame?.on;

  // The picture inside the video element (object-fit: contain).
  function picture() {
    const W = wrap.clientWidth, H = wrap.clientHeight;
    const vw = video.videoWidth || 1280, vh = video.videoHeight || 960;
    const k = Math.min(W / vw, H / vh);
    return { W, H, cw: vw * k, ch: vh * k, ox: (W - vw * k) / 2, oy: (H - vh * k) / 2 };
  }

  function render() {
    const on = active();
    if (scrollable) wrap.style.touchAction = on || drawing ? "none" : enabled() ? "pan-y" : "";
    chip.hidden = !on;
    if (button) button.hidden = !enabled();
    if (!on) { video.style.transform = ""; return; }
    const p = picture();
    // Fit the framed area in the view, then keep the picture covering it.
    const rx = p.ox + frame.x * p.cw, ry = p.oy + frame.y * p.ch, rw = frame.w * p.cw, rh = frame.h * p.ch;
    const s = Math.min(Math.max(Math.min(p.W / rw, p.H / rh), 1), MAX_ZOOM);
    let tx = p.W / 2 - (rx + rw / 2) * s, ty = p.H / 2 - (ry + rh / 2) * s;
    const cover = (t, o, c, V) => (c * s >= V ? Math.min(Math.max(t, V - (o + c) * s), -o * s) : V / 2 - (o + c / 2) * s);
    tx = cover(tx, p.ox, p.cw, p.W);
    ty = cover(ty, p.oy, p.ch, p.H);
    video.style.transformOrigin = "0 0";
    video.style.transform = `translate(${tx}px, ${ty}px) scale(${s})`;
    shown = { s, tx, ty, ...p };
    chip.textContent = `${s.toFixed(1)}×`;
  }

  // A point in the view -> fractions of the picture, through the transform in use.
  function toPicture(x, y) {
    const r = wrap.getBoundingClientRect(), p = active() ? shown : { ...picture(), s: 1, tx: 0, ty: 0 };
    const px = (x - r.left - p.tx) / p.s, py = (y - r.top - p.ty) / p.s;
    return { x: (px - p.ox) / p.cw, y: (py - p.oy) / p.ch };
  }

  // Sets the framing, kept inside the picture.
  function setFrame(f) {
    const w = Math.min(Math.max(f.w, 1 / MAX_ZOOM), 1), h = Math.min(Math.max(f.h, 1 / MAX_ZOOM), 1);
    frame = { x: Math.min(Math.max(f.x, 0), 1 - w), y: Math.min(Math.max(f.y, 0), 1 - h), w, h, on: w < 0.999 || h < 0.999 };
    if (!frame.on) frame = null;
    save();
    render();
  }

  // The framing that matches what's on screen now (after a pan or a zoom).
  function frameFromView() {
    const r = wrap.getBoundingClientRect();
    const a = toPicture(r.left, r.top), b = toPicture(r.right, r.bottom);
    return { x: a.x, y: a.y, w: b.x - a.x, h: b.y - a.y };
  }

  // ---- Gestures ----
  const pts = new Map();
  let g = null, lastTap = 0;

  wrap.addEventListener("pointerdown", (e) => {
    if (!enabled() || e.target.closest("button, .pl-days")) return;
    pts.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (pts.size === 2) {
      const [p, q] = [...pts.values()];
      g = { pinch: Math.hypot(p.x - q.x, p.y - q.y), frame: frameFromView(), mid: toPicture((p.x + q.x) / 2, (p.y + q.y) / 2) };
      return;
    }
    if (!drawing && !active()) return; // nothing to pan: other gestures (scroll, scrub) go on
    wrap.setPointerCapture(e.pointerId);
    g = { x: e.clientX, y: e.clientY, frame: frameFromView(), start: toPicture(e.clientX, e.clientY) };
  });

  wrap.addEventListener("pointermove", (e) => {
    if (!pts.has(e.pointerId)) return;
    pts.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (!g) return;
    if (g.pinch) {
      if (pts.size < 2) return;
      const [p, q] = [...pts.values()];
      const z = g.pinch / Math.hypot(p.x - q.x, p.y - q.y); // < 1 = zooming in
      const f = g.frame;
      setFrame({ x: g.mid.x - (g.mid.x - f.x) * z, y: g.mid.y - (g.mid.y - f.y) * z, w: f.w * z, h: f.h * z });
    } else if (drawing) {
      const r = wrap.getBoundingClientRect();
      box.hidden = false;
      box.style.left = `${Math.min(g.x, e.clientX) - r.left}px`;
      box.style.top = `${Math.min(g.y, e.clientY) - r.top}px`;
      box.style.width = `${Math.abs(e.clientX - g.x)}px`;
      box.style.height = `${Math.abs(e.clientY - g.y)}px`;
    } else if (active()) {
      // Move the framing the opposite way the finger goes, in picture fractions.
      const dx = (e.clientX - g.x) / (shown.s * shown.cw), dy = (e.clientY - g.y) / (shown.s * shown.ch);
      setFrame({ ...g.frame, x: g.frame.x - dx, y: g.frame.y - dy });
    }
  });

  function end(e) {
    if (!pts.delete(e.pointerId)) return;
    if (!g) return;
    if (g.pinch) { if (!pts.size) g = null; return; }
    const moved = Math.hypot(e.clientX - g.x, e.clientY - g.y);
    if (drawing) {
      box.hidden = true;
      stopDrawing();
      if (moved > 20) {
        const a = g.start, b = toPicture(e.clientX, e.clientY);
        setFrame({ x: Math.min(a.x, b.x), y: Math.min(a.y, b.y), w: Math.abs(b.x - a.x), h: Math.abs(b.y - a.y) });
      }
    } else if (doubleTap && e.type === "pointerup" && moved < 10 && e.pointerType === "touch") {
      tapped();
    }
    g = null;
  }
  wrap.addEventListener("pointerup", end);
  wrap.addEventListener("pointercancel", end);

  // Touch: a double tap switches between the framing and the whole picture.
  // A tap while framed is seen by end(); one on the whole picture, here.
  if (doubleTap) {
    wrap.addEventListener("pointerup", (e) => {
      if (e.pointerType !== "touch" || !enabled() || drawing || active()) return;
      tapped();
    });
  }
  function tapped() {
    const now = Date.now();
    if (now - lastTap < 350) {
      lastTap = 0;
      if (frame) { frame.on = !frame.on; save(); render(); }
    } else lastTap = now;
  }

  // wheelNeedsCtrl: the wheel is the owner's (the timelapse player scrubs
  // with it); a trackpad pinch (Ctrl + wheel) still zooms.
  wrap.addEventListener("wheel", (e) => {
    if (!enabled() || e.target.closest(".pl-days") || (wheelNeedsCtrl && !e.ctrlKey)) return;
    e.preventDefault();
    const f = frameFromView(), m = toPicture(e.clientX, e.clientY), z = Math.exp(e.deltaY * 0.0015);
    setFrame({ x: m.x - (m.x - f.x) * z, y: m.y - (m.y - f.y) * z, w: f.w * z, h: f.h * z });
  }, { passive: false });

  function stopDrawing() {
    drawing = false;
    wrap.classList.remove(drawClass);
    hint.hidden = true;
    render();
  }
  if (button) {
    button.onclick = (e) => {
      e.stopPropagation();
      if (drawing) return stopDrawing();
      drawing = true;
      if (scrollable) wrap.style.touchAction = "none";
      wrap.classList.add(drawClass);
      hint.hidden = false;
    };
  }
  chip.onclick = (e) => { e.stopPropagation(); if (frame) { frame.on = false; save(); render(); } };
  document.addEventListener("keydown", (e) => { if (e.key === "Escape" && drawing) { e.stopImmediatePropagation(); stopDrawing(); } }, true);

  new ResizeObserver(() => render()).observe(wrap); // rotation, full screen
  video.addEventListener("loadedmetadata", () => render());

  return {
    render,
    // Whether a gesture belongs to the framing (panning, drawing, pinching).
    busy: () => drawing || active() || pts.size > 1,
    stop: () => { if (drawing) stopDrawing(); },
  };
}

// ---- The live view's framing ----
// Double tap (touch) switches between the framing and the whole picture; with
// a mouse, a double click still means full screen. Focus assist needs the
// whole picture, so framing is off meanwhile.
let lastPointer = "mouse";
export const lastPointerWasTouch = () => lastPointer === "touch";
const liveWrap = document.querySelector(".video-wrap");
liveWrap.addEventListener("pointerdown", (e) => { lastPointer = e.pointerType; }, true);

let live = false, focusing = false;
const liveFraming = createFraming({
  wrap: liveWrap, video: $("video"), key: "tintype.live-framing",
  chip: $("frame-chip"), button: $("btn-frame"), box: $("frame-box"), hint: $("frame-hint"),
  enabled: () => live && !focusing, doubleTap: true, scrollable: true,
});
on("live", (v) => { live = v; if (!v) liveFraming.stop(); liveFraming.render(); });
on("focus", (v) => { focusing = v; liveFraming.render(); });
