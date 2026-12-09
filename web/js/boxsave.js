// Saves one thing at a time, newest wins, and tries again after a failure. No
// DOM (tools/boxsave.test.mjs tests it).
//
// The focus box uses it: on a weak link a box move can fail, and the page must
// say so instead of showing the box as if it were saved.
//
// save(item) returns a promise. onState(state) hears "saving", "saved",
// "retrying" (failed, another try is planned) and "failed" (no more tries
// until the next want). delays are the waits before each new try, in ms.
// later(fn, ms) plans fn and returns a function that cancels it.
// Returns want(item): saves item now, or after the save in progress, replacing
// any item still waiting or waiting to try again.
export function latestSaver(save, onState, { delays = [1000, 3000, 10000, 30000], later = defaultLater } = {}) {
  let busy = false, next = null, cancelRetry = null;
  const start = (item, tries) => {
    busy = true;
    onState(tries ? "retrying" : "saving");
    save(item).then(
      () => {
        busy = false;
        if (next !== null) return startNext();
        onState("saved");
      },
      () => {
        busy = false;
        if (next !== null) return startNext();
        if (tries >= delays.length) return onState("failed");
        onState("retrying");
        cancelRetry = later(() => { cancelRetry = null; start(item, tries + 1); }, delays[tries]);
      });
  };
  const startNext = () => { const n = next; next = null; start(n, 0); };
  return {
    want(item) {
      if (cancelRetry) { cancelRetry(); cancelRetry = null; }
      if (busy) next = item; else start(item, 0);
    },
  };
}

function defaultLater(fn, ms) {
  const t = setTimeout(fn, ms);
  return () => clearTimeout(t);
}
