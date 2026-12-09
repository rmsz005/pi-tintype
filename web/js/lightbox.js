// The photo viewer: one photo at a time with its details, favourite, download
// and delete; arrows, swipes and keyboard shortcuts move through the list.
import { $, toast } from "./dom.js";
import { dayKey, dayLabel, timeStr, fmtBytes, fmtShutter } from "./format.js";
import { req } from "./api.js";
import { setURL, leave, go, shareLink } from "./url.js";
import { burnStamp, stampCanvas, stampText } from "./stamp.js";
import { on } from "./bus.js";

// Copies in storage: deleting then offers "everywhere" too, the
// copy deleted by tintype (it made it), so archive viewers see it gone.
let storageOn = false;
on("status", (st) => {
  storageOn = !!st.copies;
  for (const id of ["lb-del-all", "sel-del-all"]) $(id).hidden = !storageOn;
  for (const id of ["lb-del-yes", "sel-del-yes"]) $(id).textContent = storageOn ? "Delete from the Pi" : "Delete";
  for (const el of document.querySelectorAll(".del-storage")) el.hidden = !storageOn;
});

let list = () => [];  // the photos being browsed, as currently shown
let actions = { changed() {}, removed() {} };
let index = -1;
let fullTimer = null;

// The viewer has an address, /photo/<name>, kept up to date as you move
// through photos (without history entries: Back leaves the viewer). gallery.js
// opens and closes it when the address changes; its own Close goes Back.

// Opens photo i of getList(). actions.changed() is called after a photo's
// favourite flag changed, actions.removed(name) after a photo was deleted,
// actions.archive(name, archived) archives or restores one (returns a promise).
export function openLightbox(getList, i, acts) {
  list = getList; actions = acts; index = i; lastStep = 0;
  $("lb").hidden = false;
  document.body.style.overflow = "hidden";
  show();
}

// The name of the photo on screen, or null when the viewer is closed.
export const shownPhoto = () => (index >= 0 && !$("lb").hidden ? list()[index]?.name ?? null : null);

// Close (button, Esc, nothing left to show): leaves the address, which closes it.
const close = () => leave("/photos");

// Hides the viewer (the address changed).
export function closeLightbox() {
  if ($("lb").hidden) return;
  clearTimeout(fullTimer); clearTimeout(prefetchTimer); showGen++;
  $("lb").hidden = true; $("lb-confirm").hidden = true; index = -1;
  document.body.style.overflow = "";
  resetZoom();
}

// Loading, so moving through photos looks like a hand-cranked timelapse: the
// photo's preview (~1280 px, RFD 0013: sharp on a screen, ~170 KB) replaces
// the one on screen only once it's decoded, with no thumbnail first, no
// blur and no animation, and the next ones in your direction are kept
// ready. Held arrows or a fast scrub show the newest photo that's ready.
// The full size (~1 MB) follows if you stay on a photo, or zoom in.
const fullUrl = (p) => `/photos/${p.name}.jpg`;
const previewUrl = (p) => `/photos/previews/${p.name}.jpg`;
const loaded = new Set(); // full sizes this page has already downloaded
let showGen = 0, direction = 1, prefetchTimer = null, lastStep = 0;
const AHEAD = 8, BEHIND = 3, KEEP = 48;
const ready = new Map(); // url -> Promise<Image | null>, decoded

// Fetches and decodes url (once), keeping the last KEEP.
function warm(url) {
  if (ready.has(url)) {
    const v = ready.get(url);
    ready.delete(url); ready.set(url, v); // most recent last
    return v;
  }
  const im = new Image();
  im.decoding = "async";
  im.src = url;
  const v = im.decode().then(() => im, () => null);
  ready.set(url, v);
  while (ready.size > KEEP) ready.delete(ready.keys().next().value);
  return v;
}

