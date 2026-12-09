// The timelapse player, the top of the Timelapse tab: a
// flipbook of the timelapse photos' previews (RFD 0013, flipbook.js), each
// ~1280 px and cached by the browser for good, with their time and day drawn
// on them. The Pi makes no video: "Save video" encodes one here (save.js).
//
// Above the seek bar, a strip of the whole timelapse shows which stretch is
// playing; the ranges (24 h, 7 days, all, a day) move its two handles, and
// dragging them picks any stretch. Controls like a video player: a transport bar (first, previous,
// play/pause, next, last; hold previous/next to keep stepping), speed chips
// (the playback rate: the file is 10 frames a second), loop; tap the picture
// to play or pause, drag across it to scrub.
import { $, toast } from "./dom.js";
import { dayKey, dayLabel, timeStr, runningPlanting, dayStartsAt, addDays, daysSig } from "./format.js";
import { on } from "./bus.js";
import { req } from "./api.js";
import { loadPhotos } from "./gallery.js";
import { go, setURL, shareLink } from "./url.js";
import { createFraming } from "./framing.js";
import { createFlipbook } from "./flipbook.js";
import { createStripZoom } from "./stripzoom.js";
import { saveVideo, saving, SAVED_BYTES_PER_FRAME } from "./videosave.js";
import { burnStamp, stampText } from "./stamp.js";
import { createMoves, moveText } from "./moves.js";

let timelapse = [];       // every timelapse photo still in the library, oldest first (for the chips)
let frames = [];          // [[name, taken, profile, day, planting]] of the stretch; day and planting are the server's (0: in no planting) playing
let range = "24h", fps = 10, speed = 10, loop = true, src = "";
let whole = [];           // [[name, taken, profile, day, planting]] of the whole timelapse, every period (the strip)
let frameWhole = [];      // frames[i] is whole[frameWhole[i]] (periods left out aren't in frames)
let custom = null;        // [from, to] (unix s) when the handles chose the stretch
let held = null;          // { resume } while a handle or the window is dragged (the strip)
let wholeAt = new Map();  // photo name -> its index in whole
let frameAt = new Map();  // photo name -> its index in frames (periods left out aren't there)
// Each picture's time (and a planting's Day N, RFD 0008) in its corner, the
// same stamp as live and the photos (stamp.js: ocellus's font and place).
const drawStamp = (g, f, w, h) => burnStamp(g, stampText({ taken: f[1], day: f[3] }), w, h);
const video = createFlipbook($("pl-video"), {
  overlay: (g, i, w, h) => { if (frames[i]) drawStamp(g, frames[i], w, h); },
});

const isOpen = () => !$("player").hidden;
let boost = 1; // 2 while the video is held down
const applyRate = () => { video.playbackRate = (speed / fps) * boost; };
const playing = () => !video.paused && !video.ended;

on("photos", (list) => {
  timelapse = list.filter((p) => p.source === "timelapse").reverse();
  renderCard();
  // Photos deleted or archived while the player is open leave it at once;
  // new ones join the strip and, in a stretch that runs to now (24 h, 7 days,
  // all, the planting, today), the stretch, where you are, playing on.
  if (!isOpen() || !frames.length) return;
  const names = new Set(timelapse.map((p) => p.name)), last = whole[whole.length - 1]?.[0] || "";
  const gone = frames.some(([n]) => !names.has(n)), added = timelapse.some((p) => p.name > last);
  if (gone || added) choose(range, frames[index()]?.[1], { refit: false });
});

// The card on the Photos tab: the latest photos and how many the last 24 h hold.
function renderCard() {
  const since = Date.now() / 1000 - 86400, day = timelapse.filter((p) => p.taken >= since);
  $("play-thumbs").innerHTML = timelapse.slice(-4).reverse().map((p) => `<img alt="" loading="lazy" src="/photos/thumbs/${p.name}.jpg">`).join("");
  $("play-sub").textContent = day.length ? `${day.length} frames in the last 24 h · or pick a day or range` : "No timelapse frames in the last 24 h";
  $("tl-play").disabled = timelapse.length < 2;
}

// ---- Ranges ----

const today = () => dayKey(Date.now() / 1000);
const yesterday = () => dayKey(Date.now() / 1000 - 86400);
const isDayKey = (r) => /^\d{4}-\d{2}-\d{2}$/.test(r) && !Number.isNaN(new Date(`${r}T00:00:00`).getTime());
function photosIn(r) {
  const [from, to] = bounds(r);
  return timelapse.filter((p) => p.taken >= from && p.taken <= to);
}
// A range as [from, to] in unix seconds. Days are fixed, so their video is
// the same file each time (and cached); the rolling ones start on the minute.
function bounds(r) {
  const now = Math.floor(Date.now() / 60000) * 60;
  if (r === "24h") return [now - 86400, now + 3600];
  if (r === "7d") return [now - 7 * 86400, now + 3600];
  if (r === "all") return [0, now + 3600];
  if (r === "planting" && runningPlanting()) return [dayStartsAt(runningPlanting().day1), now + 3600]; // the running planting, start to now
  if (r === "custom" && custom) return custom;
  if (!isDayKey(r)) return [now - 86400, now + 3600]; // no planting running (yet): the last 24 h
  // A day as the gallery has it: from when it starts (Settings › Days) to the next one.
  const start = dayStartsAt(r);
  return [start, dayStartsAt(addDays(r, 1)) - 1];
}

// The ranges: 24 h, 7 days, All, and Days (a list to pick one from).
function renderSeg() {
  $("pl-seg-planting").hidden = !runningPlanting();
  for (const b of $("pl-seg").children) {
    const r = b.dataset.r;
    b.setAttribute("aria-checked", String(r === "days" ? isDayKey(range) : r === range));
  }
  $("pl-seg-days").textContent = isDayKey(range) ? `${dayLabel(range)} ▾` : "Days ▾";
}
let shownSig = null;
on("settings", () => {
  const was = shownSig;
  shownSig = daysSig();
  if (!isOpen()) return;
  renderSeg();
  // The frames carry the server's Day numbers: fetch them again when the days or plantings changed.
  if (was !== null && was !== shownSig && range !== "planting") choose(range, frames[index()]?.[1], { refit: false });
  else if (range === "planting") choose(runningPlanting() ? "planting" : "24h", frames[index()]?.[1], { refit: !runningPlanting() });
});
$("pl-seg").onclick = (e) => {
  const b = e.target.closest("[data-r]");
  if (!b) return;
  if (b.dataset.r === "days") return openDays();
  choose(b.dataset.r);
};


