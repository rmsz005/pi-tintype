// The photo gallery: grouped by day, filterable and sortable; select photos
// (one by one, by range or by day) to favourite, archive or delete them;
// plus the Take photo button. The photo list (without archived photos) is
// announced as a "photos" event.
import { $, toast } from "./dom.js";
import { dayKey, dayLabel, timeStr, fmtBytes, daysSig } from "./format.js";
import { req } from "./api.js";
import { on, emit } from "./bus.js";
import { openLightbox, closeLightbox, shownPhoto } from "./lightbox.js";
import { go, setURL } from "./url.js";
import { few } from "./compact.js";

let photos = [];          // newest first, as returned by the server (archived ones too)
let view = [];            // photos currently shown (filtered + sorted)
let filter = "all", sortDir = "desc", newName = null, version = null, loaded = false;
const selected = new Set(); // names
let selectMode = false;     // "Select" tapped: taps pick photos even before the first one
let anchor = null;          // index in view of the last photo clicked, for shift-click ranges
const FOLD_KEY = "tintype.folded-days";
const folded = new Set(load(FOLD_KEY)); // days folded away, kept per device
const COMPACT_KEY = "tintype.compact";
let compact = false;        // Compact view: 6 photos a day (3 day, 3 night), kept per device
try { compact = localStorage.getItem(COMPACT_KEY) === "1"; } catch {}
const total = new Map();    // day -> photos of the day in the filter, for "6 of 40" in Compact

function load(key) { try { return JSON.parse(localStorage.getItem(key) || "[]"); } catch { return []; } }

export async function loadPhotos() {
  const out = await req("GET", "/api/photos", null, 30000);
  photos = out.photos.map(([name, taken, fav, source, archived, day, , profile]) => ({ name, taken, fav, source, archived: !!archived, day: day || 0, profile: profile || "" }));
  loaded = true;
  changed();
  if (wantPhoto) showPhoto(wantPhoto);
}

// Reload when the server's photo library changed (e.g. a timelapse photo).
on("status", (st) => {
  if (version !== null && st.photos.version !== version) loadPhotos().catch(() => {});
  version = st.photos.version;
});

// The server numbers the photos' days: ask again when the days or plantings change.
let shownSig = null;
on("settings", () => {
  const was = shownSig;
  shownSig = daysSig();
  if (was !== null && was !== shownSig) loadPhotos().catch(() => {});
});

// The rest of the page (player, poster) only ever sees photos that aren't archived.
function changed() {
  for (const n of [...selected]) if (!photos.some((p) => p.name === n)) selected.delete(n);
  render();
  emit("photos", photos.filter((p) => !p.archived));
}

const shown = (p) => (filter === "archived" ? p.archived
  : !p.archived && (filter === "all" || (filter === "fav" ? p.fav : p.source === filter)));

