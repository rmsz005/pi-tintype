// Fresh data in an old tab: a tab that comes back after a while (switched
// back to, phone unlocked, or restored from the browser's back/forward cache)
// reloads its settings and photos by itself; the status poll restarts on its
// own (status.js). If tintype was updated meanwhile, the page reloads to run
// the new version, unless that would lose something (unsaved edits, an open
// dialog or picker): then it offers the reload instead.
import { $, toast } from "./dom.js";
import { on } from "./bus.js";
import { loadSettings, draftPaths } from "./settings.js";
import { loadPhotos } from "./gallery.js";
import { refreshStatus } from "./status.js";

const STALE_MS = 20 * 1000; // hidden longer than this: refresh on return
let hiddenAt = 0, version = null, offered = false;

function refresh() {
  loadSettings();
  loadPhotos().catch(() => {});
  refreshStatus();
}

document.addEventListener("visibilitychange", () => {
  if (document.hidden) { hiddenAt = Date.now(); return; }
  if (hiddenAt && Date.now() - hiddenAt > STALE_MS) refresh();
  hiddenAt = 0;
});
// Restored from the back/forward cache: the page didn't load again.
addEventListener("pageshow", (e) => { if (e.persisted) refresh(); });
addEventListener("online", refresh);

// A new tintype on the Pi: this page's code is old.
const busy = () => draftPaths().length > 0 ||
  ["lb", "player", "save-dlg", "period-sheet", "presets-sheet", "keys-help", "sel-confirm"].some((id) => !$(id).hidden);

on("status", (st) => {
  const v = st.versions?.tintype;
  if (!v) return;
  if (version === null) { version = v; return; }
  if (v === version) return;
  if (!busy()) { location.reload(); return; }
  if (!offered) {
    offered = true;
    toast(`tintype was updated to ${v}`, false, { label: "Reload", run: () => location.reload() });
  }
});