function openDays() {
  const days = [...new Set(timelapse.map((p) => dayKey(p.taken)))].reverse(); // newest first
  $("pl-days-list").innerHTML = days.map((d) => {
    const list = photosIn(d), mid = list[Math.floor(list.length / 2)];
    if (!mid) return "";
    return `<button class="pl-day" data-day="${d}" aria-current="${d === range}"><img alt="" loading="lazy" src="/photos/thumbs/${mid.name}.jpg">
      <span><b>${dayLabel(d)}</b><span>${list.length} photo${list.length === 1 ? "" : "s"} · ${short(list[0].taken)} ${hm(list[0].taken)}–${hm(list[list.length - 1].taken)}</span></span></button>`;
  }).join("") || `<p class="muted">No timelapse photos yet.</p>`;
  video.pause();
  $("pl-days").hidden = false;
}
$("pl-days-list").onclick = (e) => {
  const b = e.target.closest("[data-day]");
  if (!b) return;
  $("pl-days").hidden = true;
  choose(b.dataset.day);
};
$("pl-days-close").onclick = () => { $("pl-days").hidden = true; };

// ---- Opening and choosing ----

// The tab's address: /timelapse[/<range>][?at=<photo>], the range being
// last-24h, last-7-days, all, a day (2026-10-03) or custom?from=&to= (the
// handles), and at the frame on screen when paused. The ranges and the
// position update it without history entries.
const SLUGS = { "24h": "last-24h", "7d": "last-7-days", all: "all", planting: "this-planting" };
const slug = (r) => SLUGS[r] || r;
const fromSlug = (s) => Object.keys(SLUGS).find((k) => SLUGS[k] === s) || (isDayKey(s) ? s : "24h");
// The player lives in the Timelapse tab.
$("tl-player-slot").append($("player"));
$("player").classList.add("inline");
const nameTime = (n) => (/^\d{8}-\d{6}/.test(n) ? new Date(`${n.slice(0, 4)}-${n.slice(4, 6)}-${n.slice(6, 8)}T${n.slice(9, 11)}:${n.slice(11, 13)}:${n.slice(13, 15)}`).getTime() / 1000 : null);
function keepURL() {
  if (held) return; // mid-drag on the strip: the stretch is changing
  const f = frames[index()], q = new URLSearchParams();
  if (range === "custom" && custom) { q.set("from", custom[0]); q.set("to", custom[1]); }
  if (f && !playing() && index() > 0) q.set("at", f[0]);
  setURL(`/timelapse/${slug(range)}${q.size ? `?${q}` : ""}`);
}

$("tl-play").onclick = () => go(`/timelapse/${slug(photosIn("24h").length >= 2 ? "24h" : "all")}`);
on("route", ({ segs, query }) => {
  if (segs[0] !== "timelapse") return hide();
  let r = fromSlug(segs[1] || "");
  const at = nameTime(query.get("at") || ""), from = Number(query.get("from")), to = Number(query.get("to"));
  const same = r !== "custom" || (custom && custom[0] === from && custom[1] === to);
  if (segs[1] === "custom" && from && to > from) { r = "custom"; custom = [from, to]; }
  if (isOpen() && r === range && same && !at) return;
  open(r, at);
});

async function open(r, at) {
  const first = !isOpen();
  if (first) {
    $("player").hidden = false;
    try { await loadPhotos(); } catch {} // the library as it is now (another device may have changed it)
  }
  await choose(r, at);
  fit();
  if (first && !at) play();
}

// A hidden tab (switched away, many tintype tabs open) lets go of its
// pictures and downloads; they come back at the same one when the tab does.
let parked = null;
document.addEventListener("visibilitychange", () => {
  if (!isOpen()) return;
  if (document.hidden && src) {
    parked = { src, at: index(), playing: playing() };
    video.pause();
    video.release();
  } else if (!document.hidden && parked && parked.src === src) {
    show(parked.at);
    if (parked.playing) play();
    parked = null;
  }
});

function hide() {
  if (!isOpen()) return;
  framing.stop();
  video.pause();
  video.setFrames([], fps); // stop downloading
  src = "";
  frames = [];
  $("pl-days").hidden = true;
  $("player").hidden = true;
}
$("pl-share").onclick = () => { if (playing()) pause(); keepURL(); shareLink(`Timelapse, ${$("pl-time").textContent}`); };

// Picks a range; at = start near this time (unix s) instead of the start.
// refit: zoom the strip to it (not when it's the same range refreshed);
// play: whether it plays (by default, if it was playing).
let chooseGen = 0, choosing = null; // choosing: the play intent while a choice loads
async function choose(r, at = null, { refit = true, play: andPlay } = {}) {
  const gen = ++chooseGen, wasPlaying = andPlay ?? choosing ?? playing();
  choosing = wasPlaying;
  video.pause();
  range = r;
  if (r !== "custom") custom = null;
  renderSeg();
  const [from, to] = bounds(r);
  let list, all, gone;
  const skipped = [...skip].join(","), sk = skipped ? `&skip=${encodeURIComponent(skipped)}` : "";
  try {
    // The stretch without the periods left out; the whole timelapse with them (the strip shows them dimmed).
    // (and the detected moves the owner removed, which an older Pi doesn't know)
    [list, all, gone] = await Promise.all([req("GET", `/api/timelapse?from=${from}&to=${to}${sk}`), req("GET", "/api/timelapse?from=0"),
      req("GET", "/api/moves").catch(() => null)]);
  } catch (e) { if (gen === chooseGen) { choosing = null; msg(e.message); } return; }
  if (gen !== chooseGen) return;
  choosing = null;
  whole = all.frames;
  frames = list.frames;
  fps = list.fps;
  profiles = all.profiles || list.profiles || [];
  wholeAt = new Map(whole.map((f, k) => [f[0], k]));
  frameAt = new Map(frames.map((f, k) => [f[0], k]));
  frameWhole = frames.map((f) => wholeAt.get(f[0]) ?? 0);
  moves.load(all.moves, gone?.removed); // draws the strip's marks and the control
  renderIncl();
  cardDay = null;
  bytes = frames.length * SAVED_BYTES_PER_FRAME;
  renderTicks();
  renderStrip();
  if (refit) { if (r === "all") zoom.reset(); else if (r !== "custom" && win) zoom.fit(win[0], win[1]); }
  renderBoard();
  $("pl-seek").max = Math.max(frames.length - 1, 0);
  $("pl-save").disabled = !frames.length && !saving(); // a save going on can still be stopped
  setEmpty(!frames.length);
  if (!frames.length) {
    video.setFrames([], fps);
    src = "";
    $("pl-time").textContent = "–";
    $("pl-pos").textContent = "";
    keepURL();
    return msg(whole.length ? "No timelapse photos here: pick another stretch, or include more periods." : "No timelapse photos yet.");
  }
  msg("");
  let start = 0;
  if (at) { const j = frames.findIndex(([, t]) => t >= at); start = j < 0 ? frames.length - 1 : j; } // past the end: the last one
  const key = `${frames.length}:${frames[0][0]}:${frames[frames.length - 1][0]}:${skipped}:${viaStore()}`;
  if (key !== src) {
    src = key;
    video.setFrames(frames.map(([n]) => previewURL(n)), fps);
  }
  applyRate();
  show(start);
  keepURL();
  if (wasPlaying) play();
}

