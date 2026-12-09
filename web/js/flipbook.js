// A flipbook: plays a list of pictures (the timelapse photos'
// previews) on a canvas, like a video, so the Pi makes no video at all.
// It looks enough like a <video> for the player: currentTime, paused,
// ended, playbackRate, play(), pause(), videoWidth/videoHeight, style,
// requestVideoFrameCallback, and the events play, pause, ended, seeked,
// waiting, playing, loadedmetadata and loadeddata.
//
// Pictures load a little ahead of the playhead (a few at a time) and only
// a bounded window of them is kept, so hours of photos play in constant
// memory. Playing faster than they arrive skips pictures rather than
// stalling (from 20 a second); slower, it waits for each one.
const PARALLEL = 6;

export function createFlipbook(canvas, { overlay } = {}) {
  const ctx = canvas.getContext("2d");
  const fb = new EventTarget();
  // Events come after the call that caused them, as a video's do.
  const emit = (type) => queueMicrotask(() => fb.dispatchEvent(new Event(type)));
  let urls = [], fps = 10, t = 0, rate = 1, paused = true, ended = false;
  let shown = -1, want = -1, waiting = false, sized = false, last = 0, raf = 0;
  // Pictures by address, so a new list sharing pictures with the last one
  // (new photos at the end of a rolling stretch) keeps those decoded.
  let cache = new Map(), inflight = 0, gen = 0, callbacks = [];
  let peekGen = 0, peekFloor = 0; // peeks (fb.peek) up to peekFloor are over: the playhead's picture is back
  const ent = (i) => (i >= 0 && i < urls.length ? cache.get(urls[i]) : undefined);

  const count = () => urls.length;
  const at = () => Math.min(Math.max(Math.floor(t * fps + 1e-6), 0), Math.max(count() - 1, 0));
  const perSecond = () => fps * rate; // pictures a second while playing

  // ---- Loading ----
  function load(i) {
    if (i < 0 || i >= count() || cache.has(urls[i]) || inflight >= PARALLEL) return;
    const url = urls[i];
    const img = new Image(), e = { img, ready: false, failed: false, gen };
    cache.set(url, e);
    inflight++;
    img.decoding = "async";
    img.crossOrigin = "anonymous"; // from the storage bucket too (readable for Save)
    img.src = url;
    img.decode().catch(() => {
      // From the storage bucket and it didn't answer: from the Pi instead
      // (unless it was let go meanwhile).
      if (e.gen !== gen || !url.includes("via=store")) throw new Error("not loaded");
      img.src = url.replace(/[?&]via=store/, "");
      return img.decode();
    }).then(() => { e.ready = true; }, () => { e.failed = true; }).finally(() => {
      if (e.gen !== gen) return; // released meanwhile
      inflight--;
      arrived(url, e);
      pump();
    });
  }
  // The window: from the picture on screen to a second or two ahead while
  // playing (a few either side when paused); everything else is let go.
  function pump() {
    const i = want >= 0 ? want : at();
    const ahead = paused ? 3 : Math.min(Math.max(Math.ceil(perSecond() * 1.5), 6), 40);
    const keep = new Set(urls.slice(Math.max(0, i - 6), i + ahead + 7));
    for (const [k, e] of cache) {
      if (!keep.has(k)) {
        if (!e.ready && !e.failed) { e.gen = -1; inflight--; e.img.src = ""; } // stop downloading it
        cache.delete(k);
      }
    }
    load(i);
    for (let k = i + 1; k <= i + ahead && inflight < PARALLEL; k++) load(k);
    if (paused) for (let k = i - 1; k >= i - 2; k--) load(k);
  }
  function arrived(url, e) {
    if (e.ready && !sized) {
      sized = true;
      canvas.width = e.img.naturalWidth;
      canvas.height = e.img.naturalHeight;
      emit("loadedmetadata");
      emit("loadeddata");
    }
    if (want >= 0 && urls[want] === url) { // a seek waiting for this picture
      const i = want;
      want = -1;
      draw(i, e);
      emit("seeked");
    }
  }

  // ---- Drawing ----
  function draw(i, e = ent(i)) {
    peekFloor = peekGen; // the playhead's picture wins over peeks still loading
    if (!e?.ready) {
      if (e?.failed) { ctx.fillStyle = "#000"; ctx.fillRect(0, 0, canvas.width, canvas.height); shown = i; }
      return;
    }
    ctx.drawImage(e.img, 0, 0, canvas.width, canvas.height);
    if (overlay) overlay(ctx, i, canvas.width, canvas.height);
    shown = i;
    const cbs = callbacks;
    callbacks = [];
    for (const cb of cbs) cb(performance.now(), {});
  }

  function tick(now) {
    raf = 0;
    if (paused) return;
    const dt = Math.min((now - last) / 1000, 0.25);
    last = now;
    const before = t;
    t += dt * rate;
    if (t * fps >= count()) { // the end
      t = count() / fps;
      draw(count() - 1);
      paused = true;
      ended = true;
      emit("pause");
      emit("ended");
      return;
    }
    const i = at();
    // Draw the newest picture that's in (between the one on screen and the
    // one due). Too far behind: wait for it instead of skipping more.
    let j = i;
    while (j > shown && !(ent(j)?.ready || ent(j)?.failed)) j--;
    const behind = i - Math.max(j, shown), lag = Math.max(1, Math.floor(perSecond() / 10));
    if (behind >= lag && !(ent(i)?.ready || ent(i)?.failed)) {
      t = before; // hold the clock
      if (!waiting) { waiting = true; emit("waiting"); }
    } else if (waiting) { waiting = false; emit("playing"); }
    if (j > shown) draw(j);
    pump();
    raf = requestAnimationFrame(tick);
  }

  // ---- The video-like interface ----
  Object.defineProperties(fb, {
    currentTime: {
      get: () => t,
      set: (v) => {
        t = Math.min(Math.max(Number(v) || 0, 0), Math.max(count() / fps - 1e-3, 0));
        ended = false;
        const i = at(), e = ent(i);
        if (e?.ready || e?.failed) { want = -1; draw(i, e); emit("seeked"); }
        else want = i;
        pump();
      },
    },
    duration: { get: () => count() / fps },
    paused: { get: () => paused },
    ended: { get: () => ended },
    playbackRate: { get: () => rate, set: (v) => { rate = v; } },
    videoWidth: { get: () => (sized ? canvas.width : 0) },
    videoHeight: { get: () => (sized ? canvas.height : 0) },
    style: { get: () => canvas.style },
    readyState: { get: () => (sized && shown >= 0 ? 2 : 0) }, // as a video's: 2 = a picture on screen
    pictures: { get: () => cache.size }, // held now (for tests)
  });
  fb.play = () => {
    if (!count()) return Promise.resolve();
    if (paused) {
      if (ended || at() >= count() - 1) t = 0;
      paused = false;
      ended = false;
      last = performance.now();
      emit("play");
      emit("playing");
      if (!raf) raf = requestAnimationFrame(tick);
      pump();
    }
    return Promise.resolve();
  };
  fb.pause = () => {
    if (paused) return;
    paused = true;
    waiting = false;
    emit("pause");
  };
  fb.requestVideoFrameCallback = (cb) => { callbacks.push(cb); };
  // A new list of pictures (fps: of the list's timeline). The picture on
  // screen stays until the new one is drawn; pictures the new list shares
  // with the old one stay decoded (the rest go at the next load).
  fb.setFrames = (list, rateOfList) => {
    if (!list.length) fb.release(); // nothing to show: let everything go
    urls = list;
    shown = -1;
    want = -1;
    fps = rateOfList;
    t = 0;
    ended = false;
  };
  // Lets go of every picture (a hidden tab); they load again when needed.
  fb.release = () => {
    gen++;
    for (const e of cache.values()) if (!e.ready && !e.failed) e.img.src = "";
    cache = new Map();
    inflight = 0;
    shown = -1;
  };
  // Draws the picture on screen again (e.g. the overlay changed), or, after
  // a peek, the playhead's picture.
  fb.redraw = () => { if (shown >= 0) draw(shown); else peekFloor = peekGen; };
  // Shows any picture (one not in the list: where a handle of the stretch
  // is being dragged) without moving the playhead, at once: urls from the
  // quickest to the sharpest (a thumbnail, then the preview), each drawn as
  // it arrives unless a later peek's is already on screen. Loads aren't
  // stopped, so a fast drag still shows pictures along the way; after(ctx,
  // w, h) draws over it. The last few stay decoded.
  let peekShown = [0, -1]; // [gen, quality] of the peek on screen
  const peeked = new Map();
  const peekImage = (url) => {
    let img = peeked.get(url);
    if (img) { peeked.delete(url); peeked.set(url, img); return img; } // the newest again
    img = new Image();
    img.decoding = "async";
    img.crossOrigin = "anonymous";
    img.src = url;
    img.done = img.decode().catch(() => { img.failed = true; });
    peeked.set(url, img);
    for (const k of peeked.keys()) { if (peeked.size <= 40) break; peeked.delete(k); }
    return img;
  };
  fb.peek = (urls, after) => {
    const g = ++peekGen;
    urls.forEach((url, q) => {
      const img = peekImage(url);
      img.done.then(() => {
        if (img.failed || g <= peekFloor || g < peekShown[0] || (g === peekShown[0] && q <= peekShown[1])) return;
        peekShown = [g, q];
        if (!sized) { sized = true; canvas.width = img.naturalWidth; canvas.height = img.naturalHeight; }
        ctx.drawImage(img, 0, 0, canvas.width, canvas.height);
        if (after) after(ctx, canvas.width, canvas.height);
      });
    });
  };
  canvas.flipbook = fb; // for tests
  return fb;
}
