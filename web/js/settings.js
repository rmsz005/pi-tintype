// Settings. The server holds the saved copy. Edits go into a local draft and
// nothing is sent until the user saves (save.js): then the draft is sent as
// one patch, and the reply (the new truth, with how each part of the system
// applied it) is announced to the rest of the page as a "settings" event.
import { $, toast } from "./dom.js";
import { req, DASH_ID } from "./api.js";
import { fmtShutter, hhmm, dayKey, dayLabel, setDays } from "./format.js";
import { on, emit } from "./bus.js";

// The latest settings view (read-only outside this module). ACTIVE is the
// profile in force now; EDITING the profile the controls below edit.
export let S = null, D = null, CAM = {}, ZOOMS = [1], ACTIVE = null, EDITING = null;

const getPath = (obj, path) => path.split(".").reduce((o, k) => (o == null ? o : o[k]), obj);
function patchFor(path, value) {
  const keys = path.split("."), out = {};
  let o = out;
  keys.slice(0, -1).forEach((k) => (o = o[k] = {}));
  o[keys[keys.length - 1]] = value;
  return out;
}

export function applyView(v) {
  S = v.settings; D = v.defaults; CAM = v.camera || {}; ZOOMS = v.zoomLevels || [1];
  setDays(S.days, S.plantings);
  if (v.active) ACTIVE = v.active;
  if (!EDITING || !effective("profiles")?.[EDITING]) EDITING = ACTIVE in (effective("profiles") || {}) ? ACTIVE : Object.keys(S.profiles)[0];
  // Drop draft edits the saved settings now already match (e.g. saved elsewhere).
  for (const [path, d] of draft) if (same(d.value, savedValue(path))) draft.delete(path);
  renderControls();
  $("cam-label").textContent = CAM.label || CAM.model || "no camera";
  emit("settings", v);
}

export async function loadSettings() {
  try { applyView(await req("GET", "/api/settings")); } catch (e) { toast(`Settings: ${e.message}`, true); }
}

// ---- Draft: edits waiting for Save ----
// path -> { value, base }: base is the saved value when the edit was made, to
// spot a value changed on another device in the meantime.
const draft = new Map();
// Deep equality that ignores object key order (the server sorts map keys).
const canonical = (v) => JSON.stringify(v, (k, x) =>
  x && typeof x === "object" && !Array.isArray(x) ? Object.fromEntries(Object.entries(x).sort(([p], [q]) => (p < q ? -1 : 1))) : x);
const same = (a, b) => canonical(a) === canonical(b);
const savedValue = (path) => (path.startsWith("tuning.") ? CAM.tuning : getPath(S, path));

// Profiles and periods are saved as a whole (the server replaces them), so an
// edit inside one stages the whole object; rows still compare field by field.
const CONTAINERS = ["profiles", "periods"];
const containerOf = (path) => CONTAINERS.find((c) => path.startsWith(c + "."));
function setPath(obj, path, value) {
  const keys = path.split("."), last = keys.pop();
  const parent = keys.reduce((o, k) => (o[k] ??= {}), obj);
  if (value === undefined) delete parent[last];
  else parent[last] = value;
}

// The value to show: the draft's if there is one, else the saved one.
export function effective(path) {
  const c = containerOf(path);
  if (c) return getPath({ [c]: effective(c) }, path);
  return draft.has(path) ? draft.get(path).value : savedValue(path);
}

// Puts an edit in the draft (or takes it out when it matches the saved value).
// undefined removes a key (e.g. a deleted profile).
export function stage(path, value) {
  const c = containerOf(path);
  if (c) {
    const copy = structuredClone(effective(c));
    setPath({ [c]: copy }, path, value);
    return stage(c, copy);
  }
  if (same(value, savedValue(path))) draft.delete(path);
  else draft.set(path, { value, base: draft.get(path)?.base ?? savedValue(path) });
  for (const row of document.querySelectorAll("[data-path]")) markRow(row, row.dataset.path);
  if (S) renderAdvancedSummary();
  emit("draft", draft.size);
}

// The default of a field (a profile field's default is the default profile's).
const defaultOf = (path) => getPath(D, path.replace(/^profiles\.[^.]+\./, "profiles.default."));

function markRow(row, path) {
  row.classList.toggle("unsaved", !same(effective(path), savedValue(path)));
  row.classList.toggle("changed", !path.startsWith("tuning.") && defaultOf(path) !== undefined && !same(effective(path), defaultOf(path)));
}

// The profile the controls edit; the editor switches it.
export function setEditing(name) {
  EDITING = name;
  renderControls();
}

on("status", (st) => {
  const a = st.schedule?.activeProfile;
  if (a && a !== ACTIVE) { ACTIVE = a; if (S) renderControls(); } // the status can answer before the settings
});

