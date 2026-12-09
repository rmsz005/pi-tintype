// The Timelapse tab's health: a pill, the next photo, four check tiles (the
// exposure and focus tiles open their graph), a line of numbers, and the
// profiles in use. The schedule itself is schedule.js.
import { $, cssVar } from "./dom.js";
import { gb, hhmm, timeLeft } from "./format.js";
import { on } from "./bus.js";
import { S, ACTIVE, describeChange, undoChange, profileColor } from "./settings.js";
import { refreshStatus, lastTimelapse } from "./status.js";

let ST = null; // last /api/state

on("status", (st) => { ST = st; renderStatus(); });
on("settings", () => { renderStatus(); renderProfiles(); });
on("profiles", renderProfiles);
on("photos", () => renderStatus());
setInterval(() => { if (!document.hidden) renderStatus(); }, 20000); // the countdown
on("tab", (t) => { if (t === "timelapse") renderStatus(); }); // the graphs need the tab visible to size themselves

for (const [tile, box] of [["hc-exposure", "tl-exposure"], ["hc-focus", "tl-focus"]]) {
  $(tile).onclick = () => {
    const open = $(box).dataset.open !== "1";
    $(box).dataset.open = open ? "1" : "";
    $(tile).setAttribute("aria-expanded", String(open));
    renderStatus();
  };
}

const tile = (id, dot, text) => { $(id).innerHTML = `<i class="dot ${dot}"></i>${text}`; };

function renderStatus() {
  if (!ST || !S) return;
  const st = ST.schedule.state, ph = ST.photos, disk = ST.host.diskFree || 0;
  $("tl-pill").innerHTML = st.nextRun ? `<span class="dot ok"></span><b>Running</b>` : `<span class="dot"></span><b>No photos scheduled</b>`;
  $("tl-next").textContent = st.nextRun ? `next photo ${hhmm(st.nextRun)} · ${timeLeft(st.nextRun)}` : "";
  const n = ph.timelapseCount, avg = n ? ph.timelapseBytes / n : 1.3e6;
  // Photos a day: each period with photos on, one per interval from its start.
  const perDay = S.periods.reduce((sum, p) => {
    if (!p.photos) return sum;
    const [fh, fm] = p.start.split(":").map(Number), [th, tm] = p.end.split(":").map(Number);
    let mins = th * 60 + tm - (fh * 60 + fm);
    if (mins <= 0) mins += 24 * 60;
    return sum + Math.ceil(mins / p.intervalMin);
  }, 0);
  const bytesDay = perDay * avg, days = bytesDay ? Math.floor(disk / bytesDay) : Infinity;
  const failed = st.lastResult && !/^(saved|skipped)/.test(st.lastResult);
  const last = Math.max(lastTimelapse, st.lastRun || 0);
  tile("hc-last", failed ? "bad" : last ? "ok" : "", last ? hhmm(last) : "none yet");
  if (failed) $("hc-last").title = st.lastResult;
  tile("hc-storage", days < 3 ? "bad" : days < 14 ? "warn" : "ok", days === Infinity ? "–" : `${days} days`);
  $("tl-status").textContent = `${n} timelapse photos (${gb(ph.timelapseBytes)}) · ≈ ${perDay} photos, ${gb(bytesDay)} a day · SD card ${gb(disk)} free`;
  renderCopies(ST.copies);
  renderKeep(ST.keep, S.retention ? S.retention.keepDays : 0);
  renderExposureCheck(ST.exposureTrend);
  renderFocusTrend(ST.focusTrend);
}

// Copies in S3 storage: how many, what waits, the last error.
function renderCopies(c) {
  const el = $("tl-copies");
  el.hidden = !c;
  if (!c) return;
  const where = `${c.endpoint.replace(/^https?:\/\//, "")}/${c.bucket}/${c.camera}`;
  let text = `Copies in storage (${where}): ${c.copied}`;
  if (c.waiting) text += ` · ${c.waiting} waiting`;
  else if (c.lastCopy) text += ` · up to date, last ${hhmm(c.lastCopy)}`;
  el.textContent = text;
  if (c.lastError) {
    const warn = document.createElement("div");
    warn.className = "warn";
    warn.textContent = `⚠ Can't copy since ${hhmm(c.lastErrorAt)}: ${c.lastError}. Trying again at ${hhmm(c.retryAt)}; nothing is lost meanwhile.`;
    el.append(warn);
  }
}

// Keeping N days on the camera: the last run, or why it removed nothing.
function renderKeep(k, days) {
  const el = $("tl-copies");
  if (!k || !days) return;
  if (el.hidden) el.hidden = false, el.textContent = "";
  const line = document.createElement("div");
  let text = `Keeps ${days} days on the camera`;
  if (k.lastRun && !k.held) {
    text += ` · last run ${hhmm(k.lastRun)}: ${k.removed} removed`;
    if (k.kept) text += `, ${k.kept} kept (copy not verified yet)`;
  } else if (!k.lastRun) text += " · first run soon";
  line.textContent = text;
  if (k.held) {
    line.className = "warn";
    line.textContent += ` · nothing removed: ${k.held}`;
  }
  el.append(line);
}

// The profiles the schedule uses, the one in force marked.
function renderProfiles() {
  if (!S) return;
  const box = $("tl-profiles");
  box.innerHTML = "";
  for (const [name, p] of Object.entries(S.profiles)) {
    const a = Object.assign(document.createElement("a"), { className: "profile-chip", href: "/settings/profiles" });
    a.innerHTML = `<i class="swatch"></i><span></span>`;
    a.querySelector(".swatch").style.background = profileColor(name);
    a.querySelector("span").textContent = name + (p.lock.enabled ? " · locked" : "");
    if (name === ACTIVE) a.insertAdjacentHTML("beforeend", "<small>in use</small>");
    a.onclick = () => { sessionStorage.setItem("tintype.edit-profile", name); };
    box.appendChild(a);
  }
}