function msg(text) {
  $("pl-msg").hidden = !text;
  $("pl-msg").textContent = text;
}
// Nothing to show: no picture, no ▶, no playhead, the transport off; the
// message says why.
function setEmpty(on) {
  $("player").classList.toggle("pl-empty", on);
  for (const id of ["pl-play", "pl-prev", "pl-next", "pl-first", "pl-last"]) $(id).disabled = on;
  if (on) { pause(); $("pl-big").hidden = true; $("pl-played").style.width = "0"; $("pl-ticks").textContent = ""; $("pl-daylabels").textContent = ""; }
}
let loadingT = null;
video.addEventListener("waiting", () => {
  clearTimeout(loadingT);
  loadingT = setTimeout(() => { if (video.readyState < 3 && frames.length) msg("Loading…"); }, 400);
});
for (const ev of ["playing", "seeked", "canplay"]) video.addEventListener(ev, () => { clearTimeout(loadingT); if (frames.length && $("pl-msg").textContent === "Loading…") msg(""); });

// Save video: made here from the previews (save.js), at the speed chosen
// here, so the saved video plays like the player does.
$("pl-save").onclick = () => {
  if (saving()) return saveVideo({}); // a second tap stops it
  if (!frames.length) return;
  if (playing()) pause();
  saveVideo({ frames: [...frames], fps: speed, stamp: drawStamp, src: previewURL });
};

// Long stretches read the previews from the storage bucket when photos are
// copied there: the Pi only redirects, and serves any the
// bucket doesn't answer for.
let copiesOn = false;
on("status", (st) => { copiesOn = !!st.copies; });
const viaStore = () => copiesOn && frames.length > 1 && frames[frames.length - 1][1] - frames[0][1] > 86400;
const previewURL = (name) => `/photos/previews/${name}.jpg${viaStore() ? "?via=store" : ""}`;

// The archive viewer (TINTYPE_ARCHIVE_URL, RFD 0013): the same stretch there,
// for long timelapses or when this browser can't make videos. Only a link:
// nothing here depends on it.
let archive = "";
on("status", (st) => { if ((st.archive || "") !== archive) { archive = st.archive || ""; renderArchive(); } });
function renderArchive() {
  const a = $("pl-archive");
  a.hidden = !archive || !frames.length;
  if (!a.hidden) a.href = archive.replaceAll("{from}", encodeURIComponent(frames[0][0])).replaceAll("{to}", encodeURIComponent(frames[frames.length - 1][0]));
}

// ---- The control board: the stretch, and what you'd get saving it ----
let bytes = 0; // the saved video's, about
function renderBoard() {
  renderArchive();
  const at = (f) => (f ? `${short(f[1])} ${hm(f[1])}` : "–");
  $("pb-from").textContent = at(frames[0]);
  $("pb-to").textContent = at(frames[frames.length - 1]);
  $("pb-speed").textContent = `${speed}/s`;
  const secs = frames.length / speed, whole_s = Math.round(secs);
  $("pb-len").textContent = frames.length ? (secs < 60 ? `${secs.toFixed(1)} s` : `${Math.floor(whole_s / 60)} min${whole_s % 60 ? ` ${whole_s % 60} s` : ""}`) : "–";
  const mb = bytes / 1e6;
  $("pb-size").innerHTML = frames.length ? `${frames.length} photo${frames.length === 1 ? "" : "s"}<br>≈ ${mb < 10 ? mb.toFixed(1) : Math.round(mb)} MB` : "";
}

// ---- The strip: the whole timelapse, and the stretch playing ----