// The paths with unsaved edits (to mark the tabs they belong to).
export const draftPaths = () => [...draft.keys()];

export function discardDraft() {
  draft.clear();
  renderControls();
  emit("settings", { settings: S, defaults: D, camera: CAM, zoomLevels: ZOOMS });
  emit("draft", 0);
}

// The draft as a list for the confirmation: label, saved value, new value,
// and whether the saved value changed elsewhere since the edit. Profiles are
// listed field by field, the schedule as a whole.
export function pendingChanges() {
  const out = [];
  for (const [path, d] of draft) {
    const elsewhere = !same(d.base, savedValue(path));
    if (path === "profiles") {
      const saved = S.profiles, now = d.value;
      for (const name of new Set([...Object.keys(saved), ...Object.keys(now)])) {
        if (!saved[name]) { out.push({ path, label: `Profile ${name}`, old: "–", new: "added", changedElsewhere: elsewhere }); continue; }
        if (!now[name]) { out.push({ path, label: `Profile ${name}`, old: "existed", new: "deleted", changedElsewhere: elsewhere }); continue; }
        for (const [rel, v] of leaves(now[name], "")) {
          const was = getPath(saved[name], rel.slice(1));
          if (same(was, v)) continue;
          const spec = SPECS.get(rel.slice(1));
          out.push({ path, label: `${name} · ${spec?.label || rel.slice(1)}`, old: showValue(spec, JSON.stringify(was)),
            new: showValue(spec, JSON.stringify(v)), changedElsewhere: elsewhere });
        }
      }
      continue;
    }
    const spec = specFor(path);
    out.push({ path, label: labelFor(path), old: showValue(spec, JSON.stringify(savedValue(path)) ?? ""),
      new: showValue(spec, JSON.stringify(d.value)), changedElsewhere: elsewhere });
  }
  return out;
}

// Saves the draft as one change. Returns the server's reply; throws (keeping
// the draft) if the Pi refuses it.
export async function saveDraft() {
  const patch = {};
  for (const [path, d] of draft) mergePatch(patch, patchFor(path, d.value));
  const v = await req("PATCH", "/api/settings", patch);
  draft.clear();
  if (v.change) lastChangeId = Math.max(lastChangeId ?? 0, v.change.id);
  applyView(v);
  emit("draft", 0);
  return v;
}

// Reads the settings back from the Pi and returns the saved paths whose value
// isn't what was sent (empty = everything persisted as asked).
export async function verifySaved(sent) {
  const v = await req("GET", "/api/settings");
  const tuning = v.camera?.tuning;
  return sent.filter((c) => !same(c.path.startsWith("tuning.") ? tuning : getPath(v.settings, c.path), c.value));
}

function mergePatch(into, p) {
  for (const [k, v] of Object.entries(p)) {
    if (v && typeof v === "object" && !Array.isArray(v)) mergePatch((into[k] ??= {}), v);
    else into[k] = v;
  }
}

window.addEventListener("beforeunload", (e) => { if (draft.size) e.preventDefault(); });

// Immediate save, for actions that aren't settings edits (moving the focus box).
export async function sendSettings(patch) {
  try {
    await saveSettings(patch);
  } catch (e) {
    toast(e.message, true);
    loadSettings();
  }
}

// The same, but a failure is the caller's to show (throws).
export async function saveSettings(patch) {
  const v = await req("PATCH", "/api/settings", patch);
  applyView(v);
  offerUndo(v.change);
}

// ---- Change notices and Undo ----
// Every change shows what it did with an Undo button; a change made on another
// dashboard shows up here too (that's how a slider moved by accident on a
// phone gets noticed). Moving the focus box is too frequent to announce.

let lastChangeId = null; // newest change already seen; null until the first status

export function describeChange(ch) {
  return ch.fields.map((f) => {
    const spec = specFor(f.path);
    return `${labelFor(f.path)}: ${showValue(spec, f.old)} → ${showValue(spec, f.new)}`;
  }).join(", ");
}

const specFor = (path) => SPECS.get(path.replace(/^profiles\.[^.]+\./, "")) || SPECS.get(path.replace(/^tuning\..*/, "tuning"));
function labelFor(path) {
  const m = path.match(/^profiles\.([^.]+)\./);
  const label = specFor(path)?.label || path;
  return m ? `${m[1]} · ${label}` : label;
}

function showValue(spec, raw) {
  if (raw === "" || raw === undefined) return "unset";
  const v = JSON.parse(raw);
  if (spec?.options) return (spec.options.find(([o]) => String(o) === String(v)) || [, v])[1];
  if (spec?.fmt) return spec.fmt(v);
  if (typeof v === "boolean") return v ? "on" : "off";
  return v === "" ? "none" : String(v);
}