function render() {
  view = photos.filter(shown);
  total.clear();
  for (const p of view) total.set(dayKey(p.taken), (total.get(dayKey(p.taken)) || 0) + 1);
  if (compact) { // the picks are made on the newest-first list, so both sort orders show the same photos
    const byK = new Map();
    for (const p of view) byK.set(dayKey(p.taken), [...(byK.get(dayKey(p.taken)) || []), p]);
    const keep = new Set([...byK.values()].flatMap((day) => few(day)));
    view = view.filter((p) => keep.has(p));
  }
  if (sortDir === "asc") view = [...view].reverse();
  const live = photos.filter((p) => !p.archived), archived = photos.length - live.length;
  const favs = live.filter((p) => p.fav).length;
  $("g-count").textContent = `${live.length} photo${live.length === 1 ? "" : "s"}${favs ? ` · ${favs} ★` : ""}${archived ? ` · ${archived} archived` : ""}`;

  const body = $("g-body"), jump = $("g-jump");
  body.innerHTML = "";
  jump.length = 1;
  if (!view.length) {
    const why = { fav: "No favourites yet. Open a photo and press F, or select photos and tap Favourite.", timelapse: "No timelapse photos yet.",
      manual: "No manual photos yet.", all: "No photos yet. Use “Take photo” above.",
      archived: "Nothing archived. Select photos and tap Archive to move them here without deleting them." }[filter];
    body.innerHTML = `<div class="empty">${why}</div>`;
    updateSelection();
    return;
  }
  const byDay = new Map();
  view.forEach((p, i) => {
    const k = dayKey(p.taken);
    if (!byDay.has(k)) byDay.set(k, []);
    byDay.get(k).push([p, i]);
  });
  const frag = document.createDocumentFragment();
  for (const [k, items] of byDay) {
    const sec = document.createElement("div");
    sec.className = `day${folded.has(k) ? " collapsed" : ""}`; sec.id = `day-${k}`; sec.dataset.day = k;
    // A planting's Day N: one, or a span when the day isn't the planting's (Day number only).
    const ages = items.map(([p]) => p.day).filter(Boolean), lo = Math.min(...ages), hi = Math.max(...ages);
    const age = ages.length ? `<em class="day-age">Day ${lo === hi ? lo : `${lo}–${hi}`}</em>` : "";
    sec.innerHTML = `<h3 class="day-head"><button class="check day-check" aria-label="Select all photos of ${dayLabel(k)}"></button>` +
      `<button class="day-toggle" aria-expanded="${!folded.has(k)}" title="Fold or unfold this day"><span>${dayLabel(k)}</span> <small>${compact ? `${items.length} of ${total.get(k)}` : items.length}</small>${age}` +
      `<svg class="chev" viewBox="0 0 16 16" aria-hidden="true"><path d="M4 6l4 4 4-4" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/></svg></button></h3><div class="grid"></div>`;
    const grid = sec.querySelector(".grid");
    let html = "";
    for (const [p, i] of items) {
      html += `<a class="tile${p.name === newName ? " new" : ""}" href="/photo/${p.name}" draggable="false" data-i="${i}" title="${dayLabel(k)} ${timeStr(p.taken)}">` +
        `<img loading="lazy" decoding="async" src="/photos/thumbs/${p.name}.jpg" alt="">` +
        `<span class="t-time">${timeStr(p.taken).slice(0, 5)}</span>${p.fav ? '<span class="t-fav">★</span>' : ""}` +
        `<span class="check t-check" aria-hidden="true"></span></a>`;
    }
    grid.innerHTML = html;
    frag.appendChild(sec);
    jump.add(new Option(`${dayLabel(k)} (${items.length})`, k));
  }
  body.appendChild(frag);
  updateSelection();
  requestAnimationFrame(buildScrubber);
}

// ---- Date scrubber (phones and desktop): a track on the right edge with
// the days at their place in the list; drag it to fly through the library.
const scrub = $("scrubber");
let scrubDays = []; // [{key, label, top}] in page coordinates
const shortDay = (k) => new Date(`${k}T12:00`).toLocaleDateString(undefined, { month: "short", day: "numeric" });
const scrollRange = () => Math.max(document.documentElement.scrollHeight - innerHeight, 1);

function buildScrubber() {
  const days = new Set(view.map((p) => dayKey(p.taken))).size;
  const visible = document.body.dataset.tab === "photos" && days > 1 && scrollRange() > innerHeight;
  scrub.hidden = !visible;
  if (!visible) return;
  scrubDays = [...$("g-body").querySelectorAll(".day")].map((sec) => ({
    key: sec.dataset.day, label: shortDay(sec.dataset.day), top: sec.getBoundingClientRect().top + scrollY }));
  const marks = scrub.querySelector(".scrub-marks");
  marks.innerHTML = "";
  let last = -99;
  for (const d of scrubDays) {
    const f = Math.min(d.top / scrollRange(), 1);
    if ((f - last) * scrub.clientHeight < 22) continue; // keep labels apart
    last = f;
    const m = document.createElement("span");
    m.style.top = `${f * 100}%`;
    m.textContent = d.label;
    marks.appendChild(m);
  }
  placeThumb();
}

function placeThumb() {
  if (scrub.hidden) return;
  scrub.querySelector(".scrub-thumb").style.top = `${(scrollY / scrollRange()) * 100}%`;
}

function dayAt(y) {
  let k = scrubDays[0];
  for (const d of scrubDays) if (d.top <= y + 120) k = d;
  return k;
}

