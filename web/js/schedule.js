// The daily schedule: a 24-hour bar of periods, and an editor per period
// (time range, camera profile, interval photos). Edits go into the settings
// draft like every other setting; Save sends them.
import { $, toast } from "./dom.js";
import { on } from "./bus.js";
import { S, effective, stage, profileColor } from "./settings.js";

const MAX_PERIODS = 5;
const INTERVALS = [1, 2, 5, 10, 15, 20, 30, 45, 60, 120, 180, 360];
const DAY = 24 * 60;
let activePeriod = -1; // from the status: the period in force now

const toMin = (hhmm) => { const [h, m] = hhmm.split(":").map(Number); return h * 60 + m; };
const toHHMM = (m) => `${String(Math.floor(m / 60) % 24).padStart(2, "0")}:${String(m % 60).padStart(2, "0")}`;
// [from, to) on a 0..2*DAY line; start == end is the whole day.
function span(p) {
  const from = toMin(p.start);
  let to = toMin(p.end);
  if (to <= from) to += DAY;
  return [from, to];
}
const periods = () => effective("periods") || [];

on("settings", render);
on("profiles", render);
on("draft", () => { renderBar(); renderChecks(); });
on("status", (st) => {
  activePeriod = st.schedule?.activePeriod ?? -1;
  renderBar();
  for (const [i, row] of [...document.querySelectorAll(".period")].entries()) row.classList.toggle("now", i === activePeriod);
});

function render() {
  if (!S) return;
  renderBar();
  renderRows();
  renderChecks();
  const sel = $("default-profile");
  sel.innerHTML = "";
  for (const n of Object.keys(effective("profiles"))) sel.add(new Option(n, n));
  sel.value = effective("defaultProfile");
  sel.closest("label").dataset.path = "defaultProfile";
  sel.closest("label").classList.toggle("unsaved", effective("defaultProfile") !== S.defaultProfile);
  $("period-add").disabled = periods().length >= MAX_PERIODS;
}
$("default-profile").onchange = (e) => stage("defaultProfile", e.target.value);

function renderBar() {
  const bar = $("day-bar");
  bar.innerHTML = "";
  periods().forEach((p, i) => {
    const [from, to] = span(p);
    const pieces = to > DAY ? [[from, DAY], [0, to - DAY]] : [[from, to]];
    for (const [a, b] of pieces) {
      const seg = document.createElement("button");
      seg.className = "seg-period" + (i === activePeriod ? " now" : "") + (p.photos ? " photos" : "");
      seg.style.left = `${(a / DAY) * 100}%`;
      seg.style.width = `${((b - a) / DAY) * 100}%`;
      seg.style.background = profileColor(p.profile);
      seg.title = `${p.start}–${p.end} · ${p.profile} · ${p.photos ? `photo every ${p.intervalMin} min` : "no photos"}`;
      seg.innerHTML = `<span>${p.profile}${p.photos ? " ◉" : ""}</span>`;
      seg.onclick = () => openSheet(i);
      bar.appendChild(seg);
    }
  });
  const now = new Date();
  const mark = document.createElement("i");
  mark.className = "now-mark";
  mark.style.left = `${((now.getHours() * 60 + now.getMinutes()) / DAY) * 100}%`;
  bar.appendChild(mark);
}

// Overlaps (the Pi will refuse them) and uncovered hours (allowed: no
// photos, default profile), said in words under the bar.
function renderChecks() {
  const owner = new Array(DAY).fill(-1), msgs = [];
  periods().forEach((p, i) => {
    const [from, to] = span(p);
    for (let m = from; m < to; m++) {
      const o = owner[m % DAY];
      if (o >= 0) { msgs.push(`⚠ Periods ${o + 1} and ${i + 1} overlap: fix before saving.`); return; }
      owner[m % DAY] = i;
    }
  });
  const gaps = [];
  for (let m = 0; m < DAY; m++) {
    if (owner[m] !== -1) continue;
    const start = m;
    while (m < DAY && owner[m] === -1) m++;
    gaps.push(`${toHHMM(start)}–${toHHMM(m)}`);
  }
  if (gaps.length) msgs.push(`Not in any period: ${gaps.join(", ")}: no photos, profile "${effective("defaultProfile")}".`);
  $("sched-checks").textContent = msgs.join(" ");
  $("sched-checks").className = "sched-checks" + (msgs.some((m) => m.startsWith("⚠")) ? " bad" : "");
}

// Each period is one row ("18:00 → 12:00 · day · photo every 10 min"); a tap
// opens its editor in a sheet.
const ivLabel = (m) => (m < 60 ? `${m} min` : `${m / 60} h`);
function renderRows() {
  const box = $("periods");
  box.innerHTML = "";
  periods().forEach((p, i) => {
    const row = document.createElement("button");
    row.className = "period" + (i === activePeriod ? " now" : "");
    row.innerHTML = `<i class="swatch"></i><span class="period-what"><span><b class="period-range"></b> <span class="now-tag">now</span></span>
      <span class="period-sum"></span></span><span class="chev" aria-hidden="true">›</span>`;
    row.querySelector(".swatch").style.background = profileColor(p.profile);
    row.querySelector(".period-range").textContent = `${p.start} → ${p.end}`;
    row.querySelector(".period-sum").textContent = `${p.profile} · ${p.photos ? `photo every ${ivLabel(p.intervalMin)}` : "no photos"}`;
    row.classList.toggle("unsaved", JSON.stringify(p) !== JSON.stringify(S.periods[i]));
    row.onclick = () => openSheet(i);
    box.appendChild(row);
  });
}

