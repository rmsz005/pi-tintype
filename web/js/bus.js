// A tiny event bus, so the parts of the page react to each other without
// importing each other. Events:
//   "settings"  the settings view from the server ({settings, defaults, camera, zoomLevels})
//   "status"    a /api/state reply
//   "photos"    the photo list changed (newest first)
//   "live"      live view turned on or off (boolean)
//   "focus"     focus assist turned on or off (boolean)
//   "stopped"   another dashboard stopped this one's live view and focus assist

const handlers = new Map();

export function on(event, fn) {
  if (!handlers.has(event)) handlers.set(event, []);
  handlers.get(event).push(fn);
}

export function emit(event, data) {
  for (const fn of handlers.get(event) || []) {
    try { fn(data); } catch (e) { console.error(`${event} handler:`, e); }
  }
}