{
  let dragging = false;
  const seek = (e) => {
    const r = scrub.getBoundingClientRect();
    const f = Math.min(Math.max((e.clientY - r.top) / r.height, 0), 1);
    scrollTo(0, f * scrollRange());
    const d = dayAt(f * scrollRange());
    const bubble = scrub.querySelector(".scrub-bubble");
    bubble.textContent = d ? dayLabel(d.key) : "";
    bubble.style.top = `${f * 100}%`;
  };
  scrub.addEventListener("pointerdown", (e) => { dragging = true; scrub.setPointerCapture(e.pointerId); scrub.classList.add("active"); seek(e); e.preventDefault(); });
  scrub.addEventListener("pointermove", (e) => { if (dragging) seek(e); });
  const end = () => { dragging = false; scrub.classList.remove("active"); };
  scrub.addEventListener("pointerup", end);
  scrub.addEventListener("pointercancel", end);
  let raf = 0;
  addEventListener("scroll", () => { if (!raf) raf = requestAnimationFrame(() => { raf = 0; placeThumb(); }); }, { passive: true });
  addEventListener("resize", () => requestAnimationFrame(buildScrubber));
  on("tab", () => requestAnimationFrame(buildScrubber));
}

// ---- Selecting ----
// Mouse: the check circle on a photo (shift-click for a range). Touch: press
// and hold a photo. Once something is selected, a click or tap adds or
// removes; the day's circle selects the whole day.

function updateSelection() {
  const n = selected.size, on = n > 0 || selectMode;
  document.body.classList.toggle("selecting", on);
  $("g-select").textContent = on ? "Cancel" : "Select";
  for (const t of $("g-body").querySelectorAll(".tile")) t.classList.toggle("selected", selected.has(view[t.dataset.i].name));
  for (const sec of $("g-body").querySelectorAll(".day")) {
    const names = dayNames(sec.dataset.day), on = names.filter((x) => selected.has(x)).length;
    sec.classList.toggle("all-selected", on > 0 && on === names.length);
    sec.classList.toggle("some-selected", on > 0 && on < names.length);
  }
  $("selbar").hidden = !on;
  $("sel-confirm").hidden = true;
  if (!on) return;
  for (const id of ["sel-fav", "sel-archive", "sel-delete"]) $(id).disabled = n === 0;
  $("sel-count").textContent = n ? `${n} selected` : "Select photos";
  const picked = photos.filter((p) => selected.has(p.name));
  const allFav = picked.every((p) => p.fav);
  $("sel-fav").textContent = allFav ? "☆ Unfavourite" : "★ Favourite";
  $("sel-archive").textContent = filter === "archived" ? "Restore" : "Archive";
  $("sel-all").hidden = view.every((p) => selected.has(p.name));
}

const dayNames = (k) => view.filter((p) => dayKey(p.taken) === k).map((p) => p.name);

function toggle(i, range = false) {
  if (range && anchor !== null) {
    const [a, b] = [Math.min(anchor, i), Math.max(anchor, i)];
    for (let j = a; j <= b; j++) selected.add(view[j].name);
  } else {
    const n = view[i].name;
    selected.has(n) ? selected.delete(n) : selected.add(n);
  }
  anchor = i;
  updateSelection();
}

export function clearSelection() {
  selected.clear();
  selectMode = false;
  anchor = null;
  updateSelection();
}