const announced = (ch) => ch && !ch.fields.every((f) => f.path.startsWith("focus.spot."));

function offerUndo(ch, prefix = "") {
  if (!announced(ch)) return;
  lastChangeId = Math.max(lastChangeId ?? 0, ch.id);
  toast(prefix + describeChange(ch), false, { label: "Undo", run: () => undoChange(ch.id) });
}

export async function undoChange(id) {
  try {
    const v = await req("POST", "/api/settings/undo", { id });
    if (v.change) lastChangeId = Math.max(lastChangeId ?? 0, v.change.id);
    applyView(v);
    if (v.change) toast(`Undone: ${describeChange(v.change)}`);
  } catch (e) { toast(e.message, true); }
}

on("status", (st) => {
  const changes = st.changes || [];
  const newest = changes.length ? changes[0].id : 0;
  if (lastChangeId === null) { lastChangeId = newest; return; } // older ones aren't news
  const fresh = changes.filter((ch) => ch.id > lastChangeId).reverse(); // oldest first
  lastChangeId = Math.max(lastChangeId, newest);
  const others = fresh.filter((ch) => ch.by.dashboard !== DASH_ID);
  if (!others.length) return;
  loadSettings(); // show the new values
  const ch = others.filter(announced).pop();
  if (ch) offerUndo(ch, `Changed on ${ch.by.device}: `);
});

// On touch screens a finger scrolling the page must never move a slider: only
// a deliberate sideways drag counts. A tap, or a touch that turns into a
// vertical scroll, puts the slider back and changes nothing. Mouse and
// keyboard changes count as usual.
function scrollSafeSlider(input, show, send) {
  let g = null; // the current touch gesture
  const revert = () => { if (input.value !== g.start) { input.value = g.start; show(); } };
  input.addEventListener("pointerdown", (e) => {
    g = e.pointerType === "mouse" ? null : { x: e.clientX, y: e.clientY, start: input.value, ok: false };
  });
  input.addEventListener("pointermove", (e) => {
    if (!g || g.ok) return;
    const dx = Math.abs(e.clientX - g.x), dy = Math.abs(e.clientY - g.y);
    if (dx > 12 && dx > 2 * dy) { g.ok = true; send(); }
    else if (dy > 8) revert();
  });
  const end = () => { if (g && !g.ok) revert(); g = null; };
  input.addEventListener("pointerup", end);
  input.addEventListener("pointercancel", end); // the browser took the touch for scrolling
  input.addEventListener("input", () => { show(); if (!g || g.ok) send(); });
}

