// Plantings: a plant (or any subject) with a Day 1 the owner picks;
// its age, "Day N", shows on the Timelapse tab, in the photos, drawn
// on the timelapse pictures and saved videos, and in the live stamp. One runs at a
// time; ended ones keep their days and play as their own stretch.
// Saved at once (not through Review & save): a planting is a record, not a camera
// setting. When a day starts is Settings › Days.
import { $, toast } from "./dom.js";
import { req } from "./api.js";
import { on } from "./bus.js";
import { applyView, S } from "./settings.js";
import { runningPlanting, allPlantings, plantingDayKey, addDays, dayStart, dayStartsAt, pad } from "./format.js";
import { go } from "./url.js";

const today = () => plantingDayKey(Date.now() / 1000);
const shortDate = (k) => new Date(`${k}T12:00`).toLocaleDateString(undefined, { day: "numeric", month: "short" });
const between = (a, b) => Math.round((Date.parse(`${b}T00:00Z`) - Date.parse(`${a}T00:00Z`)) / 86400000);
const el = (tag, cls, text) => Object.assign(document.createElement(tag), cls ? { className: cls } : {}, text != null ? { textContent: text } : {});

// The running planting's Day today, from the server (settings and status carry
// plantingNow: {name, day1, day}; day 0 = not started yet).
let plantingNow = null;
on("settings", (v) => { plantingNow = v.plantingNow || null; });
on("status", (st) => { plantingNow = st.plantingNow || null; renderLine(); });

// The line on the Timelapse tab.
function renderLine() {
  if (!S) return;
  const b = $("tl-planting"), g = runningPlanting(), day = plantingNow?.day || 0;
  b.textContent = "";
  if (g) {
    const left = el("span");
    left.append(el("b", null, g.name), ` · since ${shortDate(g.day1)}`);
    b.append(left, el("span", "g-day", day ? `Day ${day} ›` : `starts ${shortDate(g.day1)} ›`));
  } else {
    b.append(el("span", null, "Track a plant's age"), el("span", "g-day muted", "Start a planting ›"));
  }
}
on("settings", renderLine);
setInterval(renderLine, 60000); // a new day

// The first timelapse photo, to say which Day it was.
let firstPhoto = null;
on("photos", (list) => { firstPhoto = list.filter((p) => p.source === "timelapse").reduce((a, p) => (!a || p.taken < a.taken ? p : a), null); });

let isNew = false;
function open() {
  const g = runningPlanting();
  isNew = !g;
  $("gs-title").textContent = g ? "This planting" : "Start a planting";
  $("gs-name").value = g ? g.name : `Planting ${allPlantings().length + 1}`;
  $("gs-day1").value = g ? g.day1 : today();
  $("gs-end").hidden = !g;
  renderToday();
  renderHistory();
  $("planting-sheet").hidden = false;
}
function renderToday() {
  const d1 = $("gs-day1").value;
  if (!d1) return;
  const n = between(d1, today()) + 1;
  $("gs-today").textContent = n >= 1 ? `Day ${n}` : `in ${1 - n} d`;
  const m = dayStart(), hint = $("gs-hint");
  hint.textContent = "Set either one: the date, or today's day. ";
  if (firstPhoto) {
    const k = plantingDayKey(firstPhoto.taken), f = between(d1, k) + 1;
    if (f >= 1) hint.append(`Your first timelapse photo (${shortDate(k)}) was Day ${f}. `);
  }
  hint.append(`Days start at ${m ? `${pad(Math.floor(m / 60))}:${pad(m % 60)}` : "midnight"} (`);
  const a = el("a", null, "Settings › Days");
  a.href = "/settings/days";
  a.onclick = () => { $("planting-sheet").hidden = true; };
  hint.append(a, ").");
}
function renderHistory() {
  const box = $("gs-hist"), done = allPlantings().filter((g) => g.end).sort((a, b) => (a.day1 < b.day1 ? 1 : -1));
  box.textContent = "";
  if (!done.length) return;
  box.append(el("h3", null, "Earlier plantings"));
  for (const g of done) {
    const b = el("button");
    b.append(el("span", null, g.name), el("small", null, `${shortDate(g.day1)} – ${shortDate(g.end)} · ${between(g.day1, g.end) + 1} days`));
    b.title = "Play this planting";
    b.onclick = () => {
      $("planting-sheet").hidden = true;
      go(`/timelapse/custom?from=${dayStartsAt(g.day1)}&to=${dayStartsAt(addDays(g.end, 1)) - 1}`);
    };
    box.append(b);
  }
}

async function save(list, said) {
  try {
    applyView(await req("PATCH", "/api/settings", { plantings: list }));
    $("planting-sheet").hidden = true;
    toast(said);
  } catch (e) {
    toast(e.message, true);
  }
}
$("tl-planting").onclick = open;
$("gs-day1").oninput = renderToday;
for (const [id, d] of [["gs-minus", 1], ["gs-plus", -1]]) {
  // Today is Day n-1 (n+1): Day 1 was a day later (earlier).
  $(id).onclick = () => { $("gs-day1").value = addDays($("gs-day1").value || today(), d); renderToday(); };
}
$("gs-cancel").onclick = () => { $("planting-sheet").hidden = true; };
$("planting-sheet").addEventListener("click", (e) => { if (e.target === $("planting-sheet")) $("planting-sheet").hidden = true; });
$("gs-save").onclick = () => {
  const name = $("gs-name").value.trim(), day1 = $("gs-day1").value;
  if (!name || !day1) return toast("A planting needs a name and its Day 1", true);
  const others = allPlantings().filter((g) => g.end);
  save([...others, { name, day1 }], isNew ? `Started ${name}` : `Saved ${name}`);
};
$("gs-end").onclick = () => {
  const g = runningPlanting();
  if (!g) return;
  save(allPlantings().map((x) => (x === g ? { ...x, end: today() < x.day1 ? x.day1 : today() } : x)), `Ended ${g.name}: its photos keep their days`);
};
document.addEventListener("keydown", (e) => { if (e.key === "Escape" && !$("planting-sheet").hidden) $("planting-sheet").hidden = true; });