// The picture's size on screen: the photo's shape fitted to the view, the
// same whether the preview (~1440 px) or the full photo (2592 px) is shown,
// so nothing plantings when the full size arrives.
function sizeImg(im = $("lb-img")) {
  const p = list()[index], img = $("lb-img"), v = $("lb-view");
  const ratio = p?.width && p?.height ? p.width / p.height : im.naturalWidth && im.naturalHeight ? im.naturalWidth / im.naturalHeight : 4 / 3;
  const W = v.clientWidth, H = v.clientHeight;
  if (!W || !H) return;
  const w = Math.min(W, H * ratio);
  img.style.width = `${Math.round(w)}px`;
  img.style.height = `${Math.round(w / ratio)}px`;
}

// Shows url once it's decoded, if the viewer is still on the same photo.
async function swapIn(url, gen) {
  const im = await warm(url);
  if (!im || gen !== showGen) return false;
  sizeImg(im);
  $("lb-img").src = url;
  loaded.add(url);
  return true;
}

async function show() {
  const p = list()[index];
  if (!p) return close();
  setURL(`/photo/${p.name}`);
  const gen = ++showGen;
  resetZoom();
  clearTimeout(fullTimer);
  clearTimeout(prefetchTimer);
  renderMeta(p);
  if (p.width === undefined) {
    req("GET", `/api/photos/${p.name}`).then((d) => { Object.assign(p, d); if (list()[index] === p) renderMeta(p); }).catch(() => {});
  }
  // Its full size if already here, else its preview (else, none yet: the photo).
  const full = fullUrl(p);
  if (!(loaded.has(full) && (await swapIn(full, gen))) && !(await swapIn(previewUrl(p), gen)) && gen === showGen) { sizeImg(); $("lb-img").src = full; }
  if (gen !== showGen) return;
  placeStamp();
  // The next ones your way (and a few the other way) ready to show.
  for (let k = 1; k <= AHEAD; k++) { const q = list()[index + direction * k]; if (q) warm(previewUrl(q)); }
  for (let k = 1; k <= BEHIND; k++) { const q = list()[index - direction * k]; if (q) warm(previewUrl(q)); }
  // Staying on it: the full size, swapped in when decoded (the same picture, sharper).
  fullTimer = setTimeout(() => { if (gen === showGen && !$("lb-img").src.endsWith(full)) swapIn(full, gen); }, 1200);
}

function renderMeta(p) {
  const n = list().length;
  $("lb-title").textContent = `${dayLabel(dayKey(p.taken))}, ${timeStr(p.taken)}`;
  const rows = [
    ["Resolution", p.width ? `${p.width} × ${p.height}` : "–"],
    ["File size", p.bytes ? fmtBytes(p.bytes) : "–"],
    ["Shutter", p.exposureUs ? fmtShutter(p.exposureUs) : "–"],
    ["Gain", p.gain ? `${p.gain.toFixed(2)}× (≈ ISO ${Math.round(p.gain * 100)})` : "–"],
    ["Light", p.lux ? `${Math.round(p.lux)} lux` : "–"],
    ["Colour temp", p.colourTemp ? `${Math.round(p.colourTemp)} K` : "–"],
    ["Photo", `${index + 1} of ${n}`],
  ];
  $("lb-meta").innerHTML = rows.map(([k, v]) => `<dt>${k}</dt><dd>${v}</dd>`).join("");
  $("lb-fav").textContent = p.fav ? "★ Favourite" : "☆ Favourite";
  $("lb-archive").textContent = p.archived ? "Restore" : "Archive";
  $("lb-archive").title = p.archived ? "Move back to the gallery" : "Move out of the gallery without deleting it (Archived filter)";
  $("lb-dl").href = `/photos/${p.name}.jpg?download=1`;
  $("lb-confirm").hidden = true;
  $("lb-prev").style.visibility = index > 0 ? "" : "hidden";
  $("lb-next").style.visibility = index < n - 1 ? "" : "hidden";
}