// Control specs: path into the settings, how to show it, and how to label it.
const fmt2 = (v) => Number(v).toFixed(2);
// profile: true = the setting belongs to a profile (and is edited for EDITING).
// The everyday controls of a profile; the rest are under "More profile settings".
const EVERYDAY = [
  { path: "look.ev", profile: true, label: "Brighter / darker", type: "range", min: -2, max: 2, step: 0.1,
    fmt: (v) => `${v > 0 ? "+" : ""}${Number(v).toFixed(1)} EV`,
    hint: "Changes the exposure itself, like a real camera. 0 = automatic." },
  { path: "look.contrast", profile: true, label: "Contrast", type: "range", min: 0, max: 2, step: 0.05, fmt: fmt2 },
  { path: "look.saturation", profile: true, label: "Colour", type: "range", min: 0, max: 2, step: 0.05, fmt: fmt2,
    hint: "0 = black and white, 1 = natural." },
  { path: "look.sharpness", profile: true, label: "Sharpness", type: "range", min: 0, max: 3, step: 0.05, fmt: fmt2,
    hint: "1 = the camera's default. Above 2 brings out fine detail, with a little more grain." },
];
const FOCUS = [
  { path: "lens.mode", profile: true, label: "Focus", type: "select",
    options: [["auto", "Auto: focus before each photo"], ["continuous", "Continuous"], ["manual", "Manual (fixed distance)"]] },
  { path: "lens.lens", profile: true, label: "Manual focus distance", type: "range", min: 0, max: 10, step: 0.1,
    fmt: (v) => (v <= 0 ? "infinity" : `${Math.round(100 / v)} cm`), show: () => effective(`profiles.${EDITING}.lens.mode`) === "manual" },
];
const ADVANCED = [
  { group: "Image", profile: true },
  { path: "look.brightness", profile: true, label: "Brightness offset", type: "range", min: -0.2, max: 0.2, step: 0.01, fmt: fmt2,
    hint: "Lifts or lowers every pixel equally; above ~0.05 the picture looks washed out. Prefer Brighter / darker." },
  { path: "look.denoise", profile: true, label: "Noise reduction", type: "select", options: [["hq", "High quality"], ["fast", "Fast"], ["off", "Off"]] },
  { path: "photo.quality", profile: true, label: "Photo JPEG quality", type: "range", min: 80, max: 98, step: 1, fmt: (v) => `${v}` },
  { group: "Exposure & colour", profile: true },
  { path: "look.metering", profile: true, label: "Metering", type: "select",
    options: [["matrix", "Whole frame (recommended)"], ["centre", "Centre-weighted"], ["spot", "Spot"]] },
  { path: "look.exposure", profile: true, label: "Exposure mode", type: "select",
    options: [["normal", "Normal"], ["short", "Short (less motion blur)"], ["long", "Long (brighter in low light)"]] },
  { path: "look.whiteBalance", profile: true, label: "White balance", type: "select",
    options: ["auto", "daylight", "cloudy", "indoor", "fluorescent", "incandescent", "tungsten"].map((v) => [v, v[0].toUpperCase() + v.slice(1)]) },
  { path: "look.mainsHz", profile: true, label: "Anti-flicker (mains)", type: "select", numeric: true,
    options: [[50, "50 Hz (Europe)"], [60, "60 Hz (Americas)"], [0, "Off"]] },
];
// Shared by every profile.
const CAMERA = [
  { path: "framing.hflip", label: "Flip horizontally", type: "toggle" },
  { path: "framing.vflip", label: "Flip vertically", type: "toggle" },
  { tuning: true, label: "Colour profile" },
  { group: "Live view" },
  { path: "live.autoplay", label: "Start live view automatically", type: "toggle",
    hint: "Opening the Live tab starts live view. It still stops after 10 minutes, and when you leave the tab or the page." },
  { path: "live.fps", label: "Live frame rate", type: "range", min: 2, max: 8, step: 1, fmt: (v) => `${v} fps` },
  { path: "live.bitrateKbps", label: "Live bitrate", type: "range", min: 500, max: 4000, step: 250,
    fmt: (v) => `${(v / 1000).toFixed(2)} Mbps` },
  { path: "live.resolution", label: "Live resolution", type: "select",
    options: [["standard", "Standard · 1280×960"], ["high", "High · 1440×1088"]],
    hint: "High has 12% more detail per side and uses a little more Wi-Fi. Changing it restarts the camera for a second." },
  { path: "live.timestamp", label: "Date & time on live video", type: "select",
    options: [["bottom-left", "Bottom left"], ["bottom-right", "Bottom right"], ["top-left", "Top left"], ["top-right", "Top right"], ["off", "Off"]] },
  // Move markers: only where the Pi knows them (a dashboard can be cached across versions).
  { group: "Timelapse", show: () => S.moves !== undefined || S.retention !== undefined },
  { path: "moves.detect", label: "Look for moves", type: "toggle", showHint: true, show: () => S.moves !== undefined,
    hint: "Marks the photos where something was moved (a pot, the camera, a plant) in the timelapse player. A detected move shows up about 50 minutes late. Markers you add or remove yourself stay either way." },
  // Keep N days on the camera.
  { path: "retention.keepDays", label: "Keep photos on this camera", type: "select", numeric: true, showHint: true,
    show: () => S.retention !== undefined,
    options: [[0, "All (never remove)"], [7, "7 days"], [14, "14 days"], [30, "30 days"], [60, "60 days"], [90, "90 days"], [180, "180 days"], [365, "1 year"]],
    hint: "Older timelapse photos are removed from the SD card, a few at a time, only once their copy in storage is checked to be exact. Copies in storage are never removed. Favourites, archived and manual photos stay. Needs storage." },
];

// When a new day starts: the Day number of plantings, and (with
// "Everything") the gallery's days, the day chips and the timelapse ticks.
const DAYS = [
  { path: "days.scope", label: "What follows it", type: "select",
    options: [["all", "Everything: the Day number, gallery days, day chips, ticks"], ["age", "Only the Day number"]],
    hint: "A day is named after the date it starts on: with 18:02, Mon 5 Oct runs from 5 Oct 18:02 to 6 Oct 18:02. Times on photos and in videos stay the real time." },
];
function dayStartRow() {
  const path = "days.start", row = document.createElement("div");
  row.className = "row";
  row.dataset.path = path;
  row.innerHTML = `<label><span class="name">A new day starts at</span></label><input type="time" step="60" id="days-start"><div class="seg day-picks" role="group"></div>
    <div class="hint">E.g. when the lights come on, so a planting's Day changes then, not at midnight.</div>`;
  const input = row.querySelector("input");
  input.value = effective(path) || "00:00";
  input.onchange = () => stage(path, input.value || "00:00");
  // Midnight, and when each period of the schedule starts (by its profile).
  const picks = [["00:00", "Midnight"]];
  for (const p of effective("periods") || []) if (!picks.some(([t]) => t === p.start)) picks.push([p.start, `${p.profile} starts`]);
  for (const [t, label] of picks) {
    const b = document.createElement("button");
    b.textContent = `${label} · ${t}`;
    b.setAttribute("aria-pressed", String(input.value === t));
    b.onclick = () => {
      input.value = t;
      stage(path, t);
      for (const x of row.querySelectorAll(".day-picks button")) x.setAttribute("aria-pressed", String(x === b));
    };
    row.querySelector(".day-picks").appendChild(b);
  }
  markRow(row, path);
  return row;
}