// ---- The period editor sheet ----
// Edits go into the draft as they're made (the rows and the bar follow);
// Cancel puts the period back as it was when the sheet opened.
let sheetIndex = -1, sheetBefore = null;

export function openSheet(i) {
  sheetIndex = i;
  sheetBefore = structuredClone(periods()[i]);
  const grid = $("ps-grid");
  grid.innerHTML = `
    <label data-path="periods.${i}.start">Start <input type="time" data-f="start"></label>
    <label data-path="periods.${i}.end">End <input type="time" data-f="end"></label>
    <label data-path="periods.${i}.profile">Profile <select data-f="profile"></select></label>
    <label data-path="periods.${i}.intervalMin">Photo every <select data-f="intervalMin"></select></label>
    <label data-path="periods.${i}.photos" class="period-toggle wide">Interval photos <input type="checkbox" data-f="photos"></label>
    <label data-path="periods.${i}.minLux" class="wide">Skip photos darker than (lux) <input type="number" min="0" step="1" placeholder="0 = keep all" data-f="minLux"></label>`;
  const p = periods()[i], f = (name) => grid.querySelector(`[data-f=${name}]`);
  for (const n of Object.keys(effective("profiles"))) f("profile").add(new Option(n, n));
  const ivs = INTERVALS.includes(p.intervalMin) ? INTERVALS : [...INTERVALS, p.intervalMin].sort((a, b) => a - b);
  for (const m of ivs) f("intervalMin").add(new Option(ivLabel(m), m));
  f("start").value = p.start; f("end").value = p.end; f("profile").value = p.profile;
  f("photos").checked = p.photos; f("intervalMin").value = p.intervalMin; f("minLux").value = p.minLux || "";
  const sync = () => {
    const q = periods()[i];
    $("ps-title").textContent = `Period ${i + 1} · ${q.start} → ${q.end}`;
    f("intervalMin").disabled = f("minLux").disabled = !q.photos;
    for (const l of grid.querySelectorAll("[data-path]")) {
      const k = l.dataset.path.split(".")[2];
      l.classList.toggle("unsaved", JSON.stringify(q[k]) !== JSON.stringify(S.periods[i]?.[k]));
    }
  };
  const read = { start: (el) => el.value, end: (el) => el.value, profile: (el) => el.value, photos: (el) => el.checked,
    intervalMin: (el) => Number(el.value), minLux: (el) => Number(el.value) || 0 };
  for (const [name, get] of Object.entries(read)) {
    f(name).addEventListener("change", () => {
      const v = get(f(name));
      if ((name === "start" || name === "end") && !v) return; // a cleared time field: keep the old value
      stage(`periods.${i}.${name}`, v);
      sync();
      renderRows();
    });
  }
  sync();
  $("period-sheet").hidden = false;
}

function closeSheet() { $("period-sheet").hidden = true; sheetIndex = -1; }
$("ps-done").onclick = closeSheet;
$("ps-cancel").onclick = () => {
  if (sheetIndex >= 0) stage(`periods.${sheetIndex}`, sheetBefore);
  closeSheet();
  renderRows();
};
$("ps-remove").onclick = () => {
  stage("periods", periods().filter((_, j) => j !== sheetIndex));
  closeSheet();
  renderRows();
};
$("period-sheet").addEventListener("click", (e) => { if (e.target === $("period-sheet")) closeSheet(); });
document.addEventListener("keydown", (e) => { if (e.key === "Escape" && !$("period-sheet").hidden) closeSheet(); });

// A new period: the second half of the longest one (always fits, no overlap).
$("period-add").onclick = () => {
  const list = periods();
  if (list.length >= MAX_PERIODS) return toast(`At most ${MAX_PERIODS} periods`, true);
  if (!list.length) {
    stage("periods", [{ start: "00:00", end: "00:00", profile: effective("defaultProfile"), photos: false, intervalMin: 10, minLux: 0 }]);
    renderRows();
    return openSheet(0);
  }
  let longest = 0;
  list.forEach((p, i) => { const [a, b] = span(p), [c, d] = span(list[longest]); if (b - a > d - c) longest = i; });
  const p = list[longest], [from, to] = span(p);
  if (to - from < 2) return toast("No room for another period", true);
  const mid = toHHMM((from + Math.floor((to - from) / 2)) % DAY);
  const next = list.map((q) => ({ ...q }));
  next[longest].end = mid;
  next.splice(longest + 1, 0, { ...p, start: mid, end: p.end, photos: false, minLux: 0 });
  stage("periods", next);
  renderRows();
  openSheet(longest + 1);
};
