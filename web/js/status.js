// Status polling: one request in flight at most; the next is scheduled only
// after the previous finishes. Slower when idle, stops while the tab is
// hidden. Every reply is announced as a "status" event.
//
// "The Pi isn't answering" is only said after failures for FAIL_GRACE_MS: a
// single slow reply (phone Wi-Fi, the Pi's Wi-Fi power saving, a throttled
// background tab) is retried quickly instead of alarming, and a page that
// fails to render a reply is a page bug, not a Pi problem.
import { $ } from "./dom.js";
import { gb, hhmm, fmtShutter, timeLeft } from "./format.js";
import { req } from "./api.js";
import { on, emit } from "./bus.js";
import { S } from "./settings.js";

const POLL_IDLE_MS = 10000, POLL_LIVE_MS = 5000, RETRY_MS = 3000, POLL_MAX_MS = 30000, FAIL_GRACE_MS = 15000;
let pollTimer = null, polling = null, liveOn = false, failingSince = 0, failures = 0;

on("live", (v) => { liveOn = v; });

// Poll again after ms (0 = now).
export function refreshStatus(ms = 0) {
  clearTimeout(pollTimer);
  if (!document.hidden) pollTimer = setTimeout(pollStatus, ms);
}
// Back on screen: poll at once, dropping a request the browser froze meanwhile.
document.addEventListener("visibilitychange", () => {
  if (document.hidden) return clearTimeout(pollTimer);
  polling?.abort();
  polling = null;
  refreshStatus();
});
addEventListener("online", () => refreshStatus());

async function pollStatus() {
  if (polling) return;
  const mine = (polling = new AbortController());
  let delay = liveOn ? POLL_LIVE_MS : POLL_IDLE_MS, st = null;
  try {
    st = await req("GET", "/api/state", null, 8000, mine.signal);
    failingSince = 0; failures = 0;
  } catch {
    if (mine.signal.aborted) return; // replaced by a newer poll
    failures++;
    failingSince ||= Date.now();
    if (Date.now() - failingSince >= FAIL_GRACE_MS) showUnreachable();
    delay = Math.min(RETRY_MS * failures, POLL_MAX_MS);
  } finally {
    if (polling === mine) { polling = null; refreshStatus(delay); }
  }
  if (!st) return;
  try { renderHeader(st); } catch (e) { console.error("status:", e); }
  emit("status", st);
}

function showUnreachable() {
  $("st-dot").className = "dot bad"; $("st-state").textContent = "Pi not responding";
  $("status-line").innerHTML = `<i class="dot bad"></i>The Pi isn't answering`;
  $("status-sub").textContent = `no reply since ${new Date(failingSince).toTimeString().slice(0, 5)} · retrying`;
}

// The Live tab's health: a pill ("All good" unless something needs you), one
// status line with the next photo and the profile, and the Pi's numbers
// behind a tap.
// The newest timelapse photo (the timelapse's own "last run" resets when tintype restarts).
export let lastTimelapse = 0;
let lastState = null;
on("photos", (list) => {
  lastTimelapse = list.find((p) => p.source === "timelapse")?.taken || 0;
  if (lastState) renderHeader(lastState);
});
on("settings", () => { if (lastState) renderHeader(lastState); }); // "until 18:00" needs the periods
setInterval(() => { if (lastState && !document.hidden) renderHeader(lastState); }, 20000); // the countdown