const step = (d) => { if (list()[index + d]) { index += d; direction = d; show(); } };

async function toggleFav() {
  const p = list()[index];
  try {
    const out = await req("PATCH", `/api/photos/${p.name}`, { fav: !p.fav });
    p.fav = out.fav;
    $("lb-fav").textContent = p.fav ? "★ Favourite" : "☆ Favourite";
    actions.changed();
    index = list().findIndex((x) => x.name === p.name); // the filter may hide it now
    if (index < 0) close();
  } catch (e) { toast(e.message, true); }
}

// Archive (or restore) the photo shown, then show the next one: it leaves
// the list being browsed, like a deleted photo.
async function archiveCurrent() {
  const p = list()[index], i = index;
  if (!(await actions.archive(p.name, !p.archived))) return;
  if (!list().length) return close();
  index = Math.min(i, list().length - 1);
  show();
}

async function deleteCurrent(everywhere = false) {
  const p = list()[index];
  try {
    await req("DELETE", `/api/photos/${p.name}${everywhere ? "?storage=1" : ""}`);
    const i = index;
    actions.removed(p.name);
    if (!list().length) return close();
    index = Math.min(i, list().length - 1);
    show();
    toast(everywhere ? "Photo deleted, with its copy in storage" : "Photo deleted");
  } catch (e) { toast(e.message, true); }
}

// Gestures (touch and mouse): drag sideways to scrub through the photos, one
// per SCRUB px, like turning the crank of a timelapse (no sliding: each
// photo replaces the last); a quick flick moves one photo; a tap on the left or right third
// steps back or forward, a tap in the middle zooms to 100% there (another tap
// zooms back out). Like a photo app: pinch to zoom (to 100% and beyond),
// drag to pan while zoomed; on a desktop, a trackpad pinch (Ctrl + scroll)
// zooms and scrolling pans. Swiping to the next photo only at 1×.
const zoom = { s: 1, tx: 0, ty: 0, base: null };
function zoomBase() { // the photo's box at 1×, and the view
  const img = $("lb-img"), t = img.style.transform; img.style.transform = "";
  const b = img.getBoundingClientRect(); img.style.transform = t;
  return { b, v: $("lb-view").getBoundingClientRect() };
}
// Up to 2× past 100% of the full photo, and at least 4×.
const maxZoom = () => {
  const p = list()[index], { b } = zoom.base, natural = p?.width || $("lb-img").naturalWidth;
  return Math.max(4, 2 * (natural / b.width || 0));
};
// ---- The photo's time: on top in the viewer, burned into copies ----
// (the file on the Pi stays as taken).
// Bottom left of the picture as shown (object-fit: contain): the same font,
// share of the picture and margin as ocellus burns into live and the timelapse.
function placeStamp() {
  const p = list()[index], img = $("lb-img"), el = $("lb-stamp");
  if (!p || !img.naturalWidth) { el.width = el.height = 0; return; }
  const text = stampText(p);
  if (el.dataset.text !== text) {
    const c = stampCanvas(text);
    el.width = c.width; el.height = c.height;
    el.getContext("2d").drawImage(c, 0, 0);
    el.dataset.text = text;
  }
  const v = $("lb-view").getBoundingClientRect(), r = img.getBoundingClientRect();
  const k = Math.min(r.width / img.naturalWidth, r.height / img.naturalHeight);
  const w = img.naturalWidth * k, h = img.naturalHeight * k;
  // ocellus's share of the picture (stampScale: height/150), whatever size of
  // the photo is on screen (the thumbnail first, then the full size).
  const cell = h / 150;
  const left = r.left - v.left + (r.width - w) / 2, bottom = r.top - v.top + (r.height + h) / 2;
  el.style.width = `${el.width * cell}px`;
  el.style.height = `${el.height * cell}px`;
  el.style.transform = `translate(${left + 3 * cell}px, ${bottom - (el.height + 3) * cell}px)`;
}
$("lb-img").addEventListener("load", placeStamp);
addEventListener("resize", () => { if (!$("lb").hidden) { sizeImg(); placeStamp(); } });
// A canvas of the photo with its time burned in, like the video's stamp.
async function stampedCanvas(p) {
  const bmp = await createImageBitmap(await (await fetch(`/photos/${p.name}.jpg`)).blob());
  const c = Object.assign(document.createElement("canvas"), { width: bmp.width, height: bmp.height });
  const g = c.getContext("2d");
  g.drawImage(bmp, 0, 0);
  bmp.close();
  burnStamp(g, stampText(p), c.width, c.height);
  return c;
}
const canvasBlob = (c, type, q) => new Promise((ok, fail) => c.toBlob((b) => (b ? ok(b) : fail(new Error("couldn't make the image"))), type, q));
// Download: the photo with its time (a plain link without script, e.g. a middle-click, gets the file as is).
$("lb-dl").addEventListener("click", async (e) => {
  const p = list()[index];
  if (!p) return;
  e.preventDefault();
  try {
    const blob = await canvasBlob(await stampedCanvas(p), "image/jpeg", 0.95);
    const a = Object.assign(document.createElement("a"), { href: URL.createObjectURL(blob), download: `${p.name}.jpg` });
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 10000);
  } catch (err) {
    toast(`Couldn't make the download: ${err.message}`, true);
  }
});

