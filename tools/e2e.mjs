// End-to-end check of the dashboard against the real Pi (make e2e). Only turns on and
// off its own live view and focus assist; changes no settings.
import { spawn } from "node:child_process";
import { mkdtempSync } from "node:fs";
import { chromePath as findChrome, chromeFlags, stopChrome, useToken } from "./chrome.mjs";
import { tmpdir } from "node:os";
import { join } from "node:path";
const url = process.argv[2];
const port = 9800 + Math.floor(Math.random() * 90);
const profile = mkdtempSync(join(tmpdir(), "tintype-e2e-"));
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const chromePath = findChrome();
const chrome = spawn(chromePath,
  ["--headless=new", ...chromeFlags(), "--password-store=basic", "--ignore-certificate-errors", `--remote-debugging-port=${port}`, `--user-data-dir=${profile}`, "--autoplay-policy=no-user-gesture-required", "about:blank"], { stdio: "ignore", detached: true });
let failures = 0;
const errors = [];
try {
  let target;
  for (let i = 0; i < 120 && !target; i++) { // up to 30 s: a cold CI runner starts Chrome slowly
    await sleep(250);
    target = await fetch(`http://127.0.0.1:${port}/json`).then((r) => r.json()).then((l) => l.find((t) => t.type === "page")).catch(() => null);
  }
  const ws = new WebSocket(target.webSocketDebuggerUrl);
  let id = 0; const pending = new Map();
  ws.onmessage = (m) => {
    const d = JSON.parse(m.data);
    if (d.method === "Runtime.exceptionThrown") errors.push(d.params.exceptionDetails.exception?.description || d.params.exceptionDetails.text);
    if (d.method === "Runtime.consoleAPICalled" && d.params.type === "error") errors.push(d.params.args.map((a) => a.value ?? a.description).join(" "));
    pending.get(d.id)?.(d.result);
  };
  await new Promise((r) => (ws.onopen = r));
  const send = (method, params = {}) => new Promise((r) => { pending.set(++id, r); ws.send(JSON.stringify({ id, method, params })); });
  const js = async (e) => (await send("Runtime.evaluate", { expression: e, returnByValue: true, awaitPromise: true })).result.value;
  const check = (name, ok, detail = "") => { console.log(`${ok ? "ok  " : "FAIL"} ${name} ${detail}`); if (!ok) failures++; };
  const waitFor = async (expr, ms) => { for (let t = 0; t < ms; t += 250) { if (await js(expr)) return true; await sleep(250); } return false; };

  await send("Runtime.enable");
  await useToken(url, send);
  await send("Page.navigate", { url });
  await sleep(4000);
  check("settings rendered", await js(`document.querySelectorAll("#picture-rows .row").length >= 3 && document.querySelectorAll("#advanced-rows .row").length >= 7 && document.querySelectorAll("#camera-rows .row").length >= 6`));
  check("camera label", await js(`document.getElementById("cam-label").textContent`) !== "no camera", await js(`document.getElementById("cam-label").textContent`));
  const shown = (await fetch(new URL("/api/photos", url)).then((r) => r.json())).photos.filter((p) => !p[4]).length;
  check("gallery tiles", await js(`document.querySelectorAll("#g-body .tile").length`) === shown, `${await js(`document.querySelectorAll("#g-body .tile").length`)} tiles, ${shown} on the Pi`);
  check("timelapse status", await waitFor(`document.getElementById("tl-status").textContent.includes("timelapse photos")`, 12000), await js(`document.getElementById("tl-status").textContent.slice(0, 60)`));
  // The schedule card shows the periods saved on the Pi.
  const saved = (await fetch(new URL("/api/settings", url)).then((r) => r.json())).settings;
  check("schedule", await waitFor(`document.querySelectorAll(".period").length === ${saved.periods.length} && document.querySelectorAll(".seg-period").length >= ${saved.periods.length}`, 5000),
    saved.periods.map((p) => `${p.start}-${p.end} ${p.profile}${p.photos ? " every " + p.intervalMin : " no photos"}`).join(", "));
  // Autoplay (setting): the Live tab starts live view by itself; stop it for the checks below.
  if (saved.live.autoplay) {
    check("autoplay starts live view", await waitFor(`!document.getElementById("live-badge").hidden`, 20000), await js(`document.getElementById("video-msg").textContent`));
    await js(`document.getElementById("btn-stop-live").click()`);
    await waitFor(`document.getElementById("video").hidden`, 3000);
  }
  check("poster shows last photo", await js(`!document.getElementById("poster").hidden && document.getElementById("poster").src.includes("/photos/thumbs/")`));
  check("header status", await waitFor(`document.getElementById("st-state").textContent !== "" && !document.getElementById("st-state").textContent.includes("not responding")`, 12000), await js(`document.getElementById("st-state").textContent`));

  // Lightbox opens and shows metadata.
  await js(`document.querySelector("#g-body .tile").click()`);
  check("lightbox", await waitFor(`!document.getElementById("lb").hidden && document.getElementById("lb-meta").textContent.includes("lux")`, 5000), await js(`document.getElementById("lb-title").textContent`));
  await js(`document.getElementById("lb-close").click()`);

  // Focus assist goes live.
  await js(`document.getElementById("btn-focus").click()`);
  check("focus assist live", await waitFor(`document.getElementById("focus-live-text").textContent.startsWith("LIVE")`, 15000), await js(`document.getElementById("focus-live-text").textContent`));
  check("focus score shown", await js(`document.getElementById("focus-val").textContent !== "–" || document.getElementById("focus-stable").textContent !== "–"`), await js(`document.getElementById("focus-stable").textContent`));
  await sleep(1500);
  const lim = await fetch(new URL("/api/focus", url)).then((r) => r.json()).then((r) => r.limits || {});
  check("focus box limits come from the server", lim.minW > 0 && lim.minH > 0 && lim.defW >= lim.minW && lim.defH >= lim.minH, JSON.stringify(lim));
  await js(`document.getElementById("btn-focus").click()`);
  check("focus assist off", await js(`document.getElementById("focus").hidden`));

  // Live video plays (red LIVE badge only when frames arrive).
  await js(`document.getElementById("btn-live").click()`);
  check("live video", await waitFor(`!document.getElementById("live-badge").hidden`, 20000), await js(`document.getElementById("video-msg").textContent`));
  await js(`document.getElementById("btn-stop-live").click()`);
  check("live off, poster back", await waitFor(`document.getElementById("video").hidden && !document.getElementById("poster").hidden`, 3000));
  // Timelapse player: the last 24 h, drawn from the photos' previews.
  await js(`document.getElementById("tl-play").click()`);
  check("player opens", await waitFor(`!document.getElementById("player").hidden && document.getElementById("pl-seek").max > 10`, 8000), await js(`document.getElementById("pl-strip-txt").textContent`));
  check("ranges are a row", await js(`[...document.querySelectorAll("#pl-seg [data-r]")].filter((b) => !b.hidden).length >= 4 && document.querySelector('#pl-seg [aria-checked="true"]') !== null`));
  check("player shows a picture", await waitFor(`document.getElementById("pl-video").flipbook.readyState >= 2`, 30000), await js(`document.getElementById("pl-msg").textContent`));
  {
    const lib = (await fetch(new URL("/api/photos", url)).then((r) => r.json())).photos;
    const shown = new Set(lib.filter((r) => !r[4]).map((r) => r[0]));
    const list = (await fetch(new URL(`/api/timelapse?from=${Math.floor(Date.now() / 1000) - 86400}`, url)).then((r) => r.json())).frames;
    const stray = list.filter(([n]) => !shown.has(n));
    check("the timelapse has no archived or deleted photo", list.length > 10 && stray.length === 0, `${list.length} frames, stray: ${stray.slice(0, 3).join(" ")}`);
  }
  // (The player starts playing on its own; first frame keeps it playing: pause first.)
  await js(`document.getElementById("pl-video").flipbook.pause(); (() => { const s = document.getElementById("pl-speed"); s.value = 30; s.dispatchEvent(new Event("input")); })(); document.getElementById("pl-first").click(); document.getElementById("pl-play").click()`);
  await sleep(1500);
  const at = Number(await js(`document.getElementById("pl-seek").value`));
  check("player plays", at >= 15 && at <= 60, `frame ${at} after 1.5 s at 30/s, ${await js(`document.getElementById("pl-time").textContent`)}`);
  check("player shows the previews", await js(`document.getElementById("pl-video").flipbook.videoWidth >= 1280`), await js(`document.getElementById("pl-video").flipbook.videoWidth`));
  await js(`document.body.dispatchEvent(new KeyboardEvent("keydown", { key: " ", bubbles: true }))`);
  await sleep(150); // a frame already on its way may still land
  const paused = await js(`document.getElementById("pl-seek").value`);
  await sleep(500);
  check("space pauses", paused === await js(`document.getElementById("pl-seek").value`));
  await js(`document.querySelector('nav [data-tab="photos"]').click()`);
  check("leaving the tab stops the player", await waitFor(`document.getElementById("player").hidden`, 3000));
  // Look picker, with the preview photos already on the Pi (not retaken here:
  // that takes 20 s of camera time). Changing look keeps the zone.
  const pv = (await fetch(new URL("/api/presets", url)).then((r) => r.json())).preview;
  const editing = await js(`(document.querySelector('a[href="/settings/profiles"]').click(), new Promise((r) => setTimeout(r, 500)).then(() => document.getElementById("prof-title").textContent))`);
  if (pv.taken && pv.profile === editing) {
    await js(`document.querySelector('.profile-row [data-act="presets"]').click()`);
    await sleep(2500);
    await js(`document.querySelector('#pr-zone [data-zone="focus"]').click()`);
    await sleep(300);
    const before = await js(`({ t: document.getElementById("pr-img-a").style.transform, src: document.getElementById("pr-img-a").dataset.full })`);
    await js(`document.getElementById("pr-next").click()`);
    await sleep(300);
    const after = await js(`({ t: document.getElementById("pr-img-a").style.transform, src: document.getElementById("pr-img-a").dataset.full, hud: document.getElementById("pr-hud").textContent })`);
    check("look picker: next look, same zone", after.src !== before.src && after.t === before.t && after.hud === "100%", `${before.src} -> ${after.src}, ${after.hud}`);
    await js(`document.getElementById("pr-compare").click()`);
    await sleep(300);
    check("look picker: compare shows two looks", await js(`!document.getElementById("pr-layer-b").hidden && document.getElementById("pr-img-a").dataset.full !== document.getElementById("pr-img-b").dataset.full`));
    await js(`document.getElementById("pr-grid-btn").click()`);
    await sleep(800);
    check("look picker: grid shows every look with its photo", await js(`[...document.querySelectorAll("#pr-grid .pr-card img")].filter((i) => i.complete && i.naturalWidth).length`) === 9);
    await js(`document.getElementById("pr-close").click()`);
  } else {
    console.log(`skip look picker: no preview photos for ${editing} on the Pi`);
  }
  // Addresses: the newest photo's link opens it in the viewer, after a fresh load.
  {
    const newest = (await fetch(new URL("/api/photos", url)).then((r) => r.json())).photos.find((r) => !r[4])[0];
    await send("Page.navigate", { url: new URL(`/photo/${newest}`, url).href });
    check("a photo's address opens it", await waitFor(`!document.getElementById("lb").hidden && document.getElementById("lb-img").src.includes("${newest}")`, 10000), newest);
  }
  check("no JavaScript errors", errors.length === 0, errors.join(" | "));
  ws.close();
} finally {
  await stopChrome(chrome, profile);
}
console.log(failures ? `${failures} FAILED` : "all end-to-end checks passed");
process.exit(failures ? 1 : 0);
