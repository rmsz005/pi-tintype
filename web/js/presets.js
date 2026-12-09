// The look picker: ready-made looks for a camera profile, each shown as a
// photo of the camera's current view (taken on request, ~20 s for all).
//
// One big viewer. Its zone (the whole frame, the focus spot at 100%, or any
// area you zoom to) is shared by every look, so changing look always shows
// the same pixels. Swipe (when the whole frame shows), the arrows, the
// filmstrip or ← → change look; Compare splits the zone between two looks
// with a divider; Grid shows them all. Picking a look puts its values in the
// draft: review and save as usual.
import { $, toast } from "./dom.js";
import { on } from "./bus.js";
import { req } from "./api.js";
import { S, effective, stage, setEditing } from "./settings.js";
import { timeStr } from "./format.js";

const KEYS = ["contrast", "saturation", "sharpness", "ev"];
let profile = null, presets = [], preview = null, poll = null;
let a = 0, b = 1, side = "a", compare = false, grid = false, zone = "whole";
let v = { z: 1, cx: 0, cy: 0 }, split = 0.5;
let W = 2592, H = 1936; // the preview photos' size

on("open-presets", (name) => open(name)); // the profile editor's Presets button

async function open(name) {
  profile = name;
  $("pr-title").textContent = `Looks for ${name}`;
  $("presets-sheet").hidden = false;
  document.body.style.overflow = "hidden";
  compare = false; side = "a"; grid = false;
  await refresh(true);
}

function close() {
  clearTimeout(poll);
  $("presets-sheet").hidden = true;
  document.body.style.overflow = "";
}

async function refresh(first = false) {
  clearTimeout(poll);
  try {
    const r = await req("GET", "/api/presets");
    presets = r.presets;
    preview = r.preview;
  } catch (e) { toast(e.message, true); return; }
  if (preview.width) { W = preview.width; H = preview.height; }
  if (first) {
    a = Math.max(0, presets.findIndex(isCurrent)); // start on the look in use
    b = (a + 1) % presets.length;
    zone = "whole";
  }
  render();
  if (first && have()) requestAnimationFrame(() => setZone("whole"));
  if (preview.running && !$("presets-sheet").hidden) poll = setTimeout(refresh, 1000);
}

const have = () => preview && preview.profile === profile && preview.taken > 0;
const fmt = (x) => Number(x).toFixed(2).replace(/\.?0+$/, "");
const vals = (p) => `contrast ${fmt(p.contrast)} · colour ${fmt(p.saturation)} · sharpness ${fmt(p.sharpness)}${p.ev ? ` · ${p.ev > 0 ? "+" : ""}${fmt(p.ev)} EV` : ""}`;
const look = () => effective(`profiles.${profile}.look`) || {};
const isCurrent = (p) => KEYS.every((k) => Math.abs((look()[k] ?? 0) - p[k]) < 1e-6);
const url = (p, thumb) => `/api/presets/preview/${p.id}${thumb ? "-thumb" : ""}.jpg?t=${preview.taken}`;
const shown = () => presets[compare && side === "b" ? b : a];

// ---- Rendering ----

function render() {
  const st = $("pr-status"), take = $("pr-take");
  take.disabled = preview.running;
  take.classList.toggle("primary", !have() && !preview.running);
  if (preview.running) {
    st.textContent = preview.profile === profile ? `Taking photo ${Math.min(preview.done + 1, preview.total)} of ${preview.total}… (live view shows each look)`
      : "Photos are being taken for another profile…";
    take.textContent = "Taking…";
  } else {
    st.textContent = have() ? `Photos of ${timeStr(preview.taken).slice(0, 5)}, with this profile's other settings`
      : preview.error ? `The last attempt failed: ${preview.error}` : "No photos yet: take them to see each look on your camera (about 20 s)";
    take.textContent = have() ? "Retake" : "Take photos";
  }
  const gridShown = grid || !have();
  $("pr-viewer").hidden = gridShown;
  $("pr-grid").hidden = !gridShown;
  for (const id of ["pr-compare", "pr-grid-btn"]) $(id).disabled = !have();
  for (const btn of document.querySelectorAll("#pr-zone button")) btn.disabled = !have() || grid;
  $("pr-compare").setAttribute("aria-pressed", String(compare));
  $("pr-grid-btn").setAttribute("aria-pressed", String(grid));
  if (gridShown) renderGrid(); else renderViewer();
  renderStrip();
  const p = shown(), cur = isCurrent(p);
  $("pr-name").textContent = p.name + (compare ? ` (${side.toUpperCase()})` : "");
  $("pr-vals").textContent = vals(p);
  $("pr-use").textContent = cur ? "In use" : `Use ${p.name}`;
  $("pr-use").disabled = cur;
}