{
  const body = $("g-body");
  let press = null, suppressClick = false;
  body.addEventListener("pointerdown", (e) => {
    const tile = e.target.closest(".tile");
    if (press) { clearTimeout(press.timer); press = null; return; } // a second finger: a pinch, not a hold
    if (!tile || e.pointerType === "mouse") return;
    press = { x: e.clientX, y: e.clientY, timer: setTimeout(() => {
      toggle(Number(tile.dataset.i));
      suppressClick = true;
      navigator.vibrate?.(12);
      press = null;
    }, 450) };
  });
  const cancel = (e) => {
    if (!press) return;
    if (e.type !== "pointermove" || Math.hypot(e.clientX - press.x, e.clientY - press.y) > 10) { clearTimeout(press.timer); press = null; }
  };
  for (const ev of ["pointermove", "pointerup", "pointercancel"]) body.addEventListener(ev, cancel);
  body.addEventListener("touchstart", (e) => { if (e.touches.length > 1 && press) { clearTimeout(press.timer); press = null; } }, { passive: true });
  body.addEventListener("contextmenu", (e) => { if (e.target.closest(".tile")) e.preventDefault(); }); // long-press menu on phones
  // Tiles are links to their photo (/photo/<name>): middle-click, Ctrl/⌘-click
  // and the browser's "open in new tab" open the photo in another tab, like
  // a photo app; a plain click opens it here (or selects).
  body.addEventListener("click", (e) => {
    if (e.target.closest(".tile")) {
      if (e.metaKey || e.ctrlKey) return; // the browser opens it in a new tab
      e.preventDefault(); // handled here
    }
    if (suppressClick) { suppressClick = false; return; }
    const fold = e.target.closest(".day-toggle");
    if (fold) {
      const sec = fold.closest(".day"), k = sec.dataset.day;
      const isFolded = sec.classList.toggle("collapsed");
      fold.setAttribute("aria-expanded", String(!isFolded));
      isFolded ? folded.add(k) : folded.delete(k);
      try { localStorage.setItem(FOLD_KEY, JSON.stringify([...folded])); } catch {}
      requestAnimationFrame(buildScrubber);
      return;
    }
    const dayBtn = e.target.closest(".day-check");
    if (dayBtn) {
      const names = dayNames(dayBtn.closest(".day").dataset.day);
      const all = names.every((n) => selected.has(n));
      for (const n of names) all ? selected.delete(n) : selected.add(n);
      updateSelection();
      return;
    }
    const tile = e.target.closest(".tile");
    if (!tile) return;
    const i = Number(tile.dataset.i);
    if (e.target.closest(".t-check") || selected.size || selectMode || e.shiftKey) toggle(i, e.shiftKey);
    else open(i);
  });
  body.addEventListener("keydown", (e) => {
    const tile = e.target.closest(".tile");
    if (!tile || (e.key !== "Enter" && e.key !== " ")) return;
    e.preventDefault();
    const i = Number(tile.dataset.i);
    if (e.key === " " || selected.size || selectMode) toggle(i, e.shiftKey);
    else open(i);
  });
}
document.addEventListener("keydown", (e) => {
  if (!$("sel-confirm").hidden) { if (e.key === "Escape") { $("sel-confirm").hidden = true; e.preventDefault(); } return; }
  if (e.target.matches?.("input, select, textarea") || !$("lb").hidden) return;
  if (e.key === "Escape" && (selected.size || selectMode)) { clearSelection(); e.preventDefault(); }
  if ((e.metaKey || e.ctrlKey) && e.key === "a" && selected.size) { for (const p of view) selected.add(p.name); updateSelection(); e.preventDefault(); }
});

const viewerActs = {
  changed,
  removed: (name) => { photos = photos.filter((x) => x.name !== name); changed(); },
  archive: (name, archived) => batch(archived ? "archive" : "unarchive", [name]),
};
// The photo viewer is a screen of its own, /photo/<name> (url.js): opening a
// photo goes there, and the address opens the viewer, from a tap here, from
// the Live tab, or from a link or a reload. The photos you swipe through are
// the ones you opened it from: this view (filter and order), or, from
// elsewhere, every photo in the gallery (the archive, for an archived one).
let viewerFrom = null; // {name, list} of the photo being opened from here

function open(i) {
  viewerFrom = { name: view[i].name, list: () => view };
  go(`/photo/${view[i].name}`);
}

let wantPhoto = null; // a /photo/ address waiting for the photo list
function showPhoto(name) {
  if (shownPhoto() === name) return;
  if (!loaded) { wantPhoto = name; return; }
  const p = photos.find((x) => x.name === name);
  if (!p) {
    toast("That photo isn't on the Pi any more", true);
    return go("/photos", { replace: true });
  }
  const list = viewerFrom?.name === name ? viewerFrom.list : () => photos.filter((x) => x.archived === p.archived);
  viewerFrom = null;
  const i = list().findIndex((x) => x.name === name);
  openLightbox(list, Math.max(i, 0), viewerActs);
}

// The address: the viewer, a day to scroll to (/photos/2026-10-03), a filter (?show=fav).
on("route", ({ segs, query }) => {
  if (segs[0] === "photo" && segs[1]) showPhoto(segs[1]);
  else { wantPhoto = null; closeLightbox(); }
  if (segs[0] === "photos") {
    const want = query.get("show") || "all";
    if (want !== filter && document.querySelector(`[data-filter="${want}"]`)) setFilter(want);
    if (segs[1]) requestAnimationFrame(() => document.getElementById(`day-${segs[1]}`)?.scrollIntoView({ block: "start" }));
  }
});