function renderHeader(st) {
  lastState = st;
  const cam = st.camera, h = st.host, sch = st.schedule || {};
  // ocellus and tintype must speak the same protocol (e.g. after upgrading only one of them).
  const oc = st.versions?.ocellus;
  const mismatch = oc && cam.connected && (oc.protocol < (oc.min ?? oc.expected) || oc.protocol > oc.expected)
    ? `ocellus ${oc.version || "(old)"} speaks protocol ${oc.protocol}, tintype ${st.versions.tintype} expects ${oc.expected}: install matching versions`
    : "";
  const problem = [cam.error && `Camera: ${cam.error}`, mismatch].filter(Boolean).join(" · ");
  const drift = st.focusTrend?.dropped || st.exposureTrend?.trend?.changed;
  let dot = "ok", text = "All good";
  if (!cam.connected) { dot = "bad"; text = "Camera service down"; }
  else if (problem) { dot = "bad"; text = "Camera problem"; }
  else if (st.photos.capturing) { dot = "warn"; text = "Taking photo"; }
  else if (drift) { dot = "warn"; text = "Check timelapse"; }
  $("st-dot").className = "dot " + dot;
  $("st-state").textContent = text;
  $("st-state").parentElement.title = problem;
  $("cam-error").hidden = !problem;
  $("cam-error").textContent = problem;
  if (st.versions) $("versions").textContent = `tintype ${st.versions.tintype} · ocellus ${oc?.version || "unknown"}`;

  const ts = sch.state || {};
  $("status-line").innerHTML = ts.nextRun
    ? `<i class="dot ${dot}"></i>Timelapse on · next photo <b>${hhmm(ts.nextRun)}</b> <span class="muted">${timeLeft(ts.nextRun)}</span>`
    : `<i class="dot"></i>No interval photos scheduled`;
  // "night profile until 18:00 · last photo 16:50 · checks OK"
  const sub = [], period = S?.periods?.[sch.activePeriod];
  if (sch.activeProfile) sub.push(`${sch.activeProfile} profile${period ? ` until ${period.end}` : ""}`);
  const last = Math.max(lastTimelapse, ts.lastRun || 0);
  if (last) sub.push(`last photo ${hhmm(last)}`);
  if (drift) sub.push(st.focusTrend?.dropped ? "⚠ sharpness dropped" : "⚠ exposure changed");
  else if (st.focusTrend?.baseline || st.exposureTrend?.trend?.baseline) sub.push("checks OK");
  $("status-sub").textContent = sub.join(" · ");

  if (h.tempC != null) {
    $("st-temp").textContent = `${h.tempC.toFixed(1)} °C`;
    $("st-temp").style.color = h.tempC >= 75 ? "var(--bad)" : h.tempC >= 65 ? "var(--warn)" : "";
  }
  $("st-mem").textContent = h.memAvailMB != null ? `${h.memAvailMB} MB` : "–";
  $("st-disk").textContent = h.diskFree != null ? gb(h.diskFree) : "–";
  // Settings → Pi & system, and its line on the Settings list.
  $("sys-temp").textContent = $("st-temp").textContent;
  $("sys-temp").style.color = $("st-temp").style.color;
  $("sys-mem").textContent = $("st-mem").textContent;
  $("sys-disk").textContent = $("st-disk").textContent;
  $("sys-photos").textContent = `${st.photos.count} (${gb(st.photos.bytes)}) · ${st.photos.archived} archived`;
  $("sys-camera").textContent = cam.connected ? `${cam.label || cam.model || "?"}${cam.error ? ` · ${cam.error}` : ""}` : "camera service down";
  $("sum-system").textContent = [h.tempC != null && `${h.tempC.toFixed(0)} °C`, h.diskFree != null && `${gb(h.diskFree)} free`,
    st.versions && `tintype ${st.versions.tintype}`].filter(Boolean).join(" · ");
  renderHud(cam, sch.activeProfile);
}

// On the video: the profile in use and, while the camera runs, its exposure.
function renderHud(cam, profile) {
  const parts = profile ? [profile] : [];
  if (cam.running && Number(cam.exposure) > 0) parts.push(fmtShutter(Number(cam.exposure)), `gain ${Number(cam.gain).toFixed(1)}`);
  $("hud-cam").hidden = !parts.length;
  $("hud-cam").textContent = parts.join(" · ");
}

$("status-toggle").onclick = () => {
  const open = $("status-more").hidden;
  $("status-more").hidden = !open;
  $("status-toggle").setAttribute("aria-expanded", String(open));
  try { localStorage.setItem("tintype.status-open", open ? "1" : ""); } catch {}
};
try { if (localStorage.getItem("tintype.status-open")) $("status-toggle").click(); } catch {}