// Labels for change notices: every control above, plus settings changed elsewhere.
// Which photos call the before-photo hook (RFD 0011; hook.js shows the rest).
const HOOK = [
  { path: "hook.timelapse", label: "Timelapse photos", type: "toggle",
    hint: "Called the lead time before each scheduled photo; the photo is taken on time whatever it answers." },
  { path: "hook.manual", label: "Take photo", type: "toggle",
    hint: "Called first, then the photo waits the lead time." },
  { path: "hook.focus", label: "Focus assist", type: "toggle",
    hint: "Called when focus assist starts and every 20 s while it runs." },
];
const SPECS = new Map([...EVERYDAY, ...FOCUS, ...ADVANCED, ...CAMERA, ...DAYS, ...HOOK].filter((s) => s.path).map((s) => [s.path, s]));
for (const [path, label, extra] of [
  ["framing.zoom", "Zoom", { fmt: (v) => `${v}×` }],
  ["tuning", "Colour profile"],
  ["periods", "Schedule", { fmt: (v) => summarizePeriods(v) }],
  ["defaultProfile", "Profile outside periods"],
  ["days.start", "A new day starts at"],
  ["plantings", "Plantings", { fmt: (v) => (v?.length ? v.map((g) => `${g.name} from ${g.day1}${g.end ? ` to ${g.end}` : ""}`).join(" · ") : "none") }],
  ["lock.enabled", "Exposure lock"],
  ["lock.shutterUs", "Locked shutter", { fmt: (v) => (v ? `1/${Math.round(1e6 / v)} s` : "auto") }],
  ["lock.gain", "Locked gain"],
  ["lock.colourGains", "Locked colour"],
]) SPECS.set(path, { label, ...extra });

// The profile picker: a chip per profile (which one the controls below
// edit), and new / rename / delete. Like every edit, these only take effect
// with Save.
function profileEditor() {
  const row = document.createElement("div");
  row.className = "profile-row";
  const names = Object.keys(effective("profiles"));
  row.innerHTML = `<div class="profile-chips" role="group" aria-label="Profile to edit"></div>
    <div class="profile-acts"><button data-act="presets" class="primary">Presets</button><button data-act="new">New</button><button data-act="rename">Rename</button><button data-act="delete">Delete</button></div>
    <div class="profile-form" hidden><input maxlength="24" aria-label="Profile name" placeholder="name, e.g. night"><button class="primary" data-act="ok">OK</button><button data-act="cancel">Cancel</button></div>
    <div class="hint"></div>`;
  const chips = row.querySelector(".profile-chips"), form = row.querySelector(".profile-form"), input = form.querySelector("input");
  for (const n of names) {
    const b = document.createElement("button");
    b.className = "profile-chip";
    b.dataset.profile = n;
    b.setAttribute("aria-pressed", String(n === EDITING));
    b.innerHTML = `<i class="swatch"></i><span></span>`;
    b.querySelector(".swatch").style.background = profileColor(n);
    b.querySelector("span").textContent = n;
    if (n === ACTIVE) b.insertAdjacentHTML("beforeend", `<small>in use</small>`);
    b.onclick = () => setEditing(n);
    chips.appendChild(b);
  }
  row.querySelector(".hint").textContent = "Periods in Timelapse choose which profile is in use when.";
  let mode = null;
  const ask = (m, value) => { mode = m; form.hidden = false; input.value = value; input.focus(); input.select(); };
  row.querySelector("[data-act=presets]").onclick = () => emit("open-presets", EDITING);
  row.querySelector("[data-act=new]").onclick = () => ask("new", "");
  row.querySelector("[data-act=rename]").onclick = () => ask("rename", EDITING);
  row.querySelector("[data-act=cancel]").onclick = () => { form.hidden = true; };
  input.onkeydown = (e) => { if (e.key === "Enter") row.querySelector("[data-act=ok]").click(); };
  row.querySelector("[data-act=ok]").onclick = () => {
    const name = input.value.trim();
    if (!/^[A-Za-z0-9_-]{1,24}$/.test(name)) return toast("Use 1-24 letters, digits, - or _", true);
    if (name !== EDITING && names.includes(name)) return toast(`There is already a profile ${name}`, true);
    const profiles = structuredClone(effective("profiles"));
    if (mode === "new") {
      if (names.length >= 8) return toast("At most 8 profiles", true);
      profiles[name] = structuredClone(profiles[EDITING]); // start from the one being edited
      stage("profiles", profiles);
    } else if (name !== EDITING) {
      const renamed = Object.fromEntries(Object.entries(profiles).map(([k, v]) => [k === EDITING ? name : k, v]));
      stage("profiles", renamed);
      stage("periods", effective("periods").map((p) => (p.profile === EDITING ? { ...p, profile: name } : p)));
      if (effective("defaultProfile") === EDITING) stage("defaultProfile", name);
    }
    setEditing(name);
    emit("profiles");
  };
  row.querySelector("[data-act=delete]").onclick = () => {
    if (names.length < 2) return toast("The last profile can't be deleted", true);
    const users = effective("periods").map((p, i) => (p.profile === EDITING ? `period ${i + 1}` : null)).filter(Boolean);
    if (effective("defaultProfile") === EDITING) users.push("outside periods");
    if (users.length) return toast(`${EDITING} is used by ${users.join(", ")}: pick another profile there first`, true);
    stage(`profiles.${EDITING}`, undefined);
    setEditing(names.find((n) => n !== EDITING));
    emit("profiles");
  };
  return row;
}

