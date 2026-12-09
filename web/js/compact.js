// The Compact view of the gallery: a few photos a day. A pure function, no DOM
// (tools/compact.test.mjs tests it).
//
// Each label the camera gave (the photo's profile: "default", "night"...) gets an
// equal share of the 6, spread evenly over that label's photos in time; a day
// with one label gets all 6 from it. The label comes from the photo's metadata,
// not from the clock. A label with fewer photos than its share gives all it has.
export const FEW = 6;

// items: one day's photos, in time order (either way); label(p) names the
// camera label. Returns the picked photos, in the same order.
export function few(items, label = (p) => p.profile || "", max = FEW) {
  const groups = new Map();
  for (const p of items) {
    const k = label(p);
    if (!groups.has(k)) groups.set(k, []);
    groups.get(k).push(p);
  }
  if (!groups.size) return [];
  const per = Math.max(1, Math.floor(max / groups.size)), pick = new Set();
  for (const g of groups.values()) {
    const m = Math.min(per, g.length);
    for (let k = 0; k < m; k++) pick.add(g[Math.floor(((k + 0.5) * g.length) / m)]);
  }
  return items.filter((p) => pick.has(p));
}
