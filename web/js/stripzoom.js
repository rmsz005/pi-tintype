// The whole-timelapse strip, zoomable: it shows a view of the
// timelapse, from all of it down to a couple of hours, so the stretch's two
// handles are never a pixel apart however long the timelapse gets. Scroll or
// pinch on the strip to zoom (around the pointer), drag its empty part or
// scroll sideways to move along, − and + to step. The view runs a little
// past both ends, so a handle at the start or the end isn't against the
// edge of a phone. Another archive viewer has a copy: keep them in step.
const PAD = 0.04; // how far the view may run past each end, as a share of it
const MIN = 12;   // the narrowest view, in photos (two hours at one every 10 min)
const SNAP = 14;  // px within which a dragged handle sticks to a mark

// strip: the element; count(): photos in the timelapse; onChange(): lay
// things out again; skip(target): pointer targets that aren't the strip's own
// (the window, the handles).
export function createStripZoom({ strip, count, onChange, skip = () => false }) {
  let v0 = 0, v1 = 1, known = 0;
  const n = () => Math.max(count() - 1, 1);
  const widest = () => n() * (1 + 2 * PAD);
  const narrowest = () => Math.max(2, Math.min(MIN, n() / 3)); // a small timelapse still zooms
  function clamp() {
    const span = Math.min(Math.max(v1 - v0, narrowest()), widest());
    const lo = -span * PAD, hi = n() + span * PAD;
    v0 = Math.min(Math.max(v0, lo), hi - span);
    v1 = v0 + span;
  }
  const z = {
    // Where photo i is along the strip, in % (outside 0-100: out of view).
    pct: (i) => ((i - v0) / (v1 - v0)) * 100,
    // The photo under clientX.
    at(clientX) {
      const r = strip.getBoundingClientRect();
      return Math.round(Math.min(Math.max(v0 + ((clientX - r.left) / r.width) * (v1 - v0), 0), n()));
    },
    zoomed: () => v1 - v0 < widest() - 1e-6,
    // Whether photos a..b are all in view.
    shows: (a, b) => z.pct(a) >= -0.01 && z.pct(b) <= 100.01,
    // The timelapse's length may have changed (loaded, new photos, Include):
    // keep the view valid; the first real load shows all of it.
    sync() {
      if (known <= 1 && n() > 1) { v0 = -n() * PAD; v1 = v0 + widest(); }
      known = n();
      clamp();
    },
    // Zoom by f keeping photo i where it is (or in the middle when it's out
    // of view): − and + zoom around the stretch, not the strip's middle.
    zoomAround(f, i) {
      const x0 = (i - v0) / (v1 - v0), x = x0 >= 0 && x0 <= 1 ? x0 : 0.5;
      const span = Math.min(Math.max((v1 - v0) * f, narrowest()), widest());
      v0 = i - x * span; v1 = v0 + span;
      clamp(); onChange();
    },
    // Dragging at or past an edge moves the view that way, the further the
    // faster; true when it moved (call it again while the drag stays there).
    edge(clientX) {
      const r = strip.getBoundingClientRect(), m = Math.max(14, r.width * 0.04);
      const over = clientX < r.left + m ? clientX - (r.left + m) : clientX > r.right - m ? clientX - (r.right - m) : 0;
      if (!over) return false;
      const before = v0;
      v0 += (over / r.width) * (v1 - v0) * 0.3; v1 = v0 + (v1 - v0);
      clamp(); onChange();
      return v0 !== before;
    },
    view: () => [Math.max(0, Math.round(v0)), Math.min(n(), Math.round(v1))],
    // All of it.
    reset() { v0 = -n() * PAD; v1 = v0 + widest(); onChange(); },
    // The stretch [a, b] in the middle, a good share of the strip.
    fit(a, b) {
      const span = Math.min(Math.max((b - a) * 2.5, narrowest()), widest()), c = (a + b) / 2;
      v0 = c - span / 2; v1 = c + span / 2;
      clamp(); onChange();
    },
    // f < 1 zooms in, around the photo under clientX (the middle by default).
    zoom(f, clientX) {
      const r = strip.getBoundingClientRect(), x = clientX === undefined ? 0.5 : (clientX - r.left) / r.width;
      const c = v0 + x * (v1 - v0), span = Math.min(Math.max((v1 - v0) * f, narrowest()), widest());
      v0 = c - x * span; v1 = v0 + span;
      clamp(); onChange();
    },
    pan(photos) { v0 += photos; v1 += photos; clamp(); onChange(); },
    // Snapping, like an editor's: photo i for a handle (end: the stretch's
    // end, which sticks to the photo before a mark), or the mark it's within
    // SNAP px of. marks: [{ i, text }], i the first photo of something (a
    // period, a day; 0 and the last photo are marks too).
    snap(i, end, marks) {
      const w = strip.getBoundingClientRect().width || 1, px = (k) => (k / (v1 - v0)) * w;
      let best = null;
      for (const m of marks) {
        const at = end && m.i > 0 && m.i < n() ? m.i - 1 : m.i, d = Math.abs(px(at - i));
        if (d <= SNAP && (!best || d < best.d)) best = { i: at, text: m.text, d };
      }
      return best ? { i: best.i, text: best.text } : { i, text: "" };
    },
  };

  strip.addEventListener("wheel", (e) => {
    e.preventDefault();
    const w = strip.getBoundingClientRect().width || 1, unit = e.deltaMode === 1 ? 30 : 1;
    if (Math.abs(e.deltaX) > Math.abs(e.deltaY)) z.pan(((e.deltaX * unit) / w) * (v1 - v0));
    else z.zoom(Math.exp(e.deltaY * unit * 0.002), e.clientX);
  }, { passive: false });

  // Drag the strip's empty part to move along; two fingers to zoom.
  const pts = new Map();
  let pan = null, pinch = null;
  strip.addEventListener("pointerdown", (e) => {
    if (skip(e.target)) return;
    strip.setPointerCapture(e.pointerId);
    pts.set(e.pointerId, e.clientX);
    if (pts.size === 2) {
      const [a, b] = [...pts.values()];
      pinch = { d: Math.max(Math.abs(a - b), 20), v0, v1, x: (a + b) / 2 };
      pan = null;
    } else pan = { x: e.clientX, v0, v1 };
    e.preventDefault();
  });
  strip.addEventListener("pointermove", (e) => {
    if (!pts.has(e.pointerId)) return;
    pts.set(e.pointerId, e.clientX);
    const w = strip.getBoundingClientRect().width || 1;
    if (pinch && pts.size === 2) {
      const [a, b] = [...pts.values()], f = pinch.d / Math.max(Math.abs(a - b), 20);
      const r = strip.getBoundingClientRect(), x = (pinch.x - r.left) / w, c = pinch.v0 + x * (pinch.v1 - pinch.v0);
      const span = Math.min(Math.max((pinch.v1 - pinch.v0) * f, narrowest()), widest());
      v0 = c - x * span; v1 = v0 + span;
      clamp(); onChange();
    } else if (pan) {
      v0 = pan.v0 + ((pan.x - e.clientX) / w) * (pan.v1 - pan.v0);
      v1 = v0 + (pan.v1 - pan.v0);
      clamp(); onChange();
    }
  });
  const up = (e) => { pts.delete(e.pointerId); if (pts.size < 2) pinch = null; if (!pts.size) pan = null; };
  strip.addEventListener("pointerup", up);
  strip.addEventListener("pointercancel", up);
  v0 = -n() * PAD; v1 = v0 + widest(); // all of it, without laying out yet (the caller isn't ready)
  return z;
}