// [path, value] for every leaf of an object (arrays are leaves).
function leaves(obj, prefix) {
  return Object.entries(obj).flatMap(([k, v]) =>
    v && typeof v === "object" && !Array.isArray(v) ? leaves(v, `${prefix}.${k}`) : [[`${prefix}.${k}`, v]]);
}

// "18:00–12:00 day every 10 min · 12:00–18:00 night, no photos"
export function summarizePeriods(periods) {
  if (!periods?.length) return "no periods";
  return periods.map((p) => `${p.start}–${p.end} ${p.profile}${p.photos ? ` every ${p.intervalMin} min` : ", no photos"}`).join(" · ");
}

// A stable colour per profile name (the schedule bar and the editor).
const PALETTE = ["#4f8cff", "#a06cff", "#ff9f43", "#2ecc71", "#e84393", "#00b8d4", "#ffd32a", "#8395a7"];
export function profileColor(name) {
  let h = 0;
  for (const c of name) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  return PALETTE[h % PALETTE.length];
}

function tuningLabel(f) {
  if (f.includes("_noir")) return "NoIR (camera without infrared filter)";
  if (f.includes("_wide")) return "Wide-angle lens";
  return f.replace(/\.json$/, "") === CAM.model ? "Standard" : f;
}

function controlRow(spec) {
  const row = document.createElement("div");
  row.className = "row";
  if (spec.group) {
    row.className = "group-title";
    row.textContent = spec.profile ? `${spec.group} · ${EDITING}` : spec.group;
    return row;
  }
  if (spec.tuning) {
    const opts = CAM.tuningOptions || [];
    row.innerHTML = `<label><span class="name">${spec.label}</span></label>`;
    const sel = document.createElement("select");
    for (const f of opts) sel.add(new Option(tuningLabel(f), f));
    const path = `tuning.${CAM.model}`;
    row.dataset.path = path;
    sel.value = effective(path) || "";
    sel.disabled = !CAM.model || opts.length < 2;
    sel.onchange = () => stage(path, sel.value);
    row.appendChild(sel);
    row.insertAdjacentHTML("beforeend", `<div class="hint">NoIR removes the pink cast of cameras without an infrared filter. Changing it restarts the camera for a few seconds.</div>`);
    markRow(row, path);
    return row;
  }
  const path = spec.profile ? `profiles.${EDITING}.${spec.path}` : spec.path;
  const value = effective(path);
  row.dataset.path = path;
  markRow(row, path);
  if (spec.type === "toggle") {
    row.innerHTML = `<label class="toggle"><span class="name">${spec.label}</span><input type="checkbox"></label>`;
    const cb = row.querySelector("input");
    cb.checked = !!value;
    cb.onchange = () => stage(path, cb.checked);
    if (spec.showHint) row.insertAdjacentHTML("beforeend", `<div class="hint">${spec.hint}</div>`); // (the other switches' hints are not shown)
    return row;
  }
  row.innerHTML = `<label><span class="name">${spec.label}</span><span class="val"></span></label>`;
  const out = row.querySelector(".val");
  let input;
  if (spec.type === "range") {
    input = Object.assign(document.createElement("input"), { type: "range", min: spec.min, max: spec.max, step: spec.step, value });
    out.textContent = spec.fmt(value);
    const show = () => { out.textContent = spec.fmt(Number(input.value)); };
    scrollSafeSlider(input, show, () => stage(path, Number(input.value)));
  } else {
    input = document.createElement("select");
    for (const [v, text] of spec.options) input.add(new Option(text, v));
    input.value = String(value);
    input.onchange = () => stage(path, spec.numeric ? Number(input.value) : input.value);
  }
  row.appendChild(input);
  if (spec.hint) row.insertAdjacentHTML("beforeend", `<div class="hint">${spec.hint}</div>`);
  return row;
}

