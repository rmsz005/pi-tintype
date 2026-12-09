// Loads one thing at a time and, while busy, keeps only the newest request. No
// DOM (tools/latest.test.mjs tests it).
//
// The focus picture uses it: on a slow link a new reading can come before the
// last picture has loaded, and giving the <img> a new src then cancels that
// load. With a reading every round trip no picture would ever finish.
//
// load(item, done): starts loading item and calls done() once it is over
// (loaded or failed). Returns want(item), which loads item now or after the
// current load, replacing any item still waiting, and reset(), which forgets
// the current load and the waiting item.
export function latestLoader(load) {
  let busy = false, next = null, gen = 0;
  const start = (item) => {
    busy = true;
    const g = gen;
    let over = false;
    load(item, () => {
      if (over || g !== gen) return;
      over = true;
      busy = false;
      if (next !== null) { const n = next; next = null; start(n); }
    });
  };
  return {
    want(item) { if (busy) next = item; else start(item); },
    reset() { gen++; busy = false; next = null; },
  };
}