function renderViewer() {
  setSrc($("pr-img-a"), presets[a]);
  setSrc($("pr-img-b"), presets[b]);
  $("pr-layer-b").hidden = $("pr-divider").hidden = $("pr-tag-a").hidden = $("pr-tag-b").hidden = !compare;
  $("pr-tag-a").innerHTML = `<i>A</i>${presets[a].name}`;
  $("pr-tag-b").innerHTML = `<i>B</i>${presets[b].name}`;
  $("pr-tag-a").classList.toggle("active", side === "a");
  $("pr-tag-b").classList.toggle("active", side === "b");
  place();
}

// The thumbnail at once (cached), the full photo when it has loaded.
function setSrc(img, p) {
  const full = url(p, false);
  if (img.dataset.full === full) return;
  img.dataset.full = full;
  img.src = url(p, true);
  const im = new Image();
  im.src = full;
  im.decode().then(() => { if (img.dataset.full === full) img.src = full; }).catch(() => {});
}

function renderStrip() {
  const strip = $("pr-strip");
  strip.innerHTML = presets.map((p, i) => `<button role="option" data-i="${i}" aria-selected="${i === (compare && side === "b" ? b : a)}"
    class="${i === a ? "on-a" : ""} ${compare && i === b ? "on-b" : ""} ${isCurrent(p) ? "current" : ""}" title="${p.name}: ${vals(p)}">
    ${have() ? `<img alt="" src="${url(p, true)}">` : `<span class="ph"></span>`}<span>${p.name}</span></button>`).join("");
  strip.querySelector('[aria-selected="true"]')?.scrollIntoView({ inline: "center", block: "nearest" });
}

function renderGrid() {
  const g = $("pr-grid");
  g.innerHTML = "";
  presets.forEach((p, i) => {
    const cur = isCurrent(p);
    const card = document.createElement("article");
    card.className = "pr-card" + (cur ? " current" : "");
    card.innerHTML = `
      <button class="pr-shot" aria-label="Look at ${p.name}" ${have() ? "" : "disabled"}>${have() ? `<img alt="" loading="lazy">` : `<span>${preview.running ? "…" : "No photo yet"}</span>`}</button>
      <div class="pr-text"><b></b>${cur ? `<small class="pr-badge">in use</small>` : ""}<span class="pr-note"></span><span class="pr-vals"></span></div>
      <button class="pr-use" ${cur ? "disabled" : ""}>${cur ? "In use" : "Use this look"}</button>`;
    card.querySelector("b").textContent = p.name;
    card.querySelector(".pr-note").textContent = p.note;
    card.querySelector(".pr-vals").textContent = vals(p);
    if (have()) {
      card.querySelector("img").src = url(p, true);
      card.querySelector(".pr-shot").onclick = () => { a = i; grid = false; compare = false; side = "a"; render(); requestAnimationFrame(() => setZone(zone)); };
    }
    card.querySelector(".pr-use").onclick = () => use(p);
    g.appendChild(card);
  });
}

// ---- The zone: zoom and position, shared by every look ----

const viewer = $("pr-viewer");
const box = () => viewer.getBoundingClientRect();
const fitZ = () => { const r = box(); return Math.min(r.width / W, r.height / H); };