// Indexes in `whole` of the stretch playing (or being dragged).
let win = null;
// The strip zooms: everything along it is placed through zoom.pct.
const zoom = createStripZoom({
  strip: $("pl-strip"), count: () => whole.length, onChange: () => layoutStrip(),
  skip: (t) => !!t.closest?.(".pl-win, .pl-h"),
});
// − and + zoom around the stretch (its handles stay in view).
const zoomFocus = () => (win ? Math.round((win[0] + win[1]) / 2) : frames.length ? frameWhole[index()] : 0);
$("pl-zin").onclick = () => zoom.zoomAround(0.5, zoomFocus());
$("pl-zout").onclick = () => zoom.zoomAround(2, zoomFocus());
const clampPct = (x) => Math.min(Math.max(x, 0), 100);
// Where playback is on the strip (not shown when out of the zoomed view).
function placeNow(i) {
  const p = zoom.pct(i), el = $("pl-now");
  el.style.left = `${p}%`;
  el.style.visibility = p < 0 || p > 100 ? "hidden" : "";
}
function layoutStrip() {
  const n = Math.max(whole.length - 1, 1), inner = $("pl-strip-bands").firstElementChild;
  if (inner) { inner.style.left = `${zoom.pct(0)}%`; inner.style.width = `${zoom.pct(n) - zoom.pct(0)}%`; }
  if (zoom.zoomed() && whole.length > 1) {
    const [a, b] = zoom.view(), t = (i) => `${short(whole[i][1])} ${hm(whole[i][1])}`;
    $("pl-strip-name").textContent = `${t(a)} – ${t(b)}`;
  } else $("pl-strip-name").textContent = "Whole timelapse";
  $("pl-zout").disabled = !zoom.zoomed();
  placeMoves();
  if (win) placeWin();
  if (win && frames.length) placeNow(frameWhole[index()]);
}
// Move markers (RFD 0015, moves.js). Edits show at once: the strip's marks,
// where the handles stick, and the control at the photo on screen.
const moves = createMoves({
  onChange: () => { renderMarks(); renderMoveMarks(); placeMoves(); renderMove(); },
  onError: (text) => toast(`Move marker: ${text}`, true),
});
// Where a dragged handle sticks (stripzoom.js snap): the start and end, the
// moves, each period's first photo (a profile, e.g. the lights going off),
// each day's.
let marks = [];
function renderMarks() {
  marks = [];
  const n = whole.length - 1;
  if (n < 1) return;
  marks.push({ i: 0, text: "start" }, { i: n, text: "end" });
  for (const m of moves.list()) if (wholeAt.has(m.name)) marks.push({ i: wholeAt.get(m.name), text: moveText(m) });
  for (let i = 1; i <= n; i++) {
    const [, t, p] = whole[i];
    if (p !== whole[i - 1][2]) marks.push({ i, text: `${p} ${hm(t)}` });
    else if (dayKey(t) !== dayKey(whole[i - 1][1])) marks.push({ i, text: short(t) });
  }
}
function showSnap(h, text) {
  const tip = $("pl-snap");
  if (text && text !== tip.textContent) navigator.vibrate?.(8); // a light tick on phones
  h.classList.toggle("snapped", !!text);
  tip.hidden = !text;
  tip.textContent = text;
  tip.style.left = h.style.left;
}
// A diamond on the strip for each move: filled when the owner made it, hollow
// when detection found it. Placed along the view by placeMoves.
function renderMoveMarks() {
  const box = $("pl-moves");
  box.textContent = "";
  if (whole.length < 2) return;
  for (const m of moves.list()) {
    const i = wholeAt.get(m.name);
    if (i === undefined) continue;
    const d = document.createElement("i");
    d.className = `mv ${m.by}`;
    d.dataset.i = i;
    d.title = `${moveText(m)} · ${short(m.taken)} ${hm(m.taken)} · ${m.by === "hand" ? "marked by you" : "found by detection"}`;
    box.append(d);
  }
}
function placeMoves() {
  for (const d of $("pl-moves").children) {
    const p = zoom.pct(Number(d.dataset.i));
    d.style.left = `${p}%`;
    d.style.visibility = p < 0 || p > 100 ? "hidden" : "";
  }
}
function renderStrip() {
  zoom.sync(); // the timelapse may have grown or shrunk
  renderMarks();
  renderMoveMarks();
  const outer = $("pl-strip-bands");
  outer.textContent = "";
  const box = document.createElement("div");
  box.className = "pl-strip-in";
  outer.append(box);
  let run = null;
  for (const f of whole) {
    if (!run || run.p !== f[2]) {
      run = { p: f[2], n: 0, el: document.createElement("span") };
      run.el.style.background = periodColour(f[2]);
      if (skip.has(f[2])) run.el.className = "out"; // left out (Include): shown, dimmed
      box.append(run.el);
    }
    run.el.style.flex = String(++run.n);
  }
  if (!frames.length || whole.length < 2) { win = null; $("pl-win").hidden = $("pl-ha").hidden = $("pl-hb").hidden = $("pl-now").hidden = true; $("pl-strip-txt").textContent = ""; return; }
  $("pl-now").hidden = false;
  const a = frameWhole[0], b = frameWhole[frameWhole.length - 1];
  win = [a, Math.max(b, a)];
  layoutStrip();
}
function placeWin() {
  const [a, b] = win, pa = zoom.pct(a), pb = zoom.pct(b);
  $("pl-win").hidden = pb < 0 || pa > 100;
  // Out of view: hidden, unless held (then at the edge, where the view moves along).
  for (const [id, p] of [["pl-ha", pa], ["pl-hb", pb]]) {
    const h = $(id), held = h.classList.contains("grabbed");
    h.hidden = !held && (p < 0 || p > 100);
    h.style.left = `${held ? clampPct(p) : p}%`;
  }
  $("pl-win").style.left = `${clampPct(pa)}%`;
  $("pl-win").style.width = `${clampPct(pb) - clampPct(pa)}%`;
  const t = (i) => `${short(whole[i][1])} ${hm(whole[i][1])}`;
  let n = 0;
  for (let k = a; k <= b; k++) if (!skip.has(whole[k][2])) n++;
  $("pl-strip-txt").textContent = `${t(a)} → ${t(b)} · ${n} photo${n === 1 ? "" : "s"}`;
  // Its planting days and how long it is.
  const [, , , na, ga] = whole[a], [, , , nb, gb] = whole[b];
  const days = ga && ga === gb ? (na === nb ? `Day ${na} · ` : `Day ${na}–${nb} · `) : "";
  $("pl-len").textContent = days + span(whole[b][1] - whole[a][1]);
}
// A length in words: "40 min", "18 h", "1 day", "2 days 6 h" (to the hour:
// a day of photos every 10 min spans 23 h 50).
function span(secs) {
  if (secs < 3000) return `${Math.max(1, Math.round(secs / 60))} min`;
  const h = Math.round(secs / 3600), d = Math.floor(h / 24), r = h % 24;
  if (!d) return `${h} h`;
  return `${d} day${d > 1 ? "s" : ""}${r ? ` ${r} h` : ""}`;
}
// Dragging a handle (or the window) picks the stretch. While you drag, the
// picture is the photo you're on (the handle's, the window's start), paused;
// when you let go, the new stretch plays from its start if it was playing,
// or stays at that photo.
function grab() {
  if (held) return;
  held = { resume: choosing ?? playing() };
  scrubbing = true; // no ▶ over the photos meanwhile
  pause();
  $("pl-big").hidden = true;
}
function peekAt(i) {
  const f = whole[i];
  if (!f || !held) return;
  // the thumbnail at once (small, often cached), then the sharp preview
  video.peek([`/photos/thumbs/${f[0]}.jpg`, previewURL(f[0])], (g, w, h) => drawStamp(g, f, w, h));
  $("pl-time").textContent = `${short(f[1])} ${hm(f[1])}`;
}
// moved: the stretch changed (else the picture goes back to the playhead's); at: the photo to stay at.
function letGo(moved, at) {
  const h = held;
  held = null;
  scrubbing = false;
  if (!h) return;
  if (moved) {
    custom = [whole[win[0]][1], whole[win[1]][1]];
    choose("custom", h.resume ? null : whole[at][1], { play: h.resume });
  } else {
    video.redraw();
    label(index());
    if (h.resume) play();
  }
  if (!h.resume) $("pl-big").hidden = !frames.length;
}
{
  let drag = null;
  const at = (e) => zoom.at(e.clientX);
  // The whole window slides, keeping its length.
  {
    const w = $("pl-win");
    let from = null;
    const moveWin = (x) => {
      const len = from.win[1] - from.win[0], a = Math.min(Math.max(from.win[0] + zoom.at(x) - from.i, 0), whole.length - 1 - len);
      if (a !== win[0]) peekAt(a);
      win = [a, a + len];
      placeWin();
    };
    w.addEventListener("pointerdown", (e) => { if (!win) return; from = { i: at(e), win: [...win], x: e.clientX }; w.setPointerCapture(e.pointerId); w.classList.add("dragging"); grab(); e.preventDefault(); });
    w.addEventListener("pointermove", (e) => { if (!from) return; from.x = e.clientX; moveWin(e.clientX); });
    // At the strip's edge, the view moves along (and the window with it).
    setInterval(() => { if (from && zoom.edge(from.x)) moveWin(from.x); }, 40);
    const done = () => {
      if (!from) return;
      const moved = win[0] !== from.win[0];
      from = null;
      w.classList.remove("dragging");
      letGo(moved, win[0]);
    };
    w.addEventListener("pointerup", done);
    w.addEventListener("pointercancel", done);
  }
  for (const [id, end] of [["pl-ha", 0], ["pl-hb", 1]]) {
    const h = $(id);
    let x = 0, moved = false;
    const moveTo = (cx) => {
      const s = zoom.snap(zoom.at(cx), end, marks), i = s.i, before = [...win];
      win = end ? [win[0], Math.max(i, win[0] + 1)] : [Math.min(i, win[1] - 1), win[1]];
      moved = moved || win[0] !== before[0] || win[1] !== before[1];
      if (win[end] !== before[end]) peekAt(win[end]);
      placeWin();
      showSnap(h, (end ? win[1] : win[0]) === i ? s.text : ""); // the tip only where the handle really is
    };
    h.addEventListener("pointerdown", (e) => { if (!win) return; drag = end; moved = false; x = e.clientX; h.setPointerCapture(e.pointerId); h.classList.add("grabbed"); grab(); peekAt(win[end]); e.preventDefault(); });
    h.addEventListener("pointermove", (e) => { if (drag !== end) return; x = e.clientX; moveTo(x); });
    setInterval(() => { if (drag === end && zoom.edge(x)) moveTo(x); }, 40);
    // A tap on a handle (no move) changes nothing; a real move picks the stretch.
    const done = () => { if (drag !== end) return; drag = null; h.classList.remove("grabbed"); showSnap(h, ""); placeWin(); letGo(moved, win[end]); };
    h.addEventListener("pointerup", done);
    h.addEventListener("pointercancel", done);
    // From the keyboard: arrows move the handle a photo (Shift: ten).
    h.addEventListener("keydown", (e) => {
      if (!win || (e.key !== "ArrowLeft" && e.key !== "ArrowRight")) return;
      e.preventDefault();
      e.stopPropagation();
      const d = (e.key === "ArrowLeft" ? -1 : 1) * (e.shiftKey ? 10 : 1);
      const before = [...win];
      win = end ? [win[0], Math.min(Math.max(win[1] + d, win[0] + 1), whole.length - 1)] : [Math.max(Math.min(win[0] + d, win[1] - 1), 0), win[1]];
      if (!h.timer) h.from = before;
      grab();
      peekAt(win[end]);
      placeWin();
      clearTimeout(h.timer);
      h.timer = setTimeout(() => { h.timer = null; letGo(win[0] !== h.from[0] || win[1] !== h.from[1], win[end]); }, 400);
    });
  }
}

