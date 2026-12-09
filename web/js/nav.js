// The four tabs: Live · Photos · Timelapse · Settings. Each screen
// has its own address (url.js): /live, /photos[/<day>], /timelapse[/<range>]
// (the player is in the tab, RFD 0007; /play/<range> from before leads there),
// /settings[/<page>], and the photo viewer over the others (/photo/<name>). Leaving Live
// stops live view and focus assist: they keep the camera busy and nobody is
// looking any more.
import { emit, on } from "./bus.js";
import { liveWanted, stopLive } from "./live.js";
import { focusOn, setFocus } from "./focus.js";
import { clearSelection } from "./gallery.js";
import { go } from "./url.js";

const TABS = ["live", "photos", "timelapse", "settings"];
const OVERLAYS = ["photo"]; // shown over the tab that was on screen (Photos when opened from a link)
const scrolls = {}; // each tab keeps its scroll position

// The tab on screen (read-only outside this module).
export let tab = null;

// Shows the screen for the address, then tells the rest of the page
// ("route": the path's parts and query), which opens or closes the viewer
// and the player and picks the day or filter.
function route() {
  const segs = location.pathname.split("/").filter(Boolean).map(decodeURIComponent);
  const [first = ""] = segs;
  if (first === "play") return go(`/timelapse/${segs.slice(1).map(encodeURIComponent).join("/")}${location.search}`, { replace: true });
  if (!TABS.includes(first) && !OVERLAYS.includes(first)) return go("/live", { replace: true });
  if (OVERLAYS.includes(first)) {
    show(tab || "photos");
  } else {
    show(first);
    const page = first === "settings" ? segs[1] || "" : "";
    document.body.dataset.page = page;
    for (const el of document.querySelectorAll("[data-page]")) el.hidden = el.dataset.page !== page && !(page === "" && el.dataset.page === "profiles" && wide());
    emit("page", page);
  }
  emit("route", { segs, query: new URLSearchParams(location.search) });
}
const wide = () => matchMedia("(min-width: 1100px)").matches; // Settings shows its list and a page side by side

function show(name) {
  if (name === tab) return;
  const prev = tab;
  if (prev) scrolls[prev] = window.scrollY;
  if (prev === "live") { if (focusOn) setFocus(false); if (liveWanted) stopLive(); }
  if (prev === "photos") clearSelection();
  tab = name;
  document.body.dataset.tab = name;
  for (const v of document.querySelectorAll("[data-view]")) v.hidden = v.dataset.view !== name;
  for (const a of document.querySelectorAll("nav [data-tab]")) a.setAttribute("aria-current", a.dataset.tab === name ? "page" : "false");
  window.scrollTo(0, scrolls[name] || 0);
  emit("tab", name);
}

// Links inside the dashboard change the screen without loading the page
// (files, the API and links that open elsewhere load as usual).
document.addEventListener("click", (e) => {
  const a = e.target.closest("a[href]");
  if (!a || e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
  if (a.target || a.hasAttribute("download") || a.origin !== location.origin) return;
  const first = a.pathname.split("/")[1];
  if (!TABS.includes(first) && !OVERLAYS.includes(first)) return;
  if (first === "photos" && /\.\w+$/.test(a.pathname)) return; // a photo file
  e.preventDefault();
  go(a.pathname + a.search);
});

on("navigate", route);
window.addEventListener("popstate", route);
matchMedia("(min-width: 1100px)").addEventListener("change", route);
route();

// ---- Keyboard shortcuts (desktop) ----
// 1-4 open the tabs; on Live: L live view, F focus assist, P take a photo,
// T theater mode;
// ? lists them. Ignored while typing, and while a viewer, player or dialog
// is open (they have their own keys).
const KEYS = [["1–4", "Live, Photos, Timelapse, Settings"], ["L", "start or stop live view"], ["F", "focus assist on or off"],
  ["P", "take a photo"], ["T", "theater mode (wide screens)"], ["?", "these shortcuts"], ["Esc", "close"]];
const overlayOpen = () => ["lb", "pl-days", "save-dlg", "period-sheet", "presets-sheet"].some((id) => !document.getElementById(id).hidden);
document.addEventListener("keydown", (e) => {
  if (e.metaKey || e.ctrlKey || e.altKey || e.target.matches?.("input, select, textarea") || overlayOpen()) return;
  const help = document.getElementById("keys-help");
  if (e.key === "?") { help.hidden = !help.hidden; e.preventDefault(); return; }
  if (e.key === "Escape" && !help.hidden) { help.hidden = true; return; }
  const n = "1234".indexOf(e.key);
  if (n >= 0) { go(`/${TABS[n]}`); e.preventDefault(); return; }
  if (tab !== "live") return;
  const click = (id) => { const b = document.getElementById(id); if (b && !b.hidden && !b.disabled) b.click(); };
  const k = e.key.toLowerCase();
  if (k === "l") click(liveWanted ? "btn-stop-live" : "btn-live");
  else if (k === "f") click("btn-focus");
  else if (k === "p") click("btn-shoot");
  else if (k === "t" && matchMedia("(min-width: 1100px)").matches) document.getElementById("btn-theater").click();
  else return;
  e.preventDefault();
});
{
  const help = document.getElementById("keys-help");
  help.querySelector("dl").innerHTML = KEYS.map(([k, what]) => `<dt><kbd>${k}</kbd></dt><dd>${what}</dd>`).join("");
  help.addEventListener("click", (e) => { if (e.target === help || e.target.closest("button")) help.hidden = true; });
  document.querySelector(".keys-btn").onclick = () => { help.hidden = false; };
}