// Applies an action to photos on the Pi, then here. Archive and restore can
// be undone from the notice; delete asks first (in the bar) and can't.
async function batch(action, names, storage = false) {
  try {
    const out = await req("POST", "/api/photos/batch", { action, names, storage }, 60000);
    const set = new Set(names);
    if (action === "delete") photos = photos.filter((p) => !set.has(p.name));
    for (const p of photos) {
      if (!set.has(p.name)) continue;
      if (action === "archive" || action === "unarchive") p.archived = action === "archive";
      if (action === "fav" || action === "unfav") p.fav = action === "fav";
    }
    for (const n of names) selected.delete(n);
    if (!selected.size) selectMode = false; // done: back to browsing
    changed();
    const count = `${out.done} photo${out.done === 1 ? "" : "s"}`;
    if (action === "archive") toast(`Archived ${count}`, false, { label: "Undo", run: () => batch("unarchive", names) });
    else if (action === "unarchive") toast(`Restored ${count} to the gallery`, false, { label: "Undo", run: () => batch("archive", names) });
    else if (action === "delete") toast(storage ? `Deleted ${count}, with their copies in storage` : `Deleted ${count}`);
    else toast(action === "fav" ? `Added ${count} to favourites` : `Removed ${count} from favourites`);
    return out;
  } catch (e) { toast(e.message, true); }
}

$("sel-clear").onclick = clearSelection;
$("g-select").onclick = () => { if (selectMode || selected.size) clearSelection(); else { selectMode = true; updateSelection(); } };
$("sel-all").onclick = () => { for (const p of view) selected.add(p.name); updateSelection(); };
$("sel-fav").onclick = () => {
  const names = [...selected], allFav = photos.filter((p) => selected.has(p.name)).every((p) => p.fav);
  batch(allFav ? "unfav" : "fav", names);
};
$("sel-archive").onclick = () => batch(filter === "archived" ? "unarchive" : "archive", [...selected]);
$("sel-delete").onclick = () => {
  const names = view.filter((p) => selected.has(p.name)).map((p) => p.name), n = names.length;
  $("sel-confirm-title").textContent = n === 1 ? "Delete this photo?" : `Delete ${n} photos?`;
  $("sel-confirm-thumbs").innerHTML = names.slice(0, 3).map((x) => `<img alt="" src="/photos/thumbs/${x}.jpg">`).join("");
  $("sel-confirm-text").textContent = `${n === 1 ? "It's" : "They're"} deleted from the Pi for good: this can't be undone. ` +
    `To keep ${n === 1 ? "it" : "them"} out of sight instead, archive ${n === 1 ? "it" : "them"}.`;
  $("sel-confirm").hidden = false;
  $("sel-del-no").focus();
};
$("sel-del-no").onclick = () => ($("sel-confirm").hidden = true);
$("sel-confirm").onclick = (e) => { if (e.target === $("sel-confirm")) $("sel-confirm").hidden = true; }; // tap outside
$("sel-del-yes").onclick = () => { $("sel-confirm").hidden = true; batch("delete", [...selected]); };
$("sel-del-all").onclick = () => { $("sel-confirm").hidden = true; batch("delete", [...selected], true); };

