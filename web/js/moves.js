// Move markers as the player holds them: "the scene was moved
// here" on a photo (a pot, the camera, a plant), found by the Pi's detector
// or added by hand, and named. Edits apply at once and are sent after: when
// the Pi refuses one, the photo goes back to how it was. Kept apart from the
// player, which draws them (the strip, its snap marks, the control).
import { req } from "./api.js";

// The longest name a marker may have (the Pi's limit).
export const MAX_LABEL = 40;
// What the strip's tip and tooltips say: "Move: pot", or "Move" unnamed.
export const moveText = (m) => (m.label ? `Move: ${m.label}` : "Move");

// onChange(): the markers changed (draw them again); onError(text): an edit failed.
export function createMoves({ onChange, onError }) {
  let marks = new Map();   // photo name -> { name, taken, by: "detected"|"hand", score?, label? }
  let removed = new Map(); // the detected markers the owner removed (they can be brought back)
  let known = false;       // false: the Pi predates markers (a dashboard can be cached across versions)
  let queue = Promise.resolve(); // edits go one after the other

  // The marker with its edit applied to the photo, as the Pi will answer it.
  const settle = (name, taken, st) => {
    marks.delete(name);
    removed.delete(name);
    if (st.marker) marks.set(name, { name, taken, by: st.by, score: st.score, label: st.label });
    else if (st.detected && st.edit === "remove") removed.set(name, { name, taken, by: "detected", score: st.score });
  };

  // Changes a photo's marker now, sends body, and puts the photo back if the Pi says no.
  function edit(name, taken, apply, body) {
    const before = { m: marks.get(name), r: removed.get(name) };
    apply();
    onChange();
    queue = queue.then(async () => {
      try {
        settle(name, taken, await req("PATCH", `/api/moves/${name}`, body));
      } catch (e) {
        for (const [map, v] of [[marks, before.m], [removed, before.r]]) v ? map.set(name, v) : map.delete(name);
        onError(e.message);
      }
      onChange();
    });
    return queue;
  }

  return {
    // Whether markers can be shown and edited at all.
    known: () => known,
    // The markers of the whole timelapse, oldest first.
    list: () => [...marks.values()].sort((a, b) => a.taken - b.taken),
    // The photo's marker, or null.
    at: (name) => marks.get(name) || null,
    // A detected marker the owner removed from this photo, or null.
    gone: (name) => removed.get(name) || null,
    // list: the "moves" of /api/timelapse (undefined from an older Pi); gone: the "removed" of /api/moves.
    load(list, gone) {
      known = Array.isArray(list);
      marks = new Map((known ? list : []).map((m) => [m.name, m]));
      removed = new Map((gone || []).map((m) => [m.name, m]));
      onChange();
    },
    add: (name, taken) => edit(name, taken, () => {
      const was = removed.get(name);
      removed.delete(name);
      marks.set(name, { name, taken, by: "hand", score: was?.score });
    }, { edit: "add" }),
    // A marker only the owner made just goes ("reset"); one detection also
    // found is removed, so detection doesn't bring it back.
    remove(name, taken) {
      const m = marks.get(name);
      return edit(name, taken, () => {
        marks.delete(name);
        if (m?.score) removed.set(name, { name, taken, by: "detected", score: m.score });
      }, { edit: m && m.by === "hand" && !m.score ? "reset" : "remove" });
    },
    // Back to what detection says (a removed detected marker returns).
    reset: (name, taken) => edit(name, taken, () => {
      const was = removed.get(name), m = marks.get(name);
      removed.delete(name);
      if (was) marks.set(name, { ...was, by: "detected" });
      else if (m && m.score) marks.set(name, { name, taken, by: "detected", score: m.score });
      else marks.delete(name);
    }, { edit: "reset" }),
    // Names the photo's marker ("" takes the name off).
    name: (name, taken, label) => edit(name, taken, () => {
      const m = marks.get(name);
      if (m) marks.set(name, { ...m, label: label || undefined });
    }, { label }),
  };
}