// ---- Showing and playing ----

// The frame on screen: frame i spans [i, i+1) / fps.
const index = () => Math.min(Math.max(Math.floor(video.currentTime * fps + 1e-3), 0), Math.max(frames.length - 1, 0));

function label(i) {
  const f = frames[i];
  if (!f) return;
  $("pl-seek").value = i;
  $("pl-time").textContent = `${short(f[1])} ${hm(f[1])}`;
  $("pl-pos").textContent = `${i + 1} / ${frames.length}`;
  stamp(f);
  $("pl-played").style.width = frames.length > 1 ? `calc((100% - var(--thumb)) * ${i / (frames.length - 1)})` : "0";
  if (win && whole.length > 1) placeNow(frameWhole[i]);
  renderMove();
}

// ---- Moves: mark, name or remove the one on screen; jump between them ----

// The frames (indexes) of the moves in this stretch, in order.
const moveFrames = () => moves.list().map((m) => frameAt.get(m.name)).filter((k) => k !== undefined).sort((a, b) => a - b);
// The frame of the move before (d < 0) or after (d > 0) the one on screen.
function nearMove(d) {
  const i = index(), ks = moveFrames();
  return d > 0 ? ks.find((k) => k > i) : ks.filter((k) => k < i).pop();
}
// Redrawn only when what it shows changes: it is asked on every frame played.
let moveKey = "";
function renderMove() {
  const f = frames[index()], box = $("pl-move");
  box.hidden = !moves.known() || !f;
  if (box.hidden) { moveKey = ""; return; }
  const [name] = f, m = moves.at(name), gone = moves.gone(name), still = !playing();
  const before = nearMove(-1), after = nearMove(1);
  const key = [name, m && `${m.by}/${m.score || 0}/${m.label || ""}`, !!gone, still, before, after].join("|");
  if (key === moveKey) return;
  moveKey = key;
  $("pm-prev").disabled = before === undefined;
  $("pm-next").disabled = after === undefined;
  $("pm-main").textContent = m ? "Remove this move" : gone ? "Bring back the detected move" : "Mark a move here";
  $("pm-main").classList.toggle("danger", !!m);
  const info = $("pm-info");
  info.hidden = !m && !gone;
  $("pm-dia").className = `mv ${m ? m.by : "detected"}`;
  $("pm-info-text").textContent = m ? (m.by === "hand" ? "You marked a move here" : "Detection found a move here") : gone ? "Detection found a move here; you removed it" : "";
  // Naming: only while paused (a marker flashes by while playing).
  $("pm-edit").hidden = !m || !still;
  const input = $("pm-name");
  if (document.activeElement !== input) input.value = m?.label || "";
  for (const b of $("pm-sugg").children) b.setAttribute("aria-pressed", String(!!m && m.label === b.dataset.n));
}
$("pm-main").onclick = () => {
  const f = frames[index()];
  if (!f) return;
  const [name, taken] = f;
  if (moves.at(name)) return moves.remove(name, taken);
  if (moves.gone(name)) return moves.reset(name, taken);
  pause(); // to name it
  moves.add(name, taken);
};
const nameMove = (label) => {
  const f = frames[index()], m = f && moves.at(f[0]);
  if (m && label !== (m.label || "")) moves.name(f[0], f[1], label);
};
$("pm-name").onchange = () => nameMove($("pm-name").value.trim());
$("pm-sugg").onclick = (e) => {
  const b = e.target.closest("button[data-n]");
  if (!b) return;
  const pressed = b.getAttribute("aria-pressed") === "true"; // the name again takes it off
  $("pm-name").value = pressed ? "" : b.dataset.n;
  nameMove($("pm-name").value);
};
function jumpMove(d) {
  const k = nearMove(d);
  if (k === undefined) return;
  $("pl-big").hidden = true;
  show(k);
}
$("pm-prev").onclick = () => jumpMove(-1);
$("pm-next").onclick = () => jumpMove(1);

// ---- Periods: the profile each photo was taken with ----
// The bar is coloured by period; Include leaves periods out of the video and
// the bar (remembered on this device: say, the nights' infrared pictures).
const PERIOD_COLOURS = ["#e8b14b", "#7c86e0", "#5fc1b0", "#e07c9a", "#a6c95a", "#c49a6c"];
let profiles = [], skip = new Set();
try { skip = new Set(JSON.parse(localStorage.getItem("tintype.player-skip") || "[]")); } catch {}
const periodColour = (p) => PERIOD_COLOURS[Math.max(profiles.indexOf(p), 0) % PERIOD_COLOURS.length];
function renderIncl() {
  const box = $("pl-incl");
  $("pb-incl").hidden = profiles.length < 2;
  box.innerHTML = profiles.map((p) => `<button data-p="${p}" aria-pressed="${!skip.has(p)}"><i style="background:${periodColour(p)}"></i>${p}</button>`).join("");
}
$("pl-incl").onclick = (e) => {
  const b = e.target.closest("button[data-p]");
  if (!b) return;
  const p = b.dataset.p;
  if (!skip.has(p) && profiles.filter((x) => !skip.has(x)).length <= 1) return; // keep one
  skip.has(p) ? skip.delete(p) : skip.add(p);
  try { localStorage.setItem("tintype.player-skip", JSON.stringify([...skip])); } catch {}
  const at = frames[index()]?.[1];
  choose(range, at); // the video without (or with) them, near the same moment
};
function renderBands() {
  const box = $("pl-bands");
  box.textContent = "";
  let run = null;
  for (const f of frames) {
    const p = f[2] || "";
    if (!run || run.p !== p) {
      run = { p, n: 0, el: document.createElement("span") };
      run.el.style.background = periodColour(p);
      box.append(run.el);
    }
    run.el.style.flex = String(++run.n);
  }
}

// ---- Marking time: on the picture, and on the bar ----