function place() {
  const r = box();
  if (!r.width) return;
  v.z = Math.min(Math.max(v.z, fitZ()), 4);
  const hw = r.width / 2 / v.z, hh = r.height / 2 / v.z;
  v.cx = W * v.z <= r.width ? W / 2 : Math.min(Math.max(v.cx, hw), W - hw);
  v.cy = H * v.z <= r.height ? H / 2 : Math.min(Math.max(v.cy, hh), H - hh);
  for (const img of [$("pr-img-a"), $("pr-img-b")]) {
    img.style.width = `${W}px`;
    img.style.height = `${H}px`;
    img.style.transform = `translate(${r.width / 2 - v.cx * v.z}px, ${r.height / 2 - v.cy * v.z}px) scale(${v.z})`;
  }
  viewer.style.setProperty("--split", `${split * 100}%`);
  const zoomed = v.z > fitZ() * 1.02;
  $("pr-hud").textContent = `${Math.round(v.z * 100)}%`;
  viewer.classList.toggle("drawing", zone === "custom" && !zoomed);
  $("pr-hint").textContent = zone === "custom" && !zoomed ? "Draw a box around what you want to compare"
    : compare ? "" : !zoomed ? (matchMedia("(pointer: coarse)").matches ? "Swipe to change look" : "") : "";
}

function setZone(z) {
  zone = z;
  for (const btn of document.querySelectorAll("#pr-zone button")) btn.setAttribute("aria-pressed", String(btn.dataset.zone === z));
  const spot = S?.focus?.spot || { x: 0.5, y: 0.5 };
  if (z === "focus") v = { z: 1, cx: spot.x * W, cy: spot.y * H }; // one sensor pixel per screen pixel
  else v = { z: fitZ(), cx: W / 2, cy: H / 2 }; // whole frame; custom starts from it (draw a box)
  place();
}
const markCustom = () => {
  zone = "custom";
  for (const btn of document.querySelectorAll("#pr-zone button")) btn.setAttribute("aria-pressed", String(btn.dataset.zone === "custom"));
};

function step(d) {
  if (!have() || grid) return;
  if (compare && side === "b") b = (b + d + presets.length) % presets.length;
  else a = (a + d + presets.length) % presets.length;
  render();
}

// Gestures: pinch and wheel zoom, drag pans when zoomed (draws a box in
// Custom), swipe changes look on the whole frame, the divider drags.
{
  const pts = new Map();
  let g = null;
  const toImg = (x, y) => { const r = box(); return { x: v.cx + (x - r.left - r.width / 2) / v.z, y: v.cy + (y - r.top - r.height / 2) / v.z }; };
  viewer.addEventListener("pointerdown", (e) => {
    if (e.target.closest("button")) return;
    viewer.setPointerCapture(e.pointerId);
    pts.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (pts.size === 2) {
      const [p, q] = [...pts.values()];
      g = { pinch: Math.hypot(p.x - q.x, p.y - q.y), z: v.z, mid: toImg((p.x + q.x) / 2, (p.y + q.y) / 2) };
      $("pr-box").hidden = true;
      return;
    }
    const r = box(), zoomed = v.z > fitZ() * 1.02;
    const onDivider = compare && Math.abs(e.clientX - (r.left + split * r.width)) < 26;
    g = { x: e.clientX, y: e.clientY, cx: v.cx, cy: v.cy, mode: onDivider ? "split" : zone === "custom" && !zoomed ? "box" : zoomed ? "pan" : "swipe" };
  });
  viewer.addEventListener("pointermove", (e) => {
    if (!g || !pts.has(e.pointerId)) return;
    pts.set(e.pointerId, { x: e.clientX, y: e.clientY });
    const r = box();
    if (g.pinch) {
      if (pts.size < 2) return;
      const [p, q] = [...pts.values()];
      v.z = g.z * Math.hypot(p.x - q.x, p.y - q.y) / g.pinch;
      v.cx = g.mid.x; v.cy = g.mid.y;
      markCustom(); place();
    } else if (g.mode === "split") {
      split = Math.min(Math.max((e.clientX - r.left) / r.width, 0.02), 0.98);
      place();
    } else if (g.mode === "pan") {
      v.cx = g.cx - (e.clientX - g.x) / v.z;
      v.cy = g.cy - (e.clientY - g.y) / v.z;
      markCustom(); place();
    } else if (g.mode === "box") {
      const el = $("pr-box");
      el.hidden = false;
      el.style.left = `${Math.min(g.x, e.clientX) - r.left}px`;
      el.style.top = `${Math.min(g.y, e.clientY) - r.top}px`;
      el.style.width = `${Math.abs(e.clientX - g.x)}px`;
      el.style.height = `${Math.abs(e.clientY - g.y)}px`;
    }
  });
  const end = (e) => {
    pts.delete(e.pointerId);
    if (!g) return;
    if (g.pinch) { if (!pts.size) g = null; return; }
    const dx = e.clientX - g.x, dy = e.clientY - g.y;
    if (g.mode === "box") {
      $("pr-box").hidden = true;
      if (Math.abs(dx) > 20 && Math.abs(dy) > 20) {
        const p = toImg(g.x, g.y), q = toImg(e.clientX, e.clientY), r = box();
        v = { z: Math.min(r.width / Math.abs(q.x - p.x), r.height / Math.abs(q.y - p.y)), cx: (p.x + q.x) / 2, cy: (p.y + q.y) / 2 };
        place();
      }
    } else if (g.mode === "swipe" && e.type === "pointerup" && Math.abs(dx) > 50 && Math.abs(dx) > 2 * Math.abs(dy)) {
      step(dx < 0 ? 1 : -1);
    }
    g = null;
  };
  viewer.addEventListener("pointerup", end);
  viewer.addEventListener("pointercancel", end);
  viewer.addEventListener("wheel", (e) => {
    e.preventDefault();
    const p = toImg(e.clientX, e.clientY), r = box();
    const nz = Math.min(Math.max(v.z * Math.exp(-e.deltaY * 0.0015), fitZ()), 4);
    v.cx = p.x - (e.clientX - r.left - r.width / 2) / nz;
    v.cy = p.y - (e.clientY - r.top - r.height / 2) / nz;
    v.z = nz;
    markCustom(); place();
  }, { passive: false });
  viewer.addEventListener("dblclick", () => setZone(zone === "focus" ? "whole" : "focus"));
  new ResizeObserver(() => { if (zone === "whole") v.z = fitZ(); place(); }).observe(viewer);
}