function setFilter(f) {
  filter = f;
  for (const x of document.querySelectorAll("[data-filter]")) x.setAttribute("aria-pressed", String(x.dataset.filter === f));
  selected.clear(); anchor = null;
  render();
}
for (const b of document.querySelectorAll("[data-filter]")) {
  b.onclick = () => {
    setFilter(b.dataset.filter);
    setURL(filter === "all" ? "/photos" : `/photos?show=${filter}`);
  };
}
{
  const btn = $("g-compact");
  btn.setAttribute("aria-pressed", String(compact));
  btn.onclick = () => {
    compact = !compact;
    btn.setAttribute("aria-pressed", String(compact));
    try { localStorage.setItem(COMPACT_KEY, compact ? "1" : "0"); } catch {}
    selected.clear(); anchor = null;
    render();
  };
}
$("g-sort").onchange = (e) => { sortDir = e.target.value; render(); };
$("g-jump").onchange = (e) => {
  if (e.target.value) {
    document.getElementById(`day-${e.target.value}`)?.scrollIntoView({ behavior: "smooth" });
    setURL(`/photos/${e.target.value}${filter === "all" ? "" : `?show=${filter}`}`);
  }
  e.target.value = "";
};
// ---- Thumbnail size, like a photo app: pinch the grid ----
// Phones: a pinch changes how many photos a row holds (2 to 8; 4 to start).
// Desktop: a trackpad pinch (or Ctrl + scroll) and the slider set the
// thumbnail width. The page itself doesn't zoom; the photo under your
// fingers stays where it is. Each device keeps its size.
const phone = () => matchMedia("(max-width: 899px)").matches;
const root = document.documentElement;
let cols = 4, tile = 180;
try {
  cols = Math.min(Math.max(Number(localStorage.getItem("tintype.cols")) || 4, 2), 8);
  tile = Math.min(Math.max(Number(localStorage.getItem("tintype.tile")) || 180, 110), 360);
} catch {}
function applySize() {
  root.style.setProperty("--cols", cols);
  root.style.setProperty("--tile", `${tile}px`);
  $("g-size").value = tile;
  $("g-body").dataset.dense = String(phone() && cols >= 6); // too small for the time
}
applySize();
// Changes the size, keeping the tile at (x, y) on screen where it was.
function resize(change, x, y) {
  const anchor = document.elementFromPoint(x, y)?.closest(".tile"), before = anchor?.getBoundingClientRect().top;
  const was = phone() ? cols : tile;
  change();
  if ((phone() ? cols : tile) === was) return;
  applySize();
  if (anchor) window.scrollBy(0, anchor.getBoundingClientRect().top - before);
  try { localStorage.setItem("tintype.cols", cols); localStorage.setItem("tintype.tile", tile); } catch {}
  requestAnimationFrame(buildScrubber);
}
$("g-size").oninput = (e) => resize(() => { tile = Number(e.target.value); }, innerWidth / 2, innerHeight / 2);
{
  const body = $("g-body");
  let pinch = null;
  const spread = (t) => Math.hypot(t[0].clientX - t[1].clientX, t[0].clientY - t[1].clientY);
  body.addEventListener("touchstart", (e) => {
    if (e.touches.length === 2) pinch = { d: spread(e.touches), cols, tile };
  }, { passive: true });
  body.addEventListener("touchmove", (e) => {
    if (!pinch || e.touches.length !== 2) return;
    e.preventDefault(); // the grid zooms, not the page
    const k = spread(e.touches) / pinch.d, x = (e.touches[0].clientX + e.touches[1].clientX) / 2, y = (e.touches[0].clientY + e.touches[1].clientY) / 2;
    resize(() => {
      cols = Math.min(Math.max(Math.round(pinch.cols / k), 2), 8);
      tile = Math.min(Math.max(Math.round(pinch.tile * k / 10) * 10, 110), 360);
    }, x, y);
  }, { passive: false });
  body.addEventListener("touchend", (e) => { if (e.touches.length < 2) pinch = null; });
  // Safari's own pinch events: keep them from zooming the page.
  for (const ev of ["gesturestart", "gesturechange"]) body.addEventListener(ev, (e) => e.preventDefault());
  // A trackpad pinch arrives as Ctrl + wheel.
  addEventListener("wheel", (e) => {
    if (!e.ctrlKey || document.body.dataset.tab !== "photos" || !$("lb").hidden || !$("player").hidden) return;
    e.preventDefault();
    resize(() => {
      if (phone()) cols = Math.min(Math.max(cols + Math.sign(e.deltaY), 2), 8);
      else tile = Math.min(Math.max(Math.round(tile * Math.exp(-e.deltaY * 0.01)), 110), 360);
    }, e.clientX, e.clientY);
  }, { passive: false });
}

// Take photo (on the Live tab). The hint only shows while it's working.
$("btn-shoot").title = "Full resolution, about 2 s. Live view keeps running. (P)";
$("btn-shoot").onclick = async () => {
  const btn = $("btn-shoot"), label = btn.querySelector("span");
  btn.disabled = true; label.textContent = "Capturing…";
  $("shoot-hint").textContent = "Taking a full-resolution photo…";
  try {
    const p = await req("POST", "/api/photo", null, 60000);
    newName = p.name;
    photos.unshift(p);
    changed();
    toast(`Saved ${p.width}×${p.height} photo (${fmtBytes(p.bytes)})`);
  } catch (e) {
    toast(`Photo failed: ${e.message}`, true);
  } finally {
    btn.disabled = false; label.textContent = "Take photo";
    $("shoot-hint").textContent = "";
  }
};

// Plantings or when a day starts changed: the days and their Day N.
on("settings", () => render());