const WD = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const MO = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
const hm = (t) => timeStr(t).slice(0, 5);
const short = (t) => { const d = new Date(t * 1000); return `${WD[d.getDay()]} ${d.getDate()} ${MO[d.getMonth()]}`; };
const midnight = (t) => { const d = new Date(t * 1000); d.setHours(0, 0, 0, 0); return d.getTime(); };
// Day 1 is the range's first day (on "All": how old the timelapse is).
const dayNumber = (t) => Math.round((midnight(t) - midnight(frames[0][1])) / 86400000) + 1;

// The date and time are drawn on each picture (above): the player adds a
// card with the day each time a new one starts while playing.
let cardDay = null, cardTimer = null;
function stamp(f) {
  const k = dayKey(f[1]);
  if (cardDay !== null && k !== cardDay && playing()) {
    // A planting's Day N; outside plantings, the day within the range.
    const card = $("pl-daycard"), g = f[3], days = dayNumber(frames[frames.length - 1][1]) > 1;
    card.innerHTML = g ? `Day ${g}<small>${short(f[1])}</small>` : days ? `Day ${dayNumber(f[1])}<small>${short(f[1])}</small>` : short(f[1]);
    card.classList.add("show");
    clearTimeout(cardTimer);
    cardTimer = setTimeout(() => card.classList.remove("show"), 1400);
  }
  cardDay = k;
}

// Ticks on the bar: each midnight (with the day under it; weeks only when
// days would crowd), fainter every 6 hours when there's room. The bar steps
// photo by photo, so ticks sit at the first photo of each day.
function renderTicks() {
  renderBands();
  const ticks = $("pl-ticks"), labels = $("pl-daylabels"), n = frames.length;
  ticks.textContent = "";
  labels.textContent = "";
  if (n < 2) return;
  const width = ticks.clientWidth || 300, pos = (i) => (i / (n - 1)) * 100;
  const days = dayNumber(frames[n - 1][1]), hours = (frames[n - 1][1] - frames[0][1]) / 3600;
  const weeksOnly = width / days < 6, sixHours = !weeksOnly && hours > 0 && width / (hours / 6) >= 7;
  let lastLabel = -1e9;
  if (days > 1) { // the first day, at the bar's start
    const d = new Date(frames[0][1] * 1000), l = document.createElement("button");
    l.type = "button";
    l.className = "first";
    l.textContent = `${WD[d.getDay()]} ${d.getDate()}`;
    l.title = `Go to ${short(frames[0][1])}`;
    l.dataset.i = 0;
    labels.append(l);
    lastLabel = 0;
  }
  for (let i = 1; i < n; i++) {
    const a = new Date(frames[i - 1][1] * 1000), b = new Date(frames[i][1] * 1000);
    const newDay = dayKey(frames[i][1]) !== dayKey(frames[i - 1][1]);
    const day = newDay && (!weeksOnly || b.getDay() === 1 || (b - a) > 7 * 86400000);
    const six = !newDay && sixHours && Math.floor(b.getHours() / 6) !== Math.floor(a.getHours() / 6);
    if (!day && !six) continue;
    const t = document.createElement("i");
    if (six) t.className = "h6";
    t.style.left = `${pos(i)}%`;
    ticks.append(t);
    const px = (pos(i) / 100) * width;
    if (day && px - lastLabel >= 52 && px >= 16 && px <= width - 16) {
      const l = document.createElement("button");
      l.type = "button";
      l.textContent = `${WD[b.getDay()]} ${b.getDate()}`;
      l.title = `Go to ${short(frames[i][1])}`;
      l.dataset.i = i;
      l.style.left = `${pos(i)}%`;
      labels.append(l);
      lastLabel = px;
    }
  }
}
{
  new ResizeObserver(renderTicks).observe($("pl-seek-wrap"));
}

// A day under the bar goes to that day's first photo (playing on if it was).
$("pl-daylabels").onclick = (e) => {
  const b = e.target.closest("button[data-i]");
  if (b) show(Number(b.dataset.i));
};

// The time above your finger (or the mouse) on the bar.
{
  const bar = $("pl-seek"), bubble = $("pl-bubble");
  let down = false;
  const show = (e) => {
    if (frames.length < 2 || (e.pointerType !== "mouse" && !down)) return;
    const r = bar.getBoundingClientRect(), thumb = 16;
    const f = Math.min(Math.max((e.clientX - r.left - thumb / 2) / (r.width - thumb), 0), 1);
    const [, t, p] = frames[Math.round(f * (frames.length - 1))];
    bubble.innerHTML = `${short(t)} ${hm(t)}${profiles.length > 1 ? ` · <b style="color:${periodColour(p)}">${p}</b>` : ""}`;
    bubble.style.left = `${thumb / 2 + f * (r.width - thumb)}px`;
    bubble.classList.add("show");
  };
  bar.addEventListener("pointerdown", (e) => { down = true; show(e); });
  bar.addEventListener("pointermove", show);
  const hide = () => { down = false; bubble.classList.remove("show"); };
  for (const ev of ["pointerup", "pointercancel", "pointerleave"]) bar.addEventListener(ev, hide);
}

// Shows frame i.
function show(i) {
  if (!frames.length) return;
  i = Math.min(Math.max(i, 0), frames.length - 1);
  video.currentTime = (i + 0.5) / fps;
  label(i);
}

// Keep the time and position in step with the picture.
let tracking = false; // one tracking loop, however many plays
function track() {
  label(index());
  if (video.requestVideoFrameCallback) { tracking = true; video.requestVideoFrameCallback(track); }
  else if (playing()) requestAnimationFrame(track);
  else tracking = false;
}
video.addEventListener("play", () => { setPlaying(true); if (isOpen()) keepURL(); if (!tracking) { tracking = true; track(); } });
video.addEventListener("pause", () => {
  if (video.ended && loop) return; // the end, about to go round again ("ended")
  setPlaying(false);
  $("pl-daycard").classList.remove("show");
  if (isOpen()) keepURL();
});
video.addEventListener("ended", () => { if (loop && frames.length > 1) { show(0); video.play().catch(() => {}); } else { setPlaying(false); show(frames.length - 1); } });
video.addEventListener("seeked", () => { label(index()); if (isOpen() && !playing()) keepURL(); });
if (video.requestVideoFrameCallback) video.requestVideoFrameCallback(track);

const PLAY = '<svg viewBox="0 0 24 24"><path d="M8 5v14l11-7z"/></svg>';
const PAUSE = '<svg viewBox="0 0 24 24"><path d="M7 5h4v14H7zM13 5h4v14h-4z"/></svg>';
function setPlaying(v) {
  $("pl-play").innerHTML = v ? PAUSE : PLAY;
  $("pl-play").setAttribute("aria-label", v ? "Pause" : "Play");
  $("pl-big").hidden = v || !frames.length || scrubbing;
  renderMove();
}

function play() {
  if (frames.length < 2) return;
  if (index() >= frames.length - 1) show(0);
  applyRate();
  video.play().catch(() => {});
}
const pause = () => video.pause();