function zoomRow() {
  const zoom = document.createElement("div");
  zoom.className = "row";
  zoom.dataset.path = "framing.zoom";
  zoom.innerHTML = `<label><span class="name">Zoom</span></label><div class="seg" role="group"></div>`;
  for (const z of ZOOMS) {
    const b = document.createElement("button");
    b.textContent = `${z}×`;
    b.setAttribute("aria-pressed", String(effective("framing.zoom") === z));
    b.onclick = () => {
      stage("framing.zoom", z);
      for (const x of zoom.querySelectorAll("button")) x.setAttribute("aria-pressed", String(x === b));
    };
    zoom.querySelector(".seg").appendChild(b);
  }
  zoom.insertAdjacentHTML("beforeend", `<div class="hint">Applies to live view and photos. Moving the camera closer keeps more detail than zooming.</div>`);
  markRow(zoom, "framing.zoom");
  return zoom;
}

function renderControls() {
  // Don't rebuild while the user is dragging a slider in that section.
  const busy = (id) => document.activeElement && $(id).contains(document.activeElement) && document.activeElement.type === "range";
  renderProfileTitle();
  if (!busy("picture-rows")) {
    const pic = $("picture-rows");
    pic.innerHTML = "";
    pic.appendChild(profileEditor());
    pic.appendChild(exposureRow());
    for (const spec of EVERYDAY) pic.appendChild(controlRow(spec));
    if (CAM.autofocus) {
      for (const spec of FOCUS) if (!spec.show || spec.show()) pic.appendChild(controlRow(spec));
    }
  }
  if (!busy("advanced-rows")) {
    const adv = $("advanced-rows");
    adv.innerHTML = "";
    for (const spec of ADVANCED) adv.appendChild(controlRow(spec));
    const reset = document.createElement("button");
    reset.textContent = `Reset profile ${EDITING} to defaults`;
    reset.onclick = () => {
      // Puts the defaults in the draft; nothing changes until Save.
      stage(`profiles.${EDITING}`, structuredClone(D.profiles.default));
      renderControls();
      toast("Defaults are in the draft: review and save");
    };
    adv.appendChild(reset);
  }
  renderAdvancedSummary();
  renderSummaries();
  if (!busy("camera-rows")) {
    const cam = $("camera-rows");
    cam.innerHTML = "";
    cam.appendChild(zoomRow());
    for (const spec of CAMERA) if (!spec.show || spec.show()) cam.appendChild(controlRow(spec));
  }
  if (!$("hook-rows").contains(document.activeElement)) {
    const rows = $("hook-rows");
    rows.innerHTML = "";
    for (const spec of HOOK) rows.appendChild(controlRow(spec));
  }
  if (!$("days-rows").contains(document.activeElement)) {
    const days = $("days-rows");
    days.innerHTML = "";
    days.appendChild(dayStartRow());
    for (const spec of DAYS) days.appendChild(controlRow(spec));
  }
}

// Expert settings stay out of the way, but the ones changed from the default
// are named on the closed section, so nothing unusual hides there.
function renderAdvancedSummary() {
  const all = ADVANCED.filter((s) => s.path);
  const changed = all.filter((s) => !same(effective(`profiles.${EDITING}.${s.path}`), defaultOf(`profiles.${EDITING}.${s.path}`)));
  const open = !$("advanced-rows").hidden;
  $("more-toggle").firstChild.textContent = `${open ? "Fewer" : "More"} settings (${all.length}) `;
  $("advanced-changed").textContent = changed.length ? `· ${changed.map((s) => s.label.toLowerCase()).join(", ")} changed` : "";
}
$("more-toggle").onclick = () => {
  const open = $("advanced-rows").hidden;
  $("advanced-rows").hidden = !open;
  $("more-toggle").setAttribute("aria-expanded", String(open));
  renderAdvancedSummary();
};

// The profile page's title: its name, and when the schedule uses it.
function profileUses(name) {
  const uses = effective("periods").filter((p) => p.profile === name).map((p) => `${p.start}–${p.end}`);
  if (effective("defaultProfile") === name) uses.push("outside periods");
  return uses;
}
function renderProfileTitle() {
  $("prof-title").textContent = EDITING;
  const uses = profileUses(EDITING);
  $("prof-use").innerHTML = `${EDITING === ACTIVE ? '<span class="dot ok"></span>' : ""}${uses.length ? `in use ${uses.join(", ")}` : "not used"}`;
}