// A sparkline of recent values, with dashed limit lines.
function drawTrend(canvas, values, limits, warn) {
  const g = canvas.getContext("2d");
  const W = (canvas.width = canvas.clientWidth * devicePixelRatio), H = (canvas.height = canvas.clientHeight * devicePixelRatio);
  g.clearRect(0, 0, W, H);
  const lo = Math.min(...values, ...limits) * 0.95, hi = Math.max(...values, ...limits) * 1.05;
  const y = (x) => H - ((x - lo) / Math.max(hi - lo, 1e-6)) * H;
  g.strokeStyle = cssVar("--warn");
  g.setLineDash([3 * devicePixelRatio, 3 * devicePixelRatio]);
  for (const l of limits) { g.beginPath(); g.moveTo(0, y(l)); g.lineTo(W, y(l)); g.stroke(); }
  g.setLineDash([]);
  g.strokeStyle = cssVar(warn ? "--warn" : "--accent");
  g.lineWidth = 2 * devicePixelRatio;
  g.beginPath();
  values.forEach((v, i) => { const x = (i / Math.max(values.length - 1, 1)) * W; i ? g.lineTo(x, y(v)) : g.moveTo(x, y(v)); });
  g.stroke();
}

// Exposure check: brightness of the last timelapse photos. A jump (e.g. an
// exposure setting changed by accident) is flagged with its likely cause.
function renderExposureCheck(x) {
  const t = x?.trend, box = $("tl-exposure");
  const ready = t && t.values.length >= 2;
  $("hc-exposure").querySelector("b").innerHTML = !ready || !t.baseline ? `<i class="dot"></i>collecting`
    : t.changed ? `<i class="dot warn"></i>changed` : `<i class="dot ok"></i>OK`;
  box.hidden = !ready || (box.dataset.open !== "1" && !t.changed);
  if (box.hidden) return;
  const text = $("tl-exposure-text");
  if (t.changed) {
    const how = t.changePct > 0 ? `${t.changePct.toFixed(0)}% brighter` : `${(-t.changePct).toFixed(0)}% darker`;
    text.innerHTML = `<span class="warn">⚠ Exposure check: photos are ${how} than usual since ${hhmm(t.since)}.</span>`;
    const cause = document.createElement("div");
    cause.className = "cause";
    if (x.cause) {
      const c = x.cause;
      cause.append(`Likely cause: ${describeChange(c)} (${c.by.device}, ${hhmm(c.time)}).`);
      const b = document.createElement("button");
      b.textContent = "Undo";
      b.onclick = () => undoChange(c.id).then(refreshStatus);
      cause.append(b);
    } else {
      cause.append("No setting changed just before: the light probably did (or the camera moved).");
    }
    text.append(cause);
  } else {
    text.innerHTML = t.baseline
      ? `<span class="ok">Exposure check: OK.</span> Brightness of the last ${t.values.length} photos:`
      : `Exposure check: collecting data (${t.values.length} photos)…`;
  }
  drawTrend($("tl-exposure-graph"), t.values, t.baseline ? [t.baseline * 0.75, t.baseline * 1.25] : [], t.changed);
}

// Drift check: sharpness at the focus spot over the last timelapse photos.
function renderFocusTrend(t) {
  const box = $("tl-focus");
  const ready = t && t.values.length >= 2;
  $("hc-focus").querySelector("b").innerHTML = !ready || !t.baseline ? `<i class="dot"></i>collecting`
    : t.dropped ? `<i class="dot warn"></i>dropped` : `<i class="dot ok"></i>OK`;
  box.hidden = !ready || (box.dataset.open !== "1" && !t.dropped);
  if (box.hidden) return;
  if (t.dropped) {
    $("tl-focus-text").innerHTML = `<span class="warn">⚠ Focus check: sharpness dropped ${t.dropPct.toFixed(0)}% since ${hhmm(t.since)}.</span> The camera may have moved, or the focus changed. Check the framing and run Focus assist.`;
  } else {
    $("tl-focus-text").innerHTML = t.baseline
      ? `<span class="ok">Focus check: OK.</span> Sharpness at your focus spot, last ${t.values.length} photos:`
      : `Focus check: collecting data (${t.values.length} photos)…`;
  }
  drawTrend($("tl-focus-graph"), t.values, t.baseline ? [t.baseline * 0.7] : [], t.dropped);
}

// Schedule & health fold away under the player: the line under it
// and the status pill open them; remembered on this device.
{
  const setup = $("tl-setup"), btn = $("tl-setup-btn");
  const set = (open) => {
    setup.hidden = !open;
    btn.setAttribute("aria-expanded", String(open));
    try { localStorage.setItem("tintype.tl-setup", open ? "open" : "closed"); } catch {}
  };
  let open = false;
  try { open = localStorage.getItem("tintype.tl-setup") === "open"; } catch {}
  set(open);
  btn.onclick = () => set(setup.hidden);
  $("tl-pill").onclick = () => { set(true); setup.scrollIntoView({ behavior: "smooth", block: "start" }); };
  // Settings › Schedule leads here (/timelapse?schedule): the schedule unfolded, in view.
  on("route", ({ segs, query }) => {
    if (segs[0] !== "timelapse" || !query.has("schedule")) return;
    set(true);
    requestAnimationFrame(() => $("tl-schedule").scrollIntoView({ behavior: "smooth", block: "start" }));
  });
}
