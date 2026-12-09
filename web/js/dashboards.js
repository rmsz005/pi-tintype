// Open dashboards: the "N open" chip and its panel, listing every browser tab
// showing this page and letting you stop another tab's live view or focus
// assist (they keep the camera busy).
import { $, toast } from "./dom.js";
import { req, DASH_ID } from "./api.js";
import { on } from "./bus.js";

const ACTIVITY = { idle: "idle", live: "watching live", focus: "focus assist", "live+focus": "live + focus assist" };

on("status", (st) => render(st.dashboards || []));
on("stopped", () => toast("Live view and focus assist were stopped from another dashboard"));

function render(list) {
  const others = list.filter((d) => d.id !== DASH_ID);
  const n = list.length || 1;
  $("dash-chip").textContent = `${n} dashboard${n > 1 ? "s" : ""} open`;
  const using = list.filter((d) => d.activity && d.activity !== "idle").length;
  $("sum-dash").textContent = `${n} open · ${using ? `${using} using the camera` : "none using the camera"}`;
  $("dash-chip").title = list.map((d) => `${d.label}: ${ACTIVITY[d.activity] || d.activity}`).join("\n");
  if ($("dash-panel").hidden) return;
  const now = Date.now() / 1000;
  $("dash-list").innerHTML = "";
  for (const d of list) {
    const self = d.id === DASH_ID, busy = d.activity && d.activity !== "idle";
    const row = document.createElement("div");
    row.className = "dash-item";
    row.innerHTML = `<div class="who"><b></b><span></span></div><span class="tag${busy ? " busy" : ""}"></span>`;
    row.querySelector("b").textContent = d.label + (self ? " · this tab" : "");
    row.querySelector(".who span").textContent = `${d.ip} · seen ${Math.max(0, Math.round(now - d.lastSeen))} s ago`;
    row.querySelector(".tag").textContent = ACTIVITY[d.activity] || d.activity || "idle";
    if (!self && busy) {
      const b = document.createElement("button");
      b.textContent = "Stop";
      b.onclick = () => stop({ ids: [d.id] });
      row.appendChild(b);
    }
    $("dash-list").appendChild(row);
  }
  $("dash-close-others").disabled = !others.some((d) => d.activity && d.activity !== "idle");
}

async function stop(body) {
  try {
    const out = await req("POST", "/api/dashboards/stop", body);
    toast(out.stopped ? `Stopped ${out.stopped} dashboard${out.stopped > 1 ? "s" : ""}` : "Nothing to stop");
    render(out.dashboards);
  } catch (e) { toast(e.message, true); }
}

async function openPanel(open) {
  $("dash-panel").hidden = !open;
  $("dash-chip").setAttribute("aria-expanded", String(open));
  if (open) {
    try { render((await req("GET", "/api/dashboards")).dashboards); } catch {}
  }
}
$("dash-chip").onclick = () => openPanel($("dash-panel").hidden);
$("sys-dash").onclick = () => openPanel(true);
$("dash-close-panel").onclick = () => openPanel(false);
$("dash-close-others").onclick = () => stop({ allExcept: DASH_ID });