// Previous / next move by a photo, or jump by time (the step chips): to the
// first photo at least that long after (before) the one on screen. Shift+←/→
// always move one photo.
const STEPS = { photo: 0, "1h": 3600, "6h": 6 * 3600, "1d": 86400 };
let stepBy = "1h";
try { stepBy = STEPS[localStorage.getItem("tintype.player-step")] !== undefined ? localStorage.getItem("tintype.player-step") : "1h"; } catch {}
function target(d) {
  const i = index(), s = STEPS[stepBy];
  if (!s || !frames[i]) return i + d;
  const t = frames[i][1] + d * s;
  if (d > 0) { const j = frames.findIndex(([, taken]) => taken >= t); return j < 0 ? frames.length - 1 : j; }
  for (let j = i; j >= 0; j--) if (frames[j][1] <= t) return j;
  return 0;
}
// Moving keeps playing if it was (like a video app); dragging pauses while
// you drag (the picture follows) and plays again when you let go.
const step = (d, onePhoto = false) => { $("pl-big").hidden = true; show(onePhoto ? index() + d : target(d)); };
let resumeAfterDrag = false, scrubbing = false;
function dragTo(i) {
  if (playing()) { resumeAfterDrag = true; pause(); }
  $("pl-big").hidden = true; // moving through the photos: no ▶ over them
  scrubbing = true;
  show(i);
}
function endDrag() {
  if (resumeAfterDrag && index() < frames.length - 1) play(); // at the end: stay there
  resumeAfterDrag = false;
  scrubbing = false;
}
function renderStep() {
  for (const b of $("pl-step").children) b.setAttribute("aria-pressed", String(b.dataset.step === stepBy));
  const what = { photo: "a photo", "1h": "an hour", "6h": "6 hours", "1d": "a day" }[stepBy];
  $("pl-prev").title = `Back ${what} (←; hold to keep going)`;
  $("pl-next").title = `Forward ${what} (→; hold to keep going)`;
}
$("pl-step").onclick = (e) => {
  const b = e.target.closest("[data-step]");
  if (!b) return;
  stepBy = b.dataset.step;
  try { localStorage.setItem("tintype.player-step", stepBy); } catch {}
  renderStep();
};
renderStep();
$("pl-play").onclick = () => (playing() ? pause() : play());
$("pl-first").onclick = () => show(0);
$("pl-last").onclick = () => { pause(); show(frames.length - 1); };
// Previous / next: one frame per tap, and keep stepping while held.
for (const [id, d] of [["pl-prev", -1], ["pl-next", 1]]) {
  const btn = $(id);
  let hold = null;
  const stop = () => { clearTimeout(hold); clearInterval(hold); hold = null; };
  btn.addEventListener("pointerdown", (e) => {
    e.preventDefault();
    step(d);
    hold = setTimeout(() => { hold = setInterval(() => step(d), 1000 / 12); }, 350);
  });
  for (const ev of ["pointerup", "pointerleave", "pointercancel"]) btn.addEventListener(ev, stop);
  btn.addEventListener("click", (e) => { if (e.detail === 0) step(d); }); // keyboard activation
}
$("pl-seek").oninput = () => dragTo(Number($("pl-seek").value));
$("pl-seek").onchange = endDrag; // let go (or a key on the bar)
// Speed, photos a second: any from 1 to 60, sticking to 10, 20, 30... when
// close. It's the playback rate here (the file is 10 a second) and the rate
// of a saved video. Remembered on this device.
try { speed = Math.min(Math.max(Number(localStorage.getItem("tintype.player-speed")) || 10, 1), 60); } catch {}
$("pl-speed").value = speed;
$("pl-speed").oninput = () => {
  let v = Number($("pl-speed").value);
  const near = Math.round(v / 10) * 10;
  if (near >= 10 && Math.abs(v - near) <= 2) { v = near; $("pl-speed").value = v; }
  speed = v;
  try { localStorage.setItem("tintype.player-speed", String(v)); } catch {}
  applyRate();
  renderBoard();
};
$("pl-loop").onclick = () => {
  loop = !loop;
  $("pl-loop").setAttribute("aria-pressed", String(loop));
};

// Framing, as on the live view: zoom to the plant and watch it planting.
// The picture as big as the window allows with the controls under it still
// in view (4:3, no letterbox); full screen: the picture and its controls.
const FS_ON = '<svg viewBox="0 0 24 24"><path d="M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5"/></svg>';
const FS_OFF = '<svg viewBox="0 0 24 24"><path d="M9 4v5H4M15 4v5h5M9 20v-5H4M15 20v-5h5"/></svg>';
function fit() {
  const stage = $("pl-stage"), bar = $("player").querySelector(".player-bar");
  if (document.fullscreenElement || !isOpen()) return;
  const top = stage.getBoundingClientRect().top + window.scrollY;
  const tabs = document.querySelector(".tabs"), tr = tabs?.getBoundingClientRect();
  const under = tr && tr.top > window.innerHeight / 2 ? tr.height : 0; // a phone's tab bar, fixed at the bottom
  const h = Math.max(240, Math.floor(window.innerHeight - top - bar.offsetHeight - under - 26));
  stage.style.maxHeight = `${h}px`;
  stage.style.maxWidth = `${Math.round((h * 4) / 3)}px`;
}
function toggleFullscreen() {
  if (document.fullscreenElement) return document.exitFullscreen().catch(() => {});
  if ($("player").requestFullscreen) return $("player").requestFullscreen().catch(() => {});
  if ($("player").webkitRequestFullscreen) return $("player").webkitRequestFullscreen();
  
}
$("pl-fs").hidden = !(document.fullscreenEnabled || document.webkitFullscreenEnabled);
$("pl-fs").onclick = toggleFullscreen;
document.addEventListener("fullscreenchange", () => {
  $("pl-fs").innerHTML = document.fullscreenElement ? FS_OFF : FS_ON;
  $("pl-fs").setAttribute("aria-label", document.fullscreenElement ? "Exit full screen" : "Full screen");
  requestAnimationFrame(() => { fit(); framing.render(); });
});
window.addEventListener("resize", fit);
new ResizeObserver(fit).observe(document.querySelector("#player .player-bar"));

const framing = createFraming({
  wrap: $("pl-stage"), video, key: "tintype.player-framing",
  chip: $("pl-frame-chip"), button: $("pl-frame"), box: $("pl-frame-box"), hint: $("pl-frame-hint"),
  enabled: () => isOpen() && frames.length > 0,
  wheelNeedsCtrl: true, // the wheel turns the reel
});
video.addEventListener("loadeddata", () => framing.render());

