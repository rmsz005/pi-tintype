// Settings › Before each photo: where the hook calls, how long
// before, its last answer, and which photos call it (the switches are
// settings, saved through Review & save; settings.js draws them). The URL
// and token are set on the Pi, not here.
import { $ } from "./dom.js";
import { hhmm } from "./format.js";
import { on } from "./bus.js";
import { S } from "./settings.js";

on("status", (st) => render(st.hook));
on("settings", () => render(lastHook));
let lastHook;

function render(h) {
  lastHook = h;
  $("hook-info").hidden = $("hook-rows").hidden = !h;
  if (!h) {
    $("hook-state").textContent = "Off: no URL is set.";
    $("sum-hook").textContent = "off";
    $("hook-how").innerHTML = "To call a URL before photos (say, to pause a fan that shakes the camera), set "
      + "<code>TINTYPE_HOOK_URL</code> (and <code>TINTYPE_HOOK_TOKEN</code>, <code>TINTYPE_HOOK_BODY</code>, "
      + "<code>TINTYPE_HOOK_LEAD</code> if needed) in tintype's environment on the Pi, then restart tintype.";
    return;
  }
  $("hook-how").textContent = "";
  const which = S ? ["timelapse", "manual", "focus"].filter((k) => S.hook?.[k]) : [];
  const names = { timelapse: "timelapse", manual: "Take photo", focus: "focus assist" };
  $("hook-state").textContent = which.length ? `Called before: ${which.map((k) => names[k]).join(", ")}.` : "Set up, but no photos call it.";
  $("sum-hook").textContent = which.length ? which.map((k) => names[k]).join(", ") : "not used";
  $("hook-where").textContent = h.where;
  $("hook-lead").textContent = `${h.lead} s`;
  $("hook-token").textContent = h.token ? "sent, never shown" : "none";
  const l = h.last;
  $("hook-last").textContent = !l.at ? "not yet"
    : `${hhmm(l.at)} (${l.for}) · ${l.error ? "no answer (it may still have acted)" : `HTTP ${l.status}${l.reason ? ` · ${l.reason}` : ""}`} in ${l.seconds.toFixed(1)} s`;
}