// Exposure: Auto, or Locked so every frame of the profile looks the same.
// Locking measures the light now, so only the profile in force can be locked;
// it's an action (like Take photo), saved at once. Unlocking another profile
// is an ordinary edit, saved with Save.
function exposureRow() {
  const path = `profiles.${EDITING}.lock`, lock = effective(path), active = EDITING === ACTIVE;
  const row = document.createElement("div");
  row.className = "row";
  row.dataset.path = `${path}.enabled`;
  row.innerHTML = `<label><span class="name">Exposure &amp; colour</span></label>
    <div class="seg" role="group"><button data-v="auto">Auto</button><button data-v="locked">Locked</button></div><div class="hint"></div>`;
  const [auto, locked] = row.querySelectorAll("button"), hint = row.querySelector(".hint");
  auto.setAttribute("aria-pressed", String(!lock.enabled));
  locked.setAttribute("aria-pressed", String(lock.enabled));
  const values = lock.enabled ? `${fmtShutter(lock.shutterUs)} · gain ${Number(lock.gain).toFixed(1)}` : "";
  if (active) {
    hint.innerHTML = lock.enabled ? `Locked at ${values} · <button class="link-btn" data-act="measure">Measure again</button>`
      : "Lock once the light and the camera are set: every frame then gets identical exposure and colour, so the timelapse doesn't flicker.";
    const call = async (method) => {
      auto.disabled = locked.disabled = true;
      hint.textContent = method === "POST" ? "Measuring the light…" : "Unlocking…";
      try {
        applyView(await req(method, "/api/lock", null, 60000));
        toast(method === "POST" ? "Locked: every frame now uses these exposure and colour values" : "Back to automatic exposure and colour");
      } catch (e) { toast(e.message, true); renderControls(); }
    };
    locked.onclick = () => { if (!lock.enabled) call("POST"); };
    auto.onclick = () => { if (lock.enabled) call("DELETE"); };
    row.querySelector("[data-act=measure]")?.addEventListener("click", () => call("POST"));
  } else {
    locked.disabled = !lock.enabled;
    hint.textContent = lock.enabled
      ? `Locked at ${values}. To measure again, lock it while it's in use.`
      : `Locking measures the light now, so it's possible while this profile is in use${profileUses(EDITING).length ? ` (${profileUses(EDITING).join(", ")})` : ""}.`;
    auto.onclick = () => { if (lock.enabled) { stage(`${path}.enabled`, false); renderControls(); } };
  }
  markRow(row, `${path}.enabled`);
  return row;
}

// One-line summaries on the Settings list.
function renderSummaries() {
  $("sum-profiles").textContent = Object.keys(effective("profiles")).join(" · ");
  const z = effective("framing.zoom"), flip = effective("framing.hflip") || effective("framing.vflip");
  const ts = effective("live.timestamp");
  $("sum-camera").textContent = [`zoom ${z}×`, flip && "flipped", `${effective("live.fps")} fps`, ts === "off" ? "no timestamp" : `timestamp ${ts.replace("-", " ")}`].filter(Boolean).join(" · ");
  $("sum-schedule").textContent = summarizePeriods(effective("periods"));
  const ds = effective("days.start") || "00:00";
  $("sum-days").textContent = `start ${ds === "00:00" ? "at midnight" : `at ${ds}`} · ${effective("days.scope") === "age" ? "Day number only" : "everything follows"}`;
}

// Change history: the last changes from any device, each with Undo.
on("status", (st) => {
  const list = st.changes || [], box = $("history");
  const last = list[0];
  $("sum-history").textContent = last ? `${list.length} recent · last ${hhmm(last.time)} by ${last.by.device}` : "no changes yet";
  box.innerHTML = list.length ? "" : `<div class="hint">No changes yet.</div>`;
  for (const ch of list) {
    const row = document.createElement("div");
    row.className = "hist";
    const when = dayKey(ch.time) === dayKey(Date.now() / 1000) ? hhmm(ch.time) : `${dayLabel(dayKey(ch.time))} ${hhmm(ch.time)}`;
    row.innerHTML = `<div class="t"><b></b><span></span></div><button>Undo</button>`;
    row.querySelector("b").textContent = describeChange(ch) || "focus box moved";
    row.querySelector("span").textContent = `${when} · ${ch.by.device}`;
    row.querySelector("button").onclick = () => undoChange(ch.id);
    box.appendChild(row);
  }
});

// Opening a profile from elsewhere (Timelapse's profile chips).
on("page", (page) => {
  let name = null;
  try { name = sessionStorage.getItem("tintype.edit-profile"); sessionStorage.removeItem("tintype.edit-profile"); } catch {}
  if (page === "profiles" && name && S?.profiles[name]) setEditing(name);
});
