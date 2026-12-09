// The dashboard's addresses: clean paths, like a photo app's. Every screen
// has one (/live, /photos/2026-10-03, /photo/20261003-120000,
// /play/2026-10-03?at=20261003-142000, /settings/camera), so a reload, a
// bookmark or a link opens it again, and Back and Forward step through them.
// Changing screens goes through here; nav.js shows the screen for an address.
import { emit } from "./bus.js";
import { toast } from "./dom.js";

const here = () => location.pathname + location.search;

let pending = null; // a setURL waiting for things to settle

// Goes to path: a new history entry, or this one replaced.
export function go(path, { replace = false } = {}) {
  clearTimeout(pending);
  if (path !== here()) history[replace ? "replaceState" : "pushState"]({ app: true }, "", path);
  emit("navigate");
}

// The address of what's on screen now (the next photo, the player's
// position), without a history entry: Back still leaves the screen. Set once
// things settle (0.2 s): browsers limit address changes (Safari throws after
// 100 in 30 s), and holding an arrow key moves through 30 photos a second.
export function setURL(path) {
  clearTimeout(pending);
  pending = setTimeout(() => { if (path !== here()) history.replaceState(history.state, "", path); }, 200);
}

// Leaves a screen opened over another (photo viewer, player): Back, when it
// was opened from here; otherwise (opened from a link) to fallback.
export function leave(fallback) {
  clearTimeout(pending);
  if (history.state?.app) history.back();
  else go(fallback, { replace: true });
}

// Shares the address of what's on screen: the share sheet where there is one
// (phones, on HTTPS), else the link copied.
export async function shareLink(title) {
  const url = location.href;
  if (navigator.share && window.isSecureContext && matchMedia("(pointer: coarse)").matches) {
    try { await navigator.share({ title, url }); } catch {} // closed: nothing to do
    return;
  }
  try {
    await navigator.clipboard.writeText(url);
  } catch { // plain HTTP: the old way still copies text
    const t = Object.assign(document.createElement("textarea"), { value: url });
    document.body.appendChild(t);
    t.select();
    document.execCommand("copy");
    t.remove();
  }
  toast("Link copied");
}