// ---- Actions ----

function use(p) {
  for (const k of KEYS) stage(`profiles.${profile}.look.${k}`, p[k]);
  setEditing(profile);
  close();
  toast(`${p.name} is in the draft for ${profile}: review and save`);
}

$("pr-take").onclick = async () => {
  try {
    const r = await req("POST", "/api/presets/preview", { profile });
    preview = r.preview;
    render();
    poll = setTimeout(() => refresh(true), 1000);
  } catch (e) { toast(e.message, true); }
};
$("pr-close").onclick = close;
$("pr-use").onclick = () => use(shown());
$("pr-prev").onclick = () => step(-1);
$("pr-next").onclick = () => step(1);
$("pr-tag-a").onclick = () => { side = "a"; render(); };
$("pr-tag-b").onclick = () => { side = "b"; render(); };
$("pr-compare").onclick = () => {
  compare = !compare;
  grid = false;
  if (compare && b === a) b = (a + 1) % presets.length;
  side = compare ? "b" : "a";
  split = 0.5;
  render();
};
$("pr-grid-btn").onclick = () => { grid = !grid; render(); if (!grid) requestAnimationFrame(place); };
for (const btn of document.querySelectorAll("#pr-zone button")) btn.onclick = () => setZone(btn.dataset.zone);
$("pr-strip").onclick = (e) => {
  const btn = e.target.closest("[data-i]");
  if (!btn) return;
  const i = Number(btn.dataset.i);
  if (grid || !have()) { a = i; grid = false; render(); requestAnimationFrame(() => setZone(zone)); return; }
  if (compare && side === "b") b = i; else a = i;
  render();
};
document.addEventListener("keydown", (e) => {
  if ($("presets-sheet").hidden || e.metaKey || e.ctrlKey || e.altKey) return;
  const k = e.key;
  if (k === "Escape") close();
  else if (k === "ArrowLeft") step(-1);
  else if (k === "ArrowRight") step(1);
  else if (k === "c" || k === "C") $("pr-compare").click();
  else if (k === "g" || k === "G") $("pr-grid-btn").click();
  else if (k === "w" || k === "W") setZone("whole");
  else if (k === "s" || k === "S") setZone("focus");
  else return;
  e.preventDefault();
  e.stopPropagation();
}, true);