// The picture, like a video app's: a tap plays or pauses; a double tap on
// the left or right third jumps back or forward (by "Jump by", and again
// with each further tap); holding it down plays 2× until you let go. A drag
// sideways or up and down turns the reel (RFD 0014: right or up is
// forward), and a flick keeps it turning, slowing to a stop; the mouse
// wheel or a trackpad does the same. Framed (framing.js), a drag pans and
// two fingers or Ctrl + wheel zoom.
{
  const stage = $("pl-stage");
  let g = null, lastTap = { t: 0, side: 0 }, single = null;
  // The reel: a position in photos, turned by drags, flicks and the wheel.
  let reel = null; // { pos, v (photos per ms), t, raf }
  const stopReel = () => { if (reel?.raf) cancelAnimationFrame(reel.raf); reel = null; };
  function coast(pos, v) {
    stopReel();
    if (Math.abs(v) < 0.004 || matchMedia("(prefers-reduced-motion: reduce)").matches) return endDrag();
    reel = { pos, v: Math.max(-0.12, Math.min(0.12, v)), t: performance.now(), raf: 0 }; // at most ~120 photos a second
    const tick = (now) => {
      if (!reel) return;
      const dt = Math.min(now - reel.t, 50);
      reel.t = now;
      reel.pos += reel.v * dt;
      reel.v *= Math.pow(0.994, dt); // slows to a stop in under a second
      const j = Math.round(reel.pos);
      if (j < 0 || j > frames.length - 1 || Math.abs(reel.v) < 0.003) { show(Math.min(Math.max(j, 0), frames.length - 1)); reel = null; return endDrag(); }
      if (j !== index()) show(j);
      reel.raf = requestAnimationFrame(tick);
    };
    reel.raf = requestAnimationFrame(tick);
  }
  // The wheel (or a trackpad) turns the reel: down or right is forward; a
  // pause while you scroll, playing again a moment after you stop (if it was).
  let wheelEnd = null, wheelPos = null;
  stage.addEventListener("wheel", (e) => {
    if (e.ctrlKey || !frames.length || e.target.closest(".pl-days")) return; // Ctrl + wheel: framing zooms
    e.preventDefault();
    stopReel();
    const unit = e.deltaMode === 1 ? 30 : 1, d = (Math.abs(e.deltaX) > Math.abs(e.deltaY) ? e.deltaX : e.deltaY) * unit;
    if (wheelPos === null) wheelPos = index();
    wheelPos = Math.min(Math.max(wheelPos + d / 25, 0), frames.length - 1);
    dragTo(Math.round(wheelPos));
    clearTimeout(wheelEnd);
    wheelEnd = setTimeout(() => { wheelPos = null; endDrag(); }, 350);
  }, { passive: false });
  const ripples = { "-1": $("pl-rip-l"), 1: $("pl-rip-r") }, rippleTimer = {};
  function jumpShown(d) {
    step(d);
    const r = ripples[d];
    r.querySelector("em").textContent = `${d < 0 ? "−" : "+"}${{ photo: "1 photo", "1h": "1 h", "6h": "6 h", "1d": "1 day" }[stepBy]}`;
    r.classList.add("show");
    clearTimeout(rippleTimer[d]);
    rippleTimer[d] = setTimeout(() => r.classList.remove("show"), 450);
  }
  function release() {
    if (!g?.held) return;
    boost = 1;
    applyRate();
    $("pl-fast").classList.remove("show");
    if (g.wasPaused) pause();
  }
  stage.addEventListener("pointerdown", (e) => {
    if (e.target.closest(".pl-days, button")) return;
    if (g) { clearTimeout(g.hold); release(); if (g.moved) endDrag(); g = null; return; } // a second finger: a pinch
    stage.setPointerCapture(e.pointerId);
    const turning = !!reel;
    stopReel(); // a touch stops the reel where it is
    g = { x: e.clientX, y: e.clientY, i: index(), moved: false, framed: framing.busy(), held: false, caught: turning };
    g.hold = setTimeout(() => {
      if (!g || g.moved || !frames.length) return;
      g.held = true;
      boost = 2;
      applyRate();
      $("pl-fast").classList.add("show");
      if (!playing()) { if (index() >= frames.length - 1) return; g.wasPaused = true; play(); }
    }, 450);
  });
  stage.addEventListener("pointermove", (e) => {
    if (!g || g.held) return;
    const dx = e.clientX - g.x, dy = e.clientY - g.y;
    if (!g.moved && Math.hypot(dx, dy) < 8) return;
    if (!g.moved) g.axis = Math.abs(dx) >= Math.abs(dy) ? "x" : "y";
    g.moved = true;
    clearTimeout(g.hold);
    if (g.framed) return; // panning or drawing the framing
    // the picture's width (or height) spans the whole range, at least 1 photo per 6 px
    const along = g.axis === "x" ? dx : -dy, size = g.axis === "x" ? stage.clientWidth : stage.clientHeight;
    const per = Math.max(Math.min(size / Math.max(frames.length, 1), 6), 2.5), pos = g.i + along / per;
    const now = performance.now();
    if (g.last) { const dt = Math.max(now - g.last.t, 1); g.v = 0.6 * ((pos - g.last.pos) / dt) + 0.4 * (g.v || 0); }
    g.last = { pos, t: now };
    dragTo(Math.round(pos));
  });
  stage.addEventListener("pointerup", (e) => {
    if (!g) return;
    clearTimeout(g.hold);
    const was = g;
    if (was.held) { release(); g = null; return; }
    g = null;
    // A flick keeps the reel turning (only if the finger was still moving).
    if (was.moved) return !was.framed && was.last && performance.now() - was.last.t < 80 ? coast(was.last.pos, was.v || 0) : endDrag();
    if (was.caught) return endDrag(); // a touch that stopped the reel isn't a tap
    const r = stage.getBoundingClientRect();
    const side = e.clientX < r.left + r.width / 3 ? -1 : e.clientX > r.right - r.width / 3 ? 1 : 0;
    const now = Date.now();
    if (side && side === lastTap.side && now - lastTap.t < 260) { // a double tap (and each tap after it)
      clearTimeout(single);
      lastTap = { t: now, side };
      return jumpShown(side);
    }
    lastTap = { t: now, side };
    // A side tap waits a moment: it may be the first of a double tap.
    clearTimeout(single);
    single = setTimeout(() => (playing() ? pause() : play()), side ? 280 : 0);
  });
  stage.addEventListener("pointercancel", () => { if (g) { clearTimeout(g.hold); release(); if (g.moved) endDrag(); g = null; } });
  stage.addEventListener("contextmenu", (e) => e.preventDefault()); // holding is 2×, not a menu
}

document.addEventListener("keydown", (e) => {
  if (!isOpen() || e.metaKey || e.ctrlKey || e.altKey) return;
  if (e.target.matches?.("input, select, textarea")) return; // typing; sliders step themselves (the seek bar: a photo)
  if ((e.key === " " || e.key === "Enter") && e.target.closest?.("button, a")) return; // a focused button presses
  if (!$("lb").hidden) return; // the photo viewer, over the tab, has the keys
  if (e.key === "Escape") { if (!$("pl-days").hidden) $("pl-days").hidden = true; else return; }
  else if (e.key === " ") playing() ? pause() : play();
  else if (e.key === "ArrowLeft") step(-1, e.shiftKey);
  else if (e.key === "ArrowRight") step(1, e.shiftKey);
  else if (e.key === "f" || e.key === "F") toggleFullscreen();
  else if (e.key === "[") jumpMove(-1);
  else if (e.key === "]") jumpMove(1);
  else if (e.key === "Home") show(0);
  else if (e.key === "End") { pause(); show(frames.length - 1); }
  else return;
  e.preventDefault();
});