function applyZoom() {
  const img = $("lb-img"), { b, v } = zoom.base;
  // Keep the photo covering the view where it's bigger than it, centred where smaller.
  const fit = (t, start, size, vStart, vSize) => (size * zoom.s <= vSize ? vStart + vSize / 2 - start - (size * zoom.s) / 2
    : Math.min(Math.max(t, vStart + vSize - start - size * zoom.s), vStart - start));
  zoom.tx = fit(zoom.tx, b.left, b.width, v.left, v.width);
  zoom.ty = fit(zoom.ty, b.top, b.height, v.top, v.height);
  img.style.transition = "none";
  img.style.transformOrigin = "0 0";
  img.style.transform = zoom.s === 1 ? "" : `translate(${zoom.tx}px, ${zoom.ty}px) scale(${zoom.s})`;
  $("lb-view").classList.toggle("zoomed", zoom.s > 1);
  // Zoomed in on the preview: the full size now.
  const p = list()[index];
  if (zoom.s > 1 && p && !img.src.endsWith(fullUrl(p)) && !zoom.loading) {
    zoom.loading = true; clearTimeout(fullTimer);
    swapIn(fullUrl(p), showGen).finally(() => { zoom.loading = false; });
  }
}
// Zooms to s, keeping the photo point under (cx, cy) where it is.
function zoomTo(s, cx, cy, from = zoom) {
  if (!zoom.base) zoom.base = zoomBase();
  const { b } = zoom.base, u = (cx - b.left - from.tx) / from.s, w = (cy - b.top - from.ty) / from.s;
  zoom.s = Math.min(Math.max(s, 1), maxZoom());
  zoom.tx = cx - b.left - zoom.s * u; zoom.ty = cy - b.top - zoom.s * w;
  applyZoom();
}
function resetZoom() {
  Object.assign(zoom, { s: 1, tx: 0, ty: 0, base: null });
  const img = $("lb-img"); img.style.transform = ""; img.style.transformOrigin = "";
  $("lb-view").classList.remove("zoomed");
  placeStamp();
}
// 100% (one photo pixel per screen pixel) at a point, or back to 1×.
function toggle100(cx, cy) {
  if (zoom.s > 1) return resetZoom();
  zoom.base = zoomBase();
  const img = $("lb-img");
  zoomTo(Math.max(2, img.naturalWidth / zoom.base.b.width || 0), cx, cy); // at least 2× (small photos)
}
{
  const view = $("lb-view"), img = $("lb-img");
  const pts = new Map();
  let g = null, pinch = null;
  const SCRUB = 50;
  view.addEventListener("pointerdown", (e) => {
    if (e.target.closest("button") || e.button > 0) return;
    pts.set(e.pointerId, { x: e.clientX, y: e.clientY });
    view.setPointerCapture(e.pointerId);
    if (pts.size === 2) { // a pinch: from the zoom as it is
      const [p, q] = [...pts.values()];
      if (!zoom.base) zoom.base = zoomBase();
      pinch = { d: Math.hypot(p.x - q.x, p.y - q.y), mx: (p.x + q.x) / 2, my: (p.y + q.y) / 2, from: { ...zoom } };
      g = null;
      return;
    }
    g = { x: e.clientX, y: e.clientY, t: Date.now(), dx: 0, horizontal: null, zoomed: zoom.s > 1, tx: zoom.tx, ty: zoom.ty, i0: index, steps: 0 };
  });
  view.addEventListener("pointermove", (e) => {
    if (!pts.has(e.pointerId)) return;
    pts.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (pinch && pts.size === 2) {
      const [p, q] = [...pts.values()], d = Math.hypot(p.x - q.x, p.y - q.y), mx = (p.x + q.x) / 2, my = (p.y + q.y) / 2;
      // zoom about where the fingers started, then follow them as they move
      zoomTo(pinch.from.s * (d / pinch.d), pinch.mx, pinch.my, pinch.from);
      zoom.tx += mx - pinch.mx; zoom.ty += my - pinch.my;
      applyZoom();
      return;
    }
    if (!g) return;
    const dx = e.clientX - g.x, dy = e.clientY - g.y;
    if (g.zoomed) { zoom.tx = g.tx + dx; zoom.ty = g.ty + dy; applyZoom(); g.moved = g.moved || Math.hypot(dx, dy) > 8; return; }
    if (g.horizontal === null && Math.hypot(dx, dy) > 8) g.horizontal = Math.abs(dx) > Math.abs(dy);
    if (g.horizontal) {
      g.dx = dx;
      const want = Math.min(Math.max(g.i0 + Math.trunc(-dx / SCRUB), 0), list().length - 1);
      if (want !== index) { direction = Math.sign(want - index); index = want; g.steps++; show(); }
    }
  });
  const end = (e) => {
    pts.delete(e.pointerId);
    if (pinch) { if (pts.size < 2) { pinch = null; if (zoom.s <= 1.02) resetZoom(); } return; }
    if (!g) return;
    const { dx, horizontal, t, zoomed, steps } = g, moved = Math.hypot(e.clientX - g.x, e.clientY - g.y);
    g = null;
    if (zoomed) { if (e.type === "pointerup" && moved < 10) resetZoom(); return; } // a tap zooms back out
    if (horizontal) {
      // A quick flick shorter than a scrub step still moves one photo.
      if (!steps && Math.abs(dx) > 25 && Date.now() - t < 300) step(dx < 0 ? 1 : -1);
      return;
    }
    if (e.type === "pointerup" && moved < 10) {
      const r = view.getBoundingClientRect(), f = (e.clientX - r.left) / r.width;
      if (f < 1 / 3) step(-1);
      else if (f > 2 / 3) step(1);
      else toggle100(e.clientX, e.clientY);
    }
  };
  view.addEventListener("pointerup", end);
  view.addEventListener("pointercancel", end);
  // The wheel zooms around the pointer, like a photo app (a trackpad pinch,
  // Ctrl + wheel, more finely); scrolling sideways pans when zoomed in.
  view.addEventListener("wheel", (e) => {
    e.preventDefault();
    const dy = e.deltaMode === 1 ? e.deltaY * 40 : e.deltaY; // lines → pixels (Firefox)
    if (!e.ctrlKey && Math.abs(e.deltaX) > Math.abs(dy)) {
      if (zoom.s > 1) { zoom.tx -= e.deltaX; applyZoom(); }
      return;
    }
    zoomTo(zoom.s * Math.exp(-dy * (e.ctrlKey ? 0.01 : 0.003)), e.clientX, e.clientY);
    if (zoom.s <= 1.001) resetZoom();
  }, { passive: false });
  // Safari's own pinch events: keep them from zooming the page.
  for (const ev of ["gesturestart", "gesturechange"]) view.addEventListener(ev, (e) => e.preventDefault());
  addEventListener("resize", () => { if (zoom.s > 1) { const s = zoom.s; resetZoom(); zoom.base = zoomBase(); zoomTo(s, innerWidth / 2, innerHeight / 2); } });
}
$("lb-prev").onclick = () => step(-1);
$("lb-next").onclick = () => step(1);
$("lb-close").onclick = close;
$("lb-fav").onclick = toggleFav;
$("lb-archive").onclick = archiveCurrent;
// Copy: the full-size photo onto the clipboard, as PNG (the image type every
// browser's clipboard takes; it's made here from the JPEG). Browsers allow
// it on secure pages only (HTTPS, ADR 0018). The ClipboardItem is made at
// once, with the image to come, as Safari wants it within the tap.
async function copyCurrent() {
  if (!window.isSecureContext || !navigator.clipboard?.write || !window.ClipboardItem) {
    return toast("Copying photos needs the secure connection", true,
      { label: "Set up", run: () => go("/settings/secure", { replace: true }) });
  }
  const p = list()[index];
  const png = (async () => canvasBlob(await stampedCanvas(p), "image/png"))();
  $("lb-copy").disabled = true;
  try {
    await navigator.clipboard.write([new ClipboardItem({ "image/png": png })]);
    toast(`Copied the photo (${p.width && p.height ? `${p.width} × ${p.height}` : "full size"})`);
  } catch (e) {
    toast(`Couldn't copy the photo: ${e.message}`, true);
  } finally {
    $("lb-copy").disabled = false;
  }
}
$("lb-copy").onclick = copyCurrent;
$("lb-share").onclick = () => shareLink($("lb-title").textContent);

// Delete asks in a dialog in the middle, showing the photo.
function askDelete() {
  $("lb-confirm-img").src = `/photos/thumbs/${list()[index].name}.jpg`;
  $("lb-confirm").hidden = false;
  $("lb-del-no").focus();
}
$("lb-del").onclick = askDelete;
$("lb-del-no").onclick = () => ($("lb-confirm").hidden = true);
$("lb-confirm").onclick = (e) => { if (e.target === $("lb-confirm")) $("lb-confirm").hidden = true; }; // tap outside
$("lb-del-yes").onclick = () => { $("lb-confirm").hidden = true; deleteCurrent(); };
$("lb-del-all").onclick = () => { $("lb-confirm").hidden = true; deleteCurrent(true); };
document.addEventListener("keydown", (e) => {
  if ($("lb").hidden || e.target.matches?.("input, select, textarea")) return;
  if (!$("lb-confirm").hidden) { if (e.key === "Escape") { $("lb-confirm").hidden = true; e.preventDefault(); } return; }
  if (e.key === "Escape") close();
  else if (e.key === "ArrowLeft") step(-1);
  else if (e.key === "ArrowRight") step(1);
  else if (e.key === "f" || e.key === "F") toggleFav();
  else if (e.key === "a" || e.key === "A") archiveCurrent();
  else if (e.key === "z" || e.key === "Z") { const r = $("lb-view").getBoundingClientRect(); toggle100(r.left + r.width / 2, r.top + r.height / 2); }
  else if (e.key === "d" || e.key === "D") $("lb-dl").click();
  else if (e.key === "c" || e.key === "C") copyCurrent();
  else if (e.key === "Delete" || e.key === "Backspace") askDelete();
  else return;
  e.preventDefault();
});
