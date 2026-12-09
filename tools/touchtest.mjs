// Emulated-touch test of the settings sliders against a LOCAL tintype.
// Run with `make ui-test` (never against the real camera: it changes settings).
import { spawn } from "node:child_process";
import { mkdtempSync } from "node:fs";
import { chromePath as findChrome, chromeFlags, stopChrome, useToken } from "./chrome.mjs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const url = process.argv[2];
const port = 9900 + Math.floor(Math.random() * 90);
const profile = mkdtempSync(join(tmpdir(), "tintype-touch-"));
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const chromePath = findChrome();
const chrome = spawn(chromePath,
  ["--headless=new", ...chromeFlags(), "--password-store=basic", `--remote-debugging-port=${port}`, `--user-data-dir=${profile}`, "about:blank"], { stdio: "ignore", detached: true });
let failures = 0;
try {
  let target;
  for (let i = 0; i < 120 && !target; i++) { // up to 30 s: a cold CI runner starts Chrome slowly
    await sleep(250);
    target = await fetch(`http://127.0.0.1:${port}/json`).then((r) => r.json()).then((l) => l.find((t) => t.type === "page")).catch(() => null);
  }
  const ws = new WebSocket(target.webSocketDebuggerUrl);
  let id = 0;
  const pending = new Map();
  ws.onmessage = (m) => { const d = JSON.parse(m.data); pending.get(d.id)?.(d.result); };
  await new Promise((r) => (ws.onopen = r));
  const send = (method, params = {}) => new Promise((r) => { pending.set(++id, r); ws.send(JSON.stringify({ id, method, params })); });
  const evalJS = async (expression) => (await send("Runtime.evaluate", { expression, returnByValue: true, awaitPromise: true })).result.value;

  await useToken(url, send);
  await send("Emulation.setDeviceMetricsOverride", { width: 412, height: 900, deviceScaleFactor: 2, mobile: true });
  await send("Emulation.setTouchEmulationEnabled", { enabled: true, maxTouchPoints: 5 });
  await send("Page.navigate", { url });
  await sleep(3000);

  const sliderRect = (label) => evalJS(`(() => {
    const row = [...document.querySelectorAll(".row")].find((r) => r.querySelector(".name")?.textContent === ${JSON.stringify(label)});
    const det = row.closest("details"); if (det) det.open = true;
    const i = row.querySelector("input[type=range]");
    i.scrollIntoView({ block: "center" });
    const b = i.getBoundingClientRect();
    return { x: b.left, y: b.top + b.height / 2, w: b.width, value: i.value, frac: (i.value - i.min) / (i.max - i.min) };
  })()`);
  const serverValue = (path) => fetch(new URL("/api/settings", url)).then((r) => r.json()).then((v) => path.split(".").reduce((o, k) => o[k], v.settings));
  const touch = async (points) => {
    await send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [points[0]] });
    for (const p of points.slice(1)) { await send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: [p] }); await sleep(16); }
    await send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
    await sleep(300);
  };
  const check = (name, cond, detail) => { console.log(`${cond ? "ok  " : "FAIL"} ${name} ${detail}`); if (!cond) failures++; };

  const isUnsaved = (label) => evalJS(`[...document.querySelectorAll(".row")].find((r) => r.querySelector(".name")?.textContent === ${JSON.stringify(label)})?.classList.contains("unsaved")`);
  const saveEnabled = () => evalJS(`!document.getElementById("save-btn").disabled`);

  // The tabs: open one by its address, as a tap on a link does.
  const openTab = async (name) => { await evalJS(`document.querySelector('a[href="/${name.split("/")[0]}"]').click()`); if (name.includes("/")) await evalJS(`history.pushState({ app: true }, "", "/${name}"); dispatchEvent(new PopStateEvent("popstate"))`); await sleep(300); };
  const path = () => evalJS(`location.pathname + location.search`);
  check("opens on Live", (await evalJS(`document.body.dataset.tab`)) === "live" && (await evalJS(`document.querySelector('[data-view="settings"]').hidden`)));
  const key = (k) => evalJS(`document.body.dispatchEvent(new KeyboardEvent("keydown", { key: ${JSON.stringify(k)}, bubbles: true }))`);
  await key("3"); await sleep(200);
  check("key 3 opens Timelapse", (await evalJS(`document.body.dataset.tab`)) === "timelapse");
  await key("?");
  check("? lists the shortcuts", !(await evalJS(`document.getElementById("keys-help").hidden`)));
  await key("Escape"); await key("1"); await sleep(200);
  check("Esc closes them, 1 opens Live", (await evalJS(`document.getElementById("keys-help").hidden && document.body.dataset.tab === "live"`)));
  // Live framing: Frame, draw a box, the picture zooms to it; kept after a
  // reload; a double tap shows the whole picture again.
  await evalJS(`document.getElementById("btn-live").click()`);
  await sleep(300);
  await evalJS(`document.getElementById("btn-frame").click()`);
  let vw = await evalJS(`(() => { const r = document.querySelector(".video-wrap").getBoundingClientRect(); return { x: r.left, y: r.top, w: r.width, h: r.height }; })()`);
  await touch(Array.from({ length: 8 }, (_, k) => ({ x: vw.x + vw.w * (0.4 + k * 0.03), y: vw.y + vw.h * (0.5 + k * 0.04) })));
  const scaleOf = () => evalJS(`(() => { const m = getComputedStyle(document.getElementById("video")).transform; return m === "none" ? 1 : new DOMMatrix(m).a; })()`);
  check("framing zooms the live picture to the box", (await scaleOf()) > 1.5 && !(await evalJS(`document.getElementById("frame-chip").hidden`)),
    `scale ${(await scaleOf()).toFixed(2)}, chip ${await evalJS(`document.getElementById("frame-chip").textContent`)}`);
  await send("Page.reload"); await sleep(2500);
  await evalJS(`document.getElementById("btn-live").click()`);
  await sleep(300);
  check("the framing is kept on this device", (await scaleOf()) > 1.5);
  vw = await evalJS(`(() => { const r = document.querySelector(".video-wrap").getBoundingClientRect(); return { x: r.left + r.width / 2, y: r.top + r.height / 2 }; })()`);
  for (let i = 0; i < 2; i++) { // a double tap: two quick taps
    await send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [vw] });
    await send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
    await sleep(120);
  }
  await sleep(200);
  check("a double tap shows the whole picture", (await scaleOf()) === 1);
  // Live quality: the chip's menu saves at once, with Undo in the notice.
  check("quality chip shows the live size", (await evalJS(`document.getElementById("btn-quality").textContent`)) === "960p");
  await evalJS(`document.getElementById("btn-quality").click()`);
  check("quality menu opens, current size ticked", await evalJS(`!document.getElementById("q-menu").hidden &&
    document.querySelector('#q-menu [data-res="standard"]').getAttribute("aria-checked") === "true"`));
  await evalJS(`document.querySelector('#q-menu [data-res="high"]').click()`);
  await sleep(600);
  const liveRes = () => fetch(new URL("/api/settings", url)).then((r) => r.json()).then((v) => v.settings.live.resolution);
  check("picking High saves it at once", (await liveRes()) === "high" && (await evalJS(`document.getElementById("btn-quality").textContent`)) === "1088p" &&
    (await evalJS(`document.getElementById("q-menu").hidden && document.querySelector(".savebar.dirty") === null`)),
    await evalJS(`document.getElementById("toast").textContent`));
  await evalJS(`document.querySelector("#toast button").click()`);
  await sleep(600);
  check("Undo puts Standard back", (await liveRes()) === "standard" && (await evalJS(`document.getElementById("btn-quality").textContent`)) === "960p");
  await evalJS(`document.getElementById("btn-stop-live").click()`);
  // Autoplay: with the setting on, opening Live starts live view; Stop sticks
  // until the tab is opened again.
  check("the logo leads to Live", await evalJS(`document.querySelector(".tabs .brand").getAttribute("href") === "/live"`));
  await fetch(new URL("/api/settings", url), { method: "PATCH", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ live: { autoplay: true } }) });
  await openTab("photos"); await evalJS(`location.reload()`); await sleep(2500);
  await openTab("live"); await sleep(400);
  const liveOn = () => evalJS(`!document.getElementById("btn-stop-live").hidden`);
  check("autoplay starts live view on the Live tab", await liveOn());
  await evalJS(`document.getElementById("btn-stop-live").click()`); await sleep(400);
  check("Stop sticks", !(await liveOn()));
  await openTab("photos"); await openTab("live"); await sleep(300);
  check("opening Live again starts it again", await liveOn());
  await evalJS(`document.getElementById("btn-stop-live").click()`);
  await fetch(new URL("/api/settings", url), { method: "PATCH", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ live: { autoplay: false } }) });
  // Fresh data: a tab restored from the back/forward cache reloads its data.
  await evalJS(`window.__fetched = []; const f0 = window.fetch; window.fetch = (u, o) => { window.__fetched.push(String(u)); return f0(u, o); };
    dispatchEvent(new PageTransitionEvent("pageshow", { persisted: true }))`);
  await sleep(800);
  const fetched = await evalJS(`window.__fetched.join(" ")`);
  check("a restored tab fetches fresh data", fetched.includes("/api/settings") && fetched.includes("/api/photos") && fetched.includes("/api/state"), fetched);
  await openTab("settings");
  check("Settings tab shows its view only", (await evalJS(`!document.querySelector('[data-view="settings"]').hidden && document.querySelector('[data-view="live"]').hidden`)));
  check("Settings opens on its list", (await evalJS(`getComputedStyle(document.querySelector(".settings-list")).display !== "none" && document.querySelector('[data-page="profiles"]').hidden`)));
  await openTab("settings/profiles");
  // Presets: the sheet lists the looks; using one puts its values in the draft.
  await evalJS(`document.querySelector('.profile-row [data-act="presets"]').click()`);
  await sleep(600);
  check("presets sheet lists the looks", (await evalJS(`!document.getElementById("presets-sheet").hidden && document.querySelectorAll("#pr-grid .pr-card").length`)) >= 8);
  check("the current look is marked", (await evalJS(`document.querySelector("#pr-grid .pr-card.current b")?.textContent`)) === "Natural");
  await evalJS(`[...document.querySelectorAll("#pr-grid .pr-card")].find((c) => c.querySelector("b").textContent === "Black & white").querySelector(".pr-use").click()`);
  await sleep(300);
  check("using a look stages it, nothing saved", (await evalJS(`document.getElementById("presets-sheet").hidden`)) && (await saveEnabled()) &&
    (await serverValue("profiles.default.look.saturation")) === 1, "");
  await evalJS(`document.getElementById("save-discard").click()`);
  check("a page replaces the list on phones", (await evalJS(`getComputedStyle(document.querySelector(".settings-list")).display === "none" && !document.querySelector('[data-page="profiles"]').hidden`)));

  for (const label of ["Brighter / darker", "Contrast"]) {
    const path = label === "Contrast" ? "profiles.default.look.contrast" : "profiles.default.look.ev";
    let r = await sliderRect(label);
    await sleep(300);
    r = await sliderRect(label);
    const before = await serverValue(path);

    // 1. Scrolling up with the finger landing on the right part of the slider.
    const sx = r.x + r.w * 0.85;
    await touch(Array.from({ length: 12 }, (_, k) => ({ x: sx + k, y: r.y - k * 25 })));
    let ui = (await sliderRect(label)).value;
    check(`${label}: vertical scroll`, Number(ui) === before && !(await isUnsaved(label)), `slider shows ${ui}, saved ${before}`);

    // 2. A tap on the track.
    r = await sliderRect(label);
    await touch([{ x: r.x + r.w * 0.9, y: r.y }]);
    ui = (await sliderRect(label)).value;
    check(`${label}: tap on track`, Number(ui) === before && !(await isUnsaved(label)), `slider shows ${ui}, saved ${before}`);

    // 3. A deliberate sideways drag edits it, but sends nothing until Save.
    r = await sliderRect(label);
    const thumbX = r.x + 14 + (r.w - 28) * r.frac; // start on the thumb
    await touch(Array.from({ length: 10 }, (_, k) => ({ x: thumbX + k * 8, y: r.y + (k % 2) })));
    ui = (await sliderRect(label)).value;
    const after = await serverValue(path);
    check(`${label}: sideways drag is a draft`, Number(ui) !== before && after === before && (await isUnsaved(label)) && (await saveEnabled()),
      `slider shows ${ui}, Pi still has ${after}`);
  }

  // Discard puts the saved values back.
  await evalJS(`document.getElementById("save-discard").click()`);
  await sleep(300);
  check("discard", !(await saveEnabled()) && !(await isUnsaved("Contrast")) && Number((await sliderRect("Contrast")).value) === (await serverValue("profiles.default.look.contrast")),
    await evalJS(`document.getElementById("save-status").textContent`));

  // Edit, Save: the dialog lists the change; confirming saves, reports and verifies.
  let r = await sliderRect("Brighter / darker");
  const before = await serverValue("profiles.default.look.ev");
  await touch(Array.from({ length: 10 }, (_, k) => ({ x: r.x + 14 + (r.w - 28) * r.frac + k * 6, y: r.y })));
  const edited = Number((await sliderRect("Brighter / darker")).value);
  await evalJS(`document.getElementById("save-btn").click()`);
  const listed = await evalJS(`document.getElementById("save-dlg").hidden ? "" : document.getElementById("save-list").textContent`);
  check("save dialog lists the change", listed.includes("Brighter / darker:") && (await serverValue("profiles.default.look.ev")) === before, JSON.stringify(listed));
  await evalJS(`document.getElementById("save-confirm").click()`);
  let result = "";
  for (let i = 0; i < 40 && !result.includes("Read back"); i++) { await sleep(250); result = await evalJS(`document.getElementById("save-result").textContent`); }
  check("saved and reported", (await serverValue("profiles.default.look.ev")) === edited && result.includes("Saved on the Pi (change #") && result.includes("✓ Read back from the Pi: every value is as saved"),
    JSON.stringify(result));
  // (Without a camera, "Applied to the camera" honestly reports that it isn't.)
  check("apply result shown", /Applied to the camera/.test(result), "");
  check("save bar back to clean", !(await saveEnabled()));
  await evalJS(`document.getElementById("save-undo").click()`);
  await sleep(800);
  check("undo this save", (await serverValue("profiles.default.look.ev")) === before, `${before} -> ${edited} -> ${await serverValue("profiles.default.look.ev")}`);

  // A change made on another device is announced here (on the next status poll).
  const toastText = () => evalJS(`document.getElementById("toast").textContent`);
  const saved = (await fetch(new URL("/api/settings", url)).then((r) => r.json())).settings.profiles;
  saved.default.look.contrast = 1.8;
  await fetch(new URL("/api/settings", url), { method: "PATCH", body: JSON.stringify({ profiles: saved }),
    headers: { "Content-Type": "application/json", "X-Dashboard-Id": "other-device-1234", "User-Agent": "Mozilla/5.0 (Linux; Android 14) Chrome/131.0 Mobile" } });
  let seen = "";
  for (let i = 0; i < 60 && !seen.startsWith("Changed on"); i++) { await sleep(250); seen = await toastText(); }
  check("change from another device", seen.startsWith("Changed on Chrome on Android: default · Contrast: ") && seen.includes("→ 1.80"), JSON.stringify(seen));
  check("its new value is shown", (await sliderRect("Contrast")).value === "1.8");
  // Schedule: a new "night" profile used by period 2, photos every 30 min.
  await evalJS(`(() => { document.querySelector(".profile-row [data-act=new]").click();
    const i = document.querySelector(".profile-form input"); i.value = "night";
    document.querySelector(".profile-form [data-act=ok]").click(); })()`);
  check("new profile is edited", (await evalJS(`document.querySelector('.profile-chip[aria-pressed="true"]')?.dataset.profile`)) === "night");
  await openTab("timelapse");
  await evalJS(`document.querySelectorAll(".period")[1].click()`);
  check("a period opens its editor sheet", !(await evalJS(`document.getElementById("period-sheet").hidden`)));
  await evalJS(`(() => { const c = document.getElementById("ps-grid");
    const set = (f, v) => { const el = c.querySelector("[data-f=" + f + "]"); if (el.type === "checkbox") el.checked = v; else el.value = v; el.dispatchEvent(new Event("change")); };
    set("profile", "night"); set("photos", true); set("intervalMin", "30"); })()`);
  check("its row follows the edits", (await evalJS(`document.querySelectorAll(".period")[1].textContent`)).includes("night · photo every 30 min"));
  const dot = (t) => evalJS(`!document.querySelector('nav [data-tab="${t}"] .unsaved-dot').hidden`);
  check("unsaved edits mark their tabs", (await dot("settings")) && (await dot("timelapse")));
  check("bar shows the night period", (await evalJS(`[...document.querySelectorAll(".seg-period")].map((s) => s.textContent).join("|")`)).includes("night ◉"));
  // An overlap is flagged before saving.
  await evalJS(`(() => { const el = document.querySelector("#ps-grid [data-f=start]"); el.value = "11:00"; el.dispatchEvent(new Event("change")); })()`);
  check("overlap flagged", (await evalJS(`document.getElementById("sched-checks").textContent`)).includes("overlap"));
  await evalJS(`(() => { const el = document.querySelector("#ps-grid [data-f=start]"); el.value = "12:00"; el.dispatchEvent(new Event("change")); })()`);
  await evalJS(`document.getElementById("ps-done").click()`);
  await evalJS(`document.getElementById("save-btn").click()`);
  const listedSched = await evalJS(`document.getElementById("save-list").textContent`);
  check("save lists profile and schedule", listedSched.includes("Profile night") && listedSched.includes("Schedule:") && listedSched.includes("night every 30 min"), JSON.stringify(listedSched));
  await evalJS(`document.getElementById("save-confirm").click()`);
  let schedResult = "";
  for (let i = 0; i < 40 && !schedResult.includes("Read back"); i++) { await sleep(250); schedResult = await evalJS(`document.getElementById("save-result").textContent`); }
  const savedSet = (await fetch(new URL("/api/settings", url)).then((r) => r.json())).settings;
  check("schedule saved and verified", schedResult.includes("✓ Read back from the Pi: every value is as saved") && schedResult.includes("Timelapse schedule updated") &&
    savedSet.profiles.night && savedSet.periods[1].profile === "night" && savedSet.periods[1].intervalMin === 30 && savedSet.periods[1].photos,
    JSON.stringify(schedResult));
  await evalJS(`document.getElementById("save-cancel").click()`);
  // A profile in use can't be deleted.
  await evalJS(`document.querySelector(".profile-row [data-act=delete]").click()`);
  await sleep(200);
  check("profile in use isn't deleted", (await evalJS(`document.getElementById("toast").textContent`)).includes("is used by period 2"));
  await openTab("photos");
  // Gallery: long-press to select, tap to add, select a whole day, archive
  // (and undo), restore from the Archived filter, delete with confirmation.
  const photosOnPi = () => fetch(new URL("/api/photos", url)).then((r) => r.json()).then((v) => v.photos);
  const tileAt = (n) => evalJS(`(() => { const t = document.querySelectorAll("#g-body .tile")[${n}]; t.scrollIntoView({ block: "center" });
    const b = t.getBoundingClientRect(); return { x: b.left + b.width / 2, y: b.top + b.height / 2 }; })()`);
  const selCount = () => evalJS(`document.getElementById("selbar").hidden ? 0 : parseInt(document.getElementById("sel-count").textContent)`);
  const tiles = () => evalJS(`document.querySelectorAll("#g-body .tile").length`);
  check("gallery shows the sample photos", (await tiles()) === 10, `${await tiles()} tiles`);
  // Like a photo app: times on the thumbnails, and a pinch resizes the grid, not the page.
  check("thumbnails show their time", await evalJS(`(() => { const t = document.querySelector("#g-body .tile .t-time"); return getComputedStyle(t).display !== "none" && /^\\d\\d:\\d\\d$/.test(t.textContent); })()`),
    await evalJS(`document.querySelector("#g-body .tile .t-time").textContent`));
  // Compact: a few photos a day by camera label (3 + 3), remembered on this device.
  // The samples: 4 unlabelled + 2 "night" two days ago (3 + 2 shown), 4 unlabelled yesterday (all 4).
  const compactBtn = `document.getElementById("g-compact")`;
  await evalJS(`${compactBtn}.click()`); await sleep(200);
  check("Compact shows a few photos a day", (await tiles()) === 9 && await evalJS(`${compactBtn}.getAttribute("aria-pressed") === "true"`) &&
    await evalJS(`document.querySelector("#g-body .day small").textContent`) === "4 of 4", `${await tiles()} tiles`);
  await evalJS(`location.reload()`); await sleep(2500);
  check("Compact is remembered", (await tiles()) === 9 && await evalJS(`${compactBtn}.getAttribute("aria-pressed") === "true"`), `${await tiles()} tiles`);
  await evalJS(`${compactBtn}.click()`); await sleep(200);
  check("Compact off shows every photo again", (await tiles()) === 10 && await evalJS(`localStorage.getItem("tintype.compact") === "0"`), `${await tiles()} tiles`);
  // Photo viewer: a drag left scrubs forward (a photo per 50 px, no sliding),
  // a tap on the left third goes back one, on the right third forward one.
  await touch([await tileAt(0)]);
  const lbTitle = () => evalJS(`document.getElementById("lb").hidden ? null : document.getElementById("lb-title").textContent`);
  const first = await lbTitle();
  await touch(Array.from({ length: 8 }, (_, k) => ({ x: 330 - k * 30, y: 300 })));
  await sleep(400);
  const second = await lbTitle();
  check("a drag left scrubs forward", first && second && second !== first, `${first} → ${second}`);
  await touch([{ x: 40, y: 300 }]);
  await sleep(200);
  const back = await lbTitle();
  await touch([{ x: 380, y: 300 }]);
  await sleep(200);
  check("taps on the sides step back and forward", back !== second && (await lbTitle()) === second, `${second} → ${back} → ${await lbTitle()}`);
  // Never a thumbnail (no blur): the preview, then the full size once you stay;
  // coming back to a photo whose full size is here shows it at once.
  const lbSrc = () => evalJS(`new URL(document.getElementById("lb-img").src).pathname`);
  const isFull = (x) => /^\/photos\/[^/]+\.jpg$/.test(x);
  const waitFull = async () => { for (let i = 0; i < 40 && !isFull(await lbSrc()); i++) await sleep(100); return lbSrc(); };
  const keyLb = (k) => evalJS(`document.dispatchEvent(new KeyboardEvent("keydown", { key: "${k}", bubbles: true }))`);
  const firstFull = await waitFull();
  await keyLb("ArrowRight");
  await sleep(150);
  await waitFull();
  await evalJS(`window.__srcs = []; new MutationObserver(() => window.__srcs.push(new URL(document.getElementById("lb-img").src).pathname))
    .observe(document.getElementById("lb-img"), { attributes: true, attributeFilter: ["src"] })`);
  await sleep(400);
  await keyLb("ArrowLeft");
  await sleep(400);
  const srcs = await evalJS(`window.__srcs`);
  // Holding an arrow key: previews while moving (full sizes only of photos
  // already seen, never thumbnails), the full size once stopped, the address then.
  await evalJS(`window.__srcs = []`);
  for (let i = 0; i < 12; i++) { await keyLb(i < 6 ? "ArrowRight" : "ArrowLeft"); await sleep(40); }
  const during = await evalJS(`window.__srcs`);
  await sleep(2000);
  const now = await lbSrc();
  check("moving fast shows previews, then the full size", during.length > 0 && during.every((x) => !x.includes("/thumbs/")) && during.filter((x) => x.includes("/previews/")).length >= during.length / 2 &&
    isFull(now) && (await path()) === `/photo/${now.split("/").pop().replace(".jpg", "")}`, `${JSON.stringify(during)}, now ${now} at ${await path()}`);
  check("a photo whose full size is here opens at full size directly", isFull(firstFull) && srcs.length > 0 && srcs.every((x) => !x.includes("/thumbs/")) && srcs.at(-1) === firstFull,
    JSON.stringify(srcs));
  // Copy puts the full-size photo on the clipboard (localhost is a secure page).
  await send("Browser.grantPermissions", { permissions: ["clipboardReadWrite", "clipboardSanitizedWrite"], origin: new URL(url).origin });
  await send("Page.bringToFront");
  await evalJS(`document.getElementById("lb-copy").click()`);
  let clip = null;
  for (let i = 0; i < 20 && !clip?.startsWith("image/png"); i++) {
    await sleep(200);
    clip = await evalJS(`navigator.clipboard.read().then(async (items) => { const t = items[0].types.find((x) => x.startsWith("image/"));
      if (!t) return items[0].types.join(); const b = await createImageBitmap(await items[0].getType(t)); return t + " " + b.width + "x" + b.height; }).catch((e) => e.message)`);
  }
  check("copy puts the full-size photo on the clipboard", clip === "image/png 96x72", clip);
  // Desktop: the mouse wheel zooms around the pointer, and back out to 1x.
  {
    const c = await evalJS(`(() => { const r = document.getElementById("lb-view").getBoundingClientRect(); return { x: r.left + r.width / 2, y: r.top + r.height / 2 }; })()`);
    const scaleNow = () => evalJS(`new DOMMatrix(getComputedStyle(document.getElementById("lb-img")).transform).a`);
    for (let k = 0; k < 3; k++) await send("Input.dispatchMouseEvent", { type: "mouseWheel", x: c.x, y: c.y, deltaX: 0, deltaY: -100 });
    await sleep(150);
    const zoomedIn = await scaleNow();
    for (let k = 0; k < 6; k++) await send("Input.dispatchMouseEvent", { type: "mouseWheel", x: c.x, y: c.y, deltaX: 0, deltaY: 100 });
    await sleep(150);
    check("the mouse wheel zooms in and back out", zoomedIn > 1.3 && (await scaleNow()) === 1 && !(await evalJS(`document.getElementById("lb-view").classList.contains("zoomed")`)), `${zoomedIn} → ${await scaleNow()}`);
  }
  // The photo's time: on top in the viewer, burned into a download (the file stays as taken).
  const lbStamp = await evalJS(`document.getElementById("lb-stamp").dataset.text`);
  check("the viewer shows the photo's time", /^\d{4}-\d\d-\d\d \d\d:\d\d$/.test(lbStamp) && lbStamp.endsWith((await evalJS(`document.getElementById("lb-title").textContent`)).slice(-8, -3)), lbStamp);
  await evalJS(`(() => { const click = HTMLAnchorElement.prototype.click; window.__dl = null;
    HTMLAnchorElement.prototype.click = function () { if (this.href.startsWith("blob:")) { window.__dl = this.download; fetch(this.href).then((r) => r.blob()).then((b) => { window.__dlType = b.type; window.__dlSize = b.size; }); } else click.call(this); };
    document.getElementById("lb-dl").click(); setTimeout(() => { HTMLAnchorElement.prototype.click = click; }, 3000); })()`);
  for (let i = 0; i < 30 && !(await evalJS(`window.__dlType`)); i++) await sleep(100);
  check("Download gives the photo with its time burned in", await evalJS(`window.__dl`) === `${(await path()).split("/").pop()}.jpg` && await evalJS(`window.__dlType === "image/jpeg" && window.__dlSize > 0`),
    JSON.stringify(await evalJS(`[window.__dl, window.__dlType, window.__dlSize]`)));
  await evalJS(`document.getElementById("lb-close").click()`);
  let t0 = await tileAt(0);
  await send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [t0] });
  await sleep(650);
  await send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
  await sleep(300);
  check("long-press starts selecting", (await selCount()) === 1 && (await evalJS(`document.getElementById("lb").hidden`)), `${await selCount()} selected`);
  check("no delete confirmation until asked", (await evalJS(`getComputedStyle(document.getElementById("sel-confirm")).display`)) === "none");
  check("selection bar sits at the bottom", await evalJS(`(() => { const b = document.getElementById("selbar").getBoundingClientRect(); return b.bottom >= innerHeight - 2 && b.top > innerHeight / 2; })()`));
  const t1 = await tileAt(1);
  await touch([t1]);
  check("tap adds to the selection", (await selCount()) === 2, `${await selCount()} selected`);
  await evalJS(`document.getElementById("sel-clear").click()`);
  check("clear ends selecting", (await selCount()) === 0 && !(await evalJS(`document.body.classList.contains("selecting")`)));
  await evalJS(`document.querySelector("#g-body .day-check").click()`);
  check("day circle selects the whole day", (await selCount()) === 4 && (await evalJS(`document.querySelector("#g-body .day").classList.contains("all-selected")`)), `${await selCount()} selected`);
  await evalJS(`document.getElementById("sel-archive").click()`);
  await sleep(600);
  let onPi = await photosOnPi();
  check("archive moves them out of the gallery", onPi.filter((r) => r[4]).length === 4 && (await tiles()) === 6 && (await selCount()) === 0,
    `${onPi.filter((r) => r[4]).length} archived on the Pi, ${await tiles()} tiles`);
  await evalJS(`document.querySelector("#toast button").click()`);
  await sleep(600);
  onPi = await photosOnPi();
  check("undo restores them", onPi.filter((r) => r[4]).length === 0 && (await tiles()) === 10, `${await tiles()} tiles`);
  await evalJS(`document.querySelector("#g-body .day-check").click(); document.getElementById("sel-archive").click()`);
  await sleep(600);
  await evalJS(`document.querySelector('[data-filter="archived"]').click()`);
  check("Archived filter lists them", (await tiles()) === 4 && (await evalJS(`document.getElementById("g-count").textContent`)).includes("4 archived"));
  t0 = await tileAt(0);
  await send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [t0] });
  await sleep(650);
  await send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
  await sleep(300);
  await evalJS(`document.getElementById("sel-all").click()`);
  check("select all", (await selCount()) === 4 && (await evalJS(`document.getElementById("sel-archive").textContent`)) === "Restore");
  await evalJS(`document.getElementById("sel-archive").click()`);
  await sleep(600);
  onPi = await photosOnPi();
  check("restore from the archive", onPi.filter((r) => r[4]).length === 0 && (await tiles()) === 0);
  await evalJS(`document.querySelector('[data-filter="all"]').click()`);
  await evalJS(`document.querySelector("#g-body .t-check").click(); document.getElementById("sel-delete").click()`);
  check("delete asks first", (await evalJS(`getComputedStyle(document.getElementById("sel-confirm")).display`)) !== "none" && (await photosOnPi()).length === 10,
    await evalJS(`document.getElementById("sel-confirm-text").textContent`));
  check("delete asks in a centred dialog", await evalJS(`(() => { const b = document.querySelector("#sel-confirm .modal-box").getBoundingClientRect();
    return Math.abs(b.left + b.width / 2 - innerWidth / 2) < 4 && Math.abs(b.top + b.height / 2 - innerHeight / 2) < 4 && document.querySelectorAll("#sel-confirm-thumbs img").length === 1; })()`));
  await evalJS(`document.getElementById("sel-del-yes").click()`);
  await sleep(600);
  check("delete removes it", (await photosOnPi()).length === 9 && (await tiles()) === 9);
  // Timelapse player: a flipbook of the photos' previews,
  // without the deleted photo.
  await evalJS(`document.getElementById("tl-play").click()`);
  const plReady = `!document.getElementById("player").hidden && document.getElementById("pl-video").flipbook.readyState >= 2`;
  for (let i = 0; i < 40 && !(await evalJS(plReady)); i++) await sleep(150);
  check("player shows the timelapse", await evalJS(`${plReady} && document.getElementById("pl-video").flipbook.videoWidth === 96`),
    await evalJS(`document.getElementById("pl-msg").textContent`));
  check("no theater mode on a phone", await evalJS(`getComputedStyle(document.getElementById("btn-theater")).display === "none"`));
  // Never wider than the phone, even with long text (real dates and counts).
  await evalJS(`document.getElementById("pl-strip-txt").textContent = "Sun 4 Oct 19:12 → Mon 5 Oct 19:02 · 140 of 497 and then some more text"`);
  check("the tab fits the phone's width", await evalJS(`document.documentElement.scrollWidth <= screen.width`), await evalJS(`document.documentElement.scrollWidth + " vs the screen " + screen.width`));
  check("the player is the Timelapse tab", await evalJS(`document.body.dataset.tab === "timelapse" && document.getElementById("tl-player-slot").contains(document.getElementById("player"))`) &&
    (await path()).startsWith("/timelapse/"), await path());
  check("schedule & health fold away under it", await evalJS(`document.getElementById("tl-setup").hidden`));
  await evalJS(`document.getElementById("tl-setup-btn").click()`);
  check("and open from the line", await evalJS(`!document.getElementById("tl-setup").hidden && document.getElementById("tl-setup-btn").getAttribute("aria-expanded") === "true"`));
  await evalJS(`document.getElementById("tl-setup-btn").click()`);
  await evalJS(`document.querySelector('#pl-seg [data-r="all"]').click()`);
  for (let i = 0; i < 30 && !(await evalJS(`document.getElementById("pl-seek").max === "8" && document.getElementById("pl-strip-txt").textContent.endsWith("· 9 photos")`)); i++) await sleep(150);
  check("all of it, without the deleted photo", (await evalJS(`document.getElementById("pl-seek").max`)) === "8" &&
    (await evalJS(`document.getElementById("pl-strip-txt").textContent`)).endsWith("· 9 photos"), await evalJS(`document.getElementById("pl-strip-txt").textContent`));
  // The strip: drag the start handle to the middle, the stretch from there plays.
  {
    const h = await evalJS(`(() => { const a = document.getElementById("pl-ha").getBoundingClientRect(), s = document.getElementById("pl-strip").getBoundingClientRect(); return { x: a.left + a.width / 2, y: a.top + a.height / 2, w: s.width }; })()`);
    await send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ x: h.x, y: h.y }] });
    for (let k = 1; k <= 5; k++) { await send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: [{ x: h.x + (h.w * 0.5 * k) / 5, y: h.y }] }); await sleep(30); }
    await send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
    for (let i = 0; i < 20 && (await evalJS(`document.getElementById("pl-seek").max`)) === "8"; i++) await sleep(150);
    for (let i = 0; i < 10 && !(await path()).startsWith("/timelapse/custom"); i++) await sleep(100); // the address follows (debounced)
    const picked = [await path(), await evalJS(`document.getElementById("pl-seek").max`), await evalJS(`document.getElementById("pl-strip-txt").textContent`)];
    check("dragging a handle picks the stretch", /^\/timelapse\/custom\?from=\d+&to=\d+/.test(picked[0]) && Number(picked[1]) < 8 && Number(picked[1]) >= 2, JSON.stringify(picked));
    const firstOfStretch = picked[2].split(" → ")[0].slice(-5);
    await evalJS(`document.getElementById("pl-video").flipbook.pause(); document.getElementById("pl-first").click()`); await sleep(300);
    check("a new stretch plays its own first photo",
      (await evalJS(`document.getElementById("pl-time").textContent`)).endsWith(firstOfStretch) && (await evalJS(`document.getElementById("pl-pos").textContent`)).startsWith("1 / 5"),
      `${await evalJS(`document.getElementById("pl-time").textContent`)} (${firstOfStretch}), ${await evalJS(`document.getElementById("pl-pos").textContent`)}`);
    // Its end loops back to its own start, not the whole timelapse's.
    await evalJS(`(() => { const v = document.getElementById("pl-video").flipbook; document.getElementById("pl-last").click(); v.playbackRate = 1; return v.play(); })()`);
    await sleep(900);
    check("the stretch loops on itself", Number((await evalJS(`document.getElementById("pl-pos").textContent`)).split(" /")[0]) <= 5 &&
      (await evalJS(`document.getElementById("pl-pos").textContent`)).endsWith("/ 5"), await evalJS(`document.getElementById("pl-pos").textContent`));
    await evalJS(`document.getElementById("pl-video").flipbook.pause()`);
    // The whole window slides, keeping its length; its length is on top of it.
    const len0 = await evalJS(`document.getElementById("pl-len").textContent`);
    const w = await evalJS(`(() => { const r = document.getElementById("pl-win").getBoundingClientRect(), s = document.getElementById("pl-strip").getBoundingClientRect(); return { x: r.left + r.width / 2, y: r.top + r.height / 2, w: s.width }; })()`);
    const from0 = new URL(await evalJS(`location.href`)).searchParams.get("from");
    await send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ x: w.x, y: w.y }] });
    for (let k = 1; k <= 5; k++) { await send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: [{ x: w.x - (w.w * 0.4 * k) / 5, y: w.y }] }); await sleep(30); }
    await send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
    for (let i = 0; i < 20 && new URL(await evalJS(`location.href`)).searchParams.get("from") === from0; i++) await sleep(150);
    const slid = [new URL(await evalJS(`location.href`)).searchParams.get("from"), await evalJS(`document.getElementById("pl-seek").max`), await evalJS(`document.getElementById("pl-len").textContent`)];
    check("the window slides, keeping its length", slid[0] !== from0 && Number(slid[0]) < Number(from0) && slid[1] === picked[1] && /^\d+ (h|min|days?)/.test(len0), JSON.stringify([from0, len0, slid]));
    // While a handle is dragged the picture is its photo (paused); playing
    // before, the new stretch plays from its start when it's let go.
    {
      const fb = `document.getElementById("pl-video").flipbook`;
      await evalJS(`${fb}.playbackRate = 0.5; ${fb}.play()`); await sleep(200);
      const hb = await evalJS(`(() => { const r = document.getElementById("pl-hb").getBoundingClientRect(), s = document.getElementById("pl-strip").getBoundingClientRect(); return { x: r.left + r.width / 2, y: r.top + r.height / 2, w: s.width }; })()`);
      await send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [hb] });
      for (let k = 1; k <= 4; k++) { await send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: [{ x: hb.x + (hb.w * 0.3 * k) / 4, y: hb.y }] }); await sleep(30); }
      await sleep(300);
      const mid = [await evalJS(`document.getElementById("pl-time").textContent`), await evalJS(`document.getElementById("pl-strip-txt").textContent.split(" → ")[1].split(" · ")[0]`), await evalJS(`${fb}.paused`), await path()];
      await send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
      for (let i = 0; i < 20 && (await path()) === mid[3]; i++) await sleep(150);
      await sleep(300);
      const after = [await evalJS(`${fb}.paused`), await evalJS(`document.getElementById("pl-strip-txt").textContent.split(" → ")[0]`), await evalJS(`document.getElementById("pl-pos").textContent`)];
      check("a dragged handle shows its photo, paused", mid[0] === mid[1] && mid[2] === true && !mid[3].includes("at="), JSON.stringify(mid));
      check("let go, the new stretch plays", after[0] === false && after[1] !== mid[1] && !after[2].endsWith("/ 5"), JSON.stringify(after));
      // Paused: it stays at the photo the end handle was let go on.
      await evalJS(`${fb}.pause()`); await sleep(200);
      const hb2 = await evalJS(`(() => { const r = document.getElementById("pl-hb").getBoundingClientRect(), s = document.getElementById("pl-strip").getBoundingClientRect(); return { x: r.left + r.width / 2, y: r.top + r.height / 2, w: s.width }; })()`);
      await send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [hb2] });
      for (let k = 1; k <= 3; k++) { await send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: [{ x: hb2.x - (hb2.w * 0.15 * k) / 3, y: hb2.y }] }); await sleep(30); }
      const endAt = await evalJS(`document.getElementById("pl-strip-txt").textContent.split(" → ")[1].split(" · ")[0]`);
      const p0 = await path();
      await send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
      for (let i = 0; i < 20 && (await path()) === p0; i++) await sleep(150);
      await sleep(300);
      const stay = [await evalJS(`document.getElementById("pl-time").textContent`), await evalJS(`${fb}.paused`), await evalJS(`document.getElementById("pl-pos").textContent`)];
      check("paused, it stays on the end handle's photo", stay[0] === endAt && stay[1] === true && stay[2].split(" / ")[0] === stay[2].split(" / ")[1], JSON.stringify([endAt, stay]));
    }
  }
  await evalJS(`document.querySelector('#pl-seg [data-r="all"]').click()`);
  for (let i = 0; i < 20 && (await evalJS(`document.getElementById("pl-seek").max`)) !== "8"; i++) await sleep(150);
  // The strip zooms: + spreads the handles apart, − back.
  {
    // (in % of the strip: with a few photos, + can put a handle out of view)
    const gap = () => evalJS(`parseFloat(document.getElementById("pl-hb").style.left) - parseFloat(document.getElementById("pl-ha").style.left)`);
    const g0 = await gap();
    // a day (yesterday's photos; the last 24 h can be empty, by the time of day)
    await evalJS(`(() => { const d = new Date(Date.now() - 86400e3), p = (n) => String(n).padStart(2, "0"); history.pushState({ app: true }, "", "/timelapse/" + d.getFullYear() + "-" + p(d.getMonth() + 1) + "-" + p(d.getDate())); dispatchEvent(new PopStateEvent("popstate")); })()`); await sleep(600);
    const g24 = await gap();
    await evalJS(`document.getElementById("pl-zout").click(); document.getElementById("pl-zout").click(); document.getElementById("pl-zout").click()`); await sleep(100);
    const gOut = await gap();
    await evalJS(`document.getElementById("pl-zin").click()`); await sleep(100);
    const gIn = await gap();
    check("the strip zooms: a range fills it, − and + zoom", g24 > 0 && gOut < gIn && gIn > 0 && (await evalJS(`document.getElementById("pl-strip-name").textContent`)).length > 0,
      JSON.stringify([g0, g24, gOut, gIn]));
    await evalJS(`document.querySelector('#pl-seg [data-r="all"]').click()`);
    for (let i = 0; i < 20 && (await evalJS(`document.getElementById("pl-seek").max`)) !== "8"; i++) await sleep(150);
  }
  // A dragged handle sticks to marks, like an editor's: nudged off the end, it stays there.
  {
    const h = await evalJS(`(() => { const r = document.getElementById("pl-hb").getBoundingClientRect(); return { x: r.left + r.width / 2, y: r.top + r.height / 2 }; })()`);
    await send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [h] });
    await send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: [{ x: h.x - 5, y: h.y }] });
    await sleep(100);
    const tip = await evalJS(`document.getElementById("pl-snap").hidden ? "" : document.getElementById("pl-snap").textContent`);
    const lit = await evalJS(`document.getElementById("pl-hb").classList.contains("snapped") && document.getElementById("pl-hb").classList.contains("grabbed")`);
    await send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
    await sleep(400);
    check("a handle sticks to the end when nudged", tip === "end" && lit && (await evalJS(`document.getElementById("pl-snap").hidden`)), `"${tip}", lit ${lit}`);
    await evalJS(`document.querySelector('#pl-seg [data-r="all"]').click()`);
    for (let i = 0; i < 20 && (await evalJS(`document.getElementById("pl-seek").max`)) !== "8"; i++) await sleep(150);
  }
  // The wheel turns the reel (down = forward); Ctrl + wheel is the framing's zoom.
  {
    await evalJS(`document.getElementById("pl-video").flipbook.pause(); document.getElementById("pl-first").click()`); await sleep(200);
    const wheel = (dy, ctrl) => evalJS(`document.getElementById("pl-stage").dispatchEvent(new WheelEvent("wheel", { deltaY: ${dy}, ctrlKey: ${ctrl}, bubbles: true, cancelable: true, clientX: 200, clientY: 200 }))`);
    await wheel(60, false); await wheel(60, false); await sleep(500);
    const after = await evalJS(`document.getElementById("pl-pos").textContent`);
    await wheel(-200, true); await sleep(300);
    const ctrl = await evalJS(`document.getElementById("pl-pos").textContent`);
    check("the wheel turns the reel, Ctrl + wheel doesn't", Number(after.split(" /")[0]) > 2 && ctrl === after, `${after}, after Ctrl+wheel ${ctrl}`);
    await evalJS(`document.getElementById("pl-frame-chip").click()`);
    await evalJS(`document.getElementById("pl-video").flipbook.pause(); document.getElementById("pl-first").click()`); await sleep(200);
  }
  await evalJS(`document.getElementById("pl-video").flipbook.pause(); document.getElementById("pl-first").click()`);
  await keyLb("ArrowRight"); await keyLb("ArrowRight");
  await sleep(300);
  check("arrow keys step frames", (await evalJS(`document.getElementById("pl-pos").textContent`)).startsWith("3 /"),
    await evalJS(`document.getElementById("pl-pos").textContent`));
  await evalJS(`(() => { const s = document.getElementById("pl-speed"); s.value = 30; s.dispatchEvent(new Event("input")); })(); document.getElementById("pl-play").click()`);
  await sleep(400);
  check("speed is the playback rate", await evalJS(`document.getElementById("pl-video").flipbook.playbackRate === 3`));
  await evalJS(`(() => { const s = document.getElementById("pl-speed"); s.value = 10; s.dispatchEvent(new Event("input")); })()`); // (remembered: back to 10)
  await keyLb("Escape");
  check("Esc keeps the player (it's the tab)", await evalJS(`!document.getElementById("player").hidden`));
  // Addresses (url.js): every screen has one; reload, Back and links work.
  const reloadAt = async (p) => { await evalJS(`location.href = "${p}"`); await sleep(2500); };
  await openTab("photos");
  await evalJS(`document.querySelector("#g-body .tile").click()`); await sleep(300);
  const firstPhoto = await path();
  check("a photo has its own address", firstPhoto.startsWith("/photo/"), firstPhoto);
  // A thumbnail is a link: middle-click opens the photo in a new tab, not here.
  await keyLb("Escape"); await sleep(300);
  const tileHref = await evalJS(`document.querySelector("#g-body .tile").getAttribute("href")`);
  const tabs0 = (await fetch(`http://127.0.0.1:${port}/json`).then((r) => r.json())).filter((t) => t.type === "page").length;
  const tc = await evalJS(`(() => { const b = document.querySelector("#g-body .tile").getBoundingClientRect(); return { x: b.left + b.width / 2, y: b.top + b.height / 2 }; })()`);
  for (const type of ["mousePressed", "mouseReleased"]) await send("Input.dispatchMouseEvent", { type, x: tc.x, y: tc.y, button: "middle", clickCount: 1 });
  await sleep(800);
  const pages = (await fetch(`http://127.0.0.1:${port}/json`).then((r) => r.json())).filter((t) => t.type === "page");
  check("middle-click opens the photo in a new tab", pages.length === tabs0 + 1 && pages.some((t) => t.url.endsWith(tileHref)) && await evalJS(`document.getElementById("lb").hidden`),
    `${tabs0} → ${pages.length} tabs, ${pages.map((t) => new URL(t.url).pathname).join(" ")}`);
  for (const t of pages.filter((t) => t.url.endsWith(tileHref))) await fetch(`http://127.0.0.1:${port}/json/close/${t.id}`, { method: "PUT" });
  await evalJS(`document.querySelector("#g-body .tile").click()`); await sleep(300);
  await keyLb("ArrowRight"); await sleep(300);
  check("moving to the next photo changes it", (await path()) !== firstPhoto && (await path()).startsWith("/photo/"), await path());
  await evalJS(`document.getElementById("lb-share").click()`); await sleep(400);
  const shared = await evalJS(`navigator.share && matchMedia("(pointer: coarse)").matches ? "share sheet" : navigator.clipboard.readText()`);
  check("Share copies the photo's link (or opens the share sheet)", shared === "share sheet" || shared === (await evalJS(`location.href`)), shared);
  await evalJS(`history.back()`); await sleep(400);
  check("Back closes the viewer", (await path()) === "/photos" && await evalJS(`document.getElementById("lb").hidden`), await path());
  await reloadAt(firstPhoto);
  check("a photo's address opens it", await evalJS(`!document.getElementById("lb").hidden && location.pathname === "${firstPhoto}"`));
  await keyLb("Escape"); await sleep(300);
  check("closing a photo opened from a link goes to Photos", (await path()) === "/photos" && await evalJS(`document.getElementById("lb").hidden`), await path());
  await reloadAt("/photo/20200101-000000");
  check("a deleted photo's address says so", (await path()) === "/photos" && (await evalJS(`document.getElementById("toast").textContent`)).includes("isn't on the Pi"), await path());
  await reloadAt("/photos?show=archived");
  check("a filter has an address", await evalJS(`document.querySelector('[data-filter="archived"]').getAttribute("aria-pressed") === "true"`));
  await reloadAt("/settings/camera");
  check("a Settings page has an address", await evalJS(`document.body.dataset.tab === "settings" && !document.querySelector('[data-page="camera"]').hidden`));
  await reloadAt("/play/all"); // an address from before: the tab now
  for (let i = 0; i < 40 && !(await evalJS(`document.getElementById("pl-video").flipbook.readyState >= 2`)); i++) await sleep(150);
  check("the player has an address", (await path()) === "/timelapse/all" && await evalJS(`!document.getElementById("player").hidden && document.querySelector('#pl-seg [aria-checked="true"]').dataset.r === "all"`), await path());
  await evalJS(`document.getElementById("pl-video").flipbook.pause(); document.getElementById("pl-first").click()`);
  await keyLb("ArrowRight"); await keyLb("ArrowRight"); await keyLb("ArrowRight"); await sleep(400);
  const at = await path();
  check("its position too, when paused", /^\/timelapse\/all\?at=\d{8}-\d{6}$/.test(at), at);
  await reloadAt(at);
  for (let i = 0; i < 40 && !(await evalJS(`document.getElementById("pl-video").flipbook.readyState >= 2`)); i++) await sleep(150);
  // Player edge cases (2026-10-09): ?at= past the end, a bad address, Days ▾, a tapped handle.
  await reloadAt("/timelapse/all?at=20991231-000000");
  for (let i = 0; i < 40 && !(await evalJS(`document.getElementById("pl-video").flipbook.readyState >= 2`)); i++) await sleep(150);
  check("?at= past the end: the last photo", /^(\d+) \/ \1$/.test(await evalJS(`document.getElementById("pl-pos").textContent`)), await evalJS(`document.getElementById("pl-pos").textContent`));
  check("the first day has its label too", await evalJS(`!!document.querySelector("#pl-daylabels button.first")`));
  // Move markers: the local tintype is seeded with a hand-made one named
  // "pot" (the 3rd photo), a detected one (the 8th) and a detected one removed (the 2nd).
  {
    const $js = (id, expr) => evalJS(`document.getElementById("${id}").${expr}`);
    const names = (await fetch(new URL("/api/timelapse?from=0", url)).then((r) => r.json())).frames.map((f) => f[0]);
    const apiMoves = () => fetch(new URL("/api/moves", url)).then((r) => r.json());
    const apiOne = (n) => fetch(new URL(`/api/moves/${n}`, url)).then((r) => r.json());
    const goTo = async (k) => { await evalJS(`(() => { const s = document.getElementById("pl-seek"); s.value = ${k}; s.dispatchEvent(new Event("input")); s.dispatchEvent(new Event("change")); })()`); await sleep(250); };
    const ctl = () => evalJS(`(() => { const e = (id) => document.getElementById(id);
      return { main: e("pm-main").textContent, info: e("pm-info").hidden ? "" : e("pm-info-text").textContent, edit: !e("pm-edit").hidden, name: e("pm-name").value, prev: !e("pm-prev").disabled, next: !e("pm-next").disabled, box: !e("pl-move").hidden }; })()`);
    const marks = () => evalJS(`[...document.querySelectorAll("#pl-moves .mv")].map((d) => ({ cls: d.className, title: d.title, x: d.getBoundingClientRect().left + d.getBoundingClientRect().width / 2, y: d.getBoundingClientRect().top + 5, fill: getComputedStyle(d).backgroundColor }))`);
    const wait = async (cond) => { for (let i = 0; i < 30 && !(await cond()); i++) await sleep(100); return cond(); };
    await evalJS(`document.getElementById("pl-video").flipbook.pause()`);
    await goTo(0);

    let m = await marks();
    check("the strip marks the moves: a filled one by hand, a hollow one detected",
      m.length === 2 && m[0].cls.includes("hand") && m[1].cls.includes("detected") && m[0].x < m[1].x && m[0].fill !== "rgba(0, 0, 0, 0)" && m[1].fill === "rgba(0, 0, 0, 0)" &&
        m[0].title.startsWith("Move: pot") && m[1].title.startsWith("Move ·"), JSON.stringify(m));
    let c = await ctl();
    check("at a photo without a move: mark it; previous is off, next is on", c.box && c.main === "Mark a move here" && !c.edit && !c.prev && c.next, JSON.stringify(c));
    await evalJS(`document.getElementById("pm-next").click()`); await sleep(250);
    c = await ctl();
    check("next move: the hand-made one, named, with its field", (await $js("pl-pos", "textContent")).startsWith("3 /") && c.main === "Remove this move" && c.info === "You marked a move here" && c.edit && c.name === "pot" && !c.prev && c.next, JSON.stringify(c));
    await evalJS(`document.dispatchEvent(new KeyboardEvent("keydown", { key: "]", bubbles: true }))`); await sleep(250);
    c = await ctl();
    check("] jumps to the next, the detected one", (await $js("pl-pos", "textContent")).startsWith("8 /") && c.info === "Detection found a move here" && c.name === "" && !c.next && c.prev, JSON.stringify(c));
    await evalJS(`document.dispatchEvent(new KeyboardEvent("keydown", { key: "[", bubbles: true }))`); await sleep(250);
    check("[ jumps back", (await $js("pl-pos", "textContent")).startsWith("3 /"));
    await goTo(1);
    check("the detected move the owner removed offers to bring it back", (await ctl()).main === "Bring back the detected move" && !(await ctl()).edit && (await ctl()).info.endsWith("you removed it") && (await $js("pl-pos", "textContent")).startsWith("2 /") && (await ctl()).next, JSON.stringify(await ctl()));

    // Reset round trip: bring it back, then remove it again (detection found it, so it is a removal).
    await evalJS(`document.getElementById("pm-main").click()`);
    check("bringing it back shows at once and the Pi agrees", await wait(async () => (await apiMoves()).moves.length === 3 && (await apiMoves()).removed.length === 0) && (await marks()).length === 3 && (await ctl()).main === "Remove this move");
    await evalJS(`document.getElementById("pm-main").click()`);
    check("removing it again: the Pi keeps it as removed", await wait(async () => (await apiMoves()).removed.length === 1) && (await apiMoves()).moves.length === 2 && (await marks()).length === 2 && (await ctl()).main === "Bring back the detected move",
      JSON.stringify(await apiMoves()));

    // Add, name, remove by hand on a plain photo (the 5th).
    await goTo(4);
    await evalJS(`document.getElementById("pm-main").click()`);
    check("marking a move here: filled mark, name field, the Pi has it by hand",
      await wait(async () => (await apiOne(names[4])).by === "hand") && (await marks()).filter((d) => d.cls.includes("hand")).length === 2 && (await ctl()).edit && (await ctl()).main === "Remove this move" && (await $js("pl-video", "flipbook.paused")),
      JSON.stringify(await apiOne(names[4])));
    await evalJS(`document.getElementById("pm-name").maxLength`).then((n) => check("a name is at most 40 characters", n === 40, String(n)));
    await evalJS(`(() => { const i = document.getElementById("pm-name"); i.value = "camera "; i.dispatchEvent(new Event("change")); })()`);
    check("typing a name saves it, trimmed; the strip says so", await wait(async () => (await apiOne(names[4])).label === "camera") && (await marks()).some((d) => d.title.startsWith("Move: camera")), JSON.stringify(await apiOne(names[4])));
    await evalJS(`document.querySelector('#pm-sugg [data-n="plant"]').click()`);
    check("a suggestion names it", await wait(async () => (await apiOne(names[4])).label === "plant") && (await evalJS(`document.getElementById("pm-name").value`)) === "plant" &&
      await evalJS(`document.querySelector('#pm-sugg [data-n="plant"]').getAttribute("aria-pressed") === "true"`));
    await evalJS(`document.querySelector('#pm-sugg [data-n="plant"]').click()`);
    check("tapping it again takes the name off", await wait(async () => !(await apiOne(names[4])).label) && (await evalJS(`document.getElementById("pm-name").value`)) === "");
    // A failing edit shows at once, then is taken back, with the dashboard's error notice.
    await evalJS(`window.__f0 = window.fetch; window.fetch = (u, o) => String(u).includes("/api/moves/") && o?.method === "PATCH" ? new Promise((r) => setTimeout(() => r(new Response(JSON.stringify({ error: "disk full" }), { status: 500 })), 700)) : window.__f0(u, o)`);
    await evalJS(`document.getElementById("pm-main").click()`); await sleep(150);
    const during = [(await marks()).length, (await ctl()).main];
    await sleep(1200);
    const toastErr = await evalJS(`document.getElementById("toast").className.includes("err") ? document.getElementById("toast").textContent : ""`);
    const after = [(await marks()).length, (await ctl()).main];
    check("a refused removal shows at once, then comes back with an error notice",
      during[0] === 2 && during[1] === "Mark a move here" && after[0] === 3 && after[1] === "Remove this move" && toastErr.includes("disk full"), JSON.stringify([during, after, toastErr]));
    await evalJS(`window.fetch = window.__f0`);
    check("(the Pi was never told)", (await apiMoves()).moves.length === 3);
    await evalJS(`document.getElementById("pm-main").click()`);
    check("removing a move you made leaves no trace", await wait(async () => !(await apiOne(names[4])).marker) && (await apiOne(names[4])).edit === "" && (await marks()).length === 2 && (await ctl()).main === "Mark a move here");

    // Handles stick to moves like to days: the start handle on a move, the end one on the photo before it.
    const snapTo = async (handle, mark, off) => {
      const [hx, hy] = await evalJS(`(() => { const r = document.getElementById("${handle}").getBoundingClientRect(); return [r.left + r.width / 2, r.top + r.height / 2]; })()`);
      await send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ x: hx, y: hy }] });
      await send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: [{ x: mark + off, y: hy }] });
      await wait(() => evalJS(`!document.getElementById("pl-snap").hidden`)); // the tip shows once the handle has stuck
      const tip = await evalJS(`document.getElementById("pl-snap").hidden ? "" : document.getElementById("pl-snap").textContent`);
      const lit = await evalJS(`document.getElementById("${handle}").classList.contains("snapped")`);
      await send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] });
      // Let go: the shorter stretch loads (the seek bar shrinks). Only then go back to all of it,
      // else the pending "all" is taken for the settled one and the strip moves under the next drag.
      await wait(() => evalJS(`document.getElementById("pl-seek").max !== "8"`));
      await evalJS(`document.querySelector('#pl-seg [data-r="all"]').click()`);
      await wait(() => evalJS(`document.getElementById("pl-seek").max === "8"`));
      // and the strip stops moving: the end handle stays put for two looks in a row
      let last = "";
      await wait(async () => { const p = await evalJS(`JSON.stringify(["pl-ha", "pl-hb"].map((id) => document.getElementById(id).getBoundingClientRect().left))`); const same = p === last; last = p; return same; });
      return { tip, lit };
    };
    m = await marks();
    const per = (m[1].x - m[0].x) / 5;
    let sn = await snapTo("pl-ha", m[0].x, 4);
    check("the start handle sticks to a move, named as the strip names it", sn.tip === "Move: pot" && sn.lit, JSON.stringify(sn));
    m = await marks();
    sn = await snapTo("pl-hb", m[1].x - per, 4);
    check("the end handle sticks to the photo before one", sn.tip === "Move" && sn.lit, JSON.stringify(sn));
    check("it fits the phone", await evalJS(`document.documentElement.scrollWidth <= screen.width`) && (await evalJS(`document.getElementById("pm-main").getBoundingClientRect().height`)) >= 44);

    // An older Pi doesn't send moves: the player works, without the control or the marks.
    await evalJS(`window.__errs = []; addEventListener("error", (e) => window.__errs.push(e.message)); addEventListener("unhandledrejection", (e) => window.__errs.push(String(e.reason)));
      window.__f1 = window.fetch;
      window.fetch = async (u, o) => {
        if (String(u).startsWith("/api/moves")) return new Response("{}", { status: 404 });
        const r = await window.__f1(u, o);
        if (!String(u).startsWith("/api/timelapse")) return r;
        const d = await r.json(); delete d.moves;
        return new Response(JSON.stringify(d), { status: 200 });
      }`);
    await evalJS(`document.querySelector('#pl-seg [data-r="7d"]').click()`); await sleep(500);
    await evalJS(`document.querySelector('#pl-seg [data-r="all"]').click()`); await sleep(800);
    check("an older Pi: no marks, no control, the player still works",
      (await marks()).length === 0 && (await $js("pl-move", "hidden")) && Number(await $js("pl-seek", "max")) === 8 && !(await evalJS(`window.__errs.length`)), await evalJS(`JSON.stringify(window.__errs)`));
    await evalJS(`window.fetch = window.__f1`);
    await evalJS(`document.querySelector('#pl-seg [data-r="7d"]').click()`); await sleep(500);
    await evalJS(`document.querySelector('#pl-seg [data-r="all"]').click()`); await sleep(800);
    check("and the Pi's markers are back with it", (await marks()).length === 2 && !(await $js("pl-move", "hidden")));

    // The switch, last: it is off here (see tools/with-local-tintype.sh); turning it on
    // is a draft until Save like the other settings, and Undo puts it back.
    await reloadAt("/settings/camera");
    const detectRow = `document.querySelector('[data-path="moves.detect"]')`;
    check("Settings has the switch with its description (a detected move is about 50 minutes late)",
      await evalJS(`!!${detectRow} && !${detectRow}.querySelector("input").checked && ${detectRow}.querySelector(".hint").textContent.includes("about 50 minutes late") && [...document.querySelectorAll("#camera-rows .group-title")].some((g) => g.textContent === "Timelapse")`));
    await evalJS(`${detectRow}.querySelector("input").click()`);
    check("turning it on is a draft until Save", (await saveEnabled()) && (await serverValue("moves.detect")) === false);
    await evalJS(`document.getElementById("save-btn").click()`);
    check("the dialog names it", (await evalJS(`document.getElementById("save-list").textContent`)).includes("Look for moves"));
    await evalJS(`document.getElementById("save-confirm").click()`);
    for (let i = 0; i < 40 && !(await evalJS(`document.getElementById("save-result").textContent`)).includes("Read back"); i++) await sleep(250);
    check("saved: the Pi looks for moves", (await serverValue("moves.detect")) === true);
    await evalJS(`document.getElementById("save-undo").click()`);
    await sleep(800);
    check("Undo turns it off again", (await serverValue("moves.detect")) === false);
    await reloadAt("/timelapse/all?at=20991231-000000");
    for (let i = 0; i < 40 && !(await evalJS(`document.getElementById("pl-video").flipbook.readyState >= 2`)); i++) await sleep(150);
  }
  await evalJS(`document.getElementById("pl-video").flipbook.pause()`);
  const pathBefore = await path();
  const ha = await evalJS(`(() => { const r = document.getElementById("pl-ha").getBoundingClientRect(); return { x: r.left + r.width / 2, y: r.top + r.height / 2 }; })()`);
  await send("Input.dispatchMouseEvent", { type: "mousePressed", x: ha.x, y: ha.y, button: "left", clickCount: 1 });
  await send("Input.dispatchMouseEvent", { type: "mouseReleased", x: ha.x, y: ha.y, button: "left" });
  await sleep(600);
  check("a tap on a handle changes nothing", (await path()) === pathBefore && await evalJS(`document.querySelector('#pl-seg [aria-checked="true"]').dataset.r === "all"`), await path());
  await evalJS(`document.getElementById("pl-seg-days").click()`); await sleep(300);
  check("Days ▾ lists the days", await evalJS(`!document.getElementById("pl-days").hidden && document.querySelectorAll("#pl-days-list .pl-day").length >= 2`),
    await evalJS(`document.querySelectorAll("#pl-days-list .pl-day").length`));
  await evalJS(`document.querySelector("#pl-days-list .pl-day:last-child").click()`); await sleep(800);
  check("a day plays that day", /^\/timelapse\/\d{4}-\d{2}-\d{2}/.test(await path()) && Number((await evalJS(`document.getElementById("pl-seek").max`))) >= 1, await path());
  await reloadAt("/timelapse/2026-13-45");
  check("a bad day in the address: the last 24 h", await evalJS(`document.querySelector('#pl-seg [aria-checked="true"]')?.dataset.r === "24h"`), await path());
  await reloadAt(at);
  for (let i = 0; i < 40 && !(await evalJS(`document.getElementById("pl-video").flipbook.readyState >= 2`)); i++) await sleep(150);
  check("and opens there again", (await evalJS(`document.getElementById("pl-pos").textContent`)).startsWith("4 /"), await evalJS(`document.getElementById("pl-pos").textContent`));
  // Time steps: with "1 h", next jumps to the first photo an hour or more later
  // (the sample photos are an hour apart; yesterday's last to today's first is
  // overnight); Shift+→ still moves one photo.
  await evalJS(`document.getElementById("pl-video").flipbook.pause(); document.getElementById("pl-first").click(); document.querySelector('#pl-step [data-step="1h"]').click()`);
  await keyLb("ArrowRight"); await sleep(250);
  const posAfter1h = await evalJS(`document.getElementById("pl-pos").textContent`);
  await evalJS(`document.querySelector('#pl-step [data-step="1d"]').click()`);
  await keyLb("ArrowRight"); await sleep(250);
  const posAfter1d = await evalJS(`document.getElementById("pl-pos").textContent`);
  await evalJS(`document.dispatchEvent(new KeyboardEvent("keydown", { key: "ArrowLeft", shiftKey: true, bubbles: true }))`); await sleep(250);
  const posShift = await evalJS(`document.getElementById("pl-pos").textContent`);
  check("time steps: 1 h, 1 day, Shift+arrow one photo", posAfter1h.startsWith("2 /") && posAfter1d.startsWith("8 /") && posShift.startsWith("7 /"),
    `${posAfter1h}, ${posAfter1d}, ${posShift}`);
  await evalJS(`document.querySelector('#pl-step [data-step="photo"]').click()`);
  // Marking time (the time itself is burned into the frames by ocellus): a
  // tick at midnight with the day under it, and the time above the pointer.
  const ticks = await evalJS(`[document.querySelectorAll("#pl-ticks i:not(.h6)").length, [...document.querySelectorAll("#pl-daylabels button:not(.first)")].map((l) => l.textContent)]`);
  check("a tick at midnight, the day under it", ticks[0] === 1 && ticks[1].length === 1 && /^[A-Z][a-z]{2} \d+$/.test(ticks[1][0]), JSON.stringify(ticks));
  await evalJS(`document.getElementById("pl-video").flipbook.pause(); document.getElementById("pl-first").click(); document.querySelector("#pl-daylabels button:not(.first)").click()`);
  await sleep(250);
  const dayPos = await evalJS(`[document.getElementById("pl-pos").textContent, document.querySelector("#pl-daylabels button:not(.first)").dataset.i]`);
  check("tapping a day goes to its first photo", dayPos[0].startsWith(`${Number(dayPos[1]) + 1} /`), JSON.stringify(dayPos));
  // Periods: the bar coloured by profile, Include leaves one out of the video.
  const bands = await evalJS(`[...document.querySelectorAll("#pl-bands span")].map((b) => b.style.flex)`);
  const inclBtns = await evalJS(`[...document.querySelectorAll("#pl-incl button")].map((b) => b.dataset.p + ":" + b.getAttribute("aria-pressed"))`);
  check("the bar shows the periods", bands.length === 3 && JSON.stringify(inclBtns) === JSON.stringify(["default:true", "night:true"]), `${JSON.stringify(bands)} ${JSON.stringify(inclBtns)}`);
  const total = await evalJS(`document.getElementById("pl-pos").textContent.split("/ ")[1]`);
  await evalJS(`document.querySelector('#pl-incl button[data-p="night"]').click()`);
  for (let i = 0; i < 20 && (await evalJS(`document.getElementById("pl-pos").textContent.split("/ ")[1]`)) === total; i++) await sleep(150);
  const without = await evalJS(`[document.getElementById("pl-pos").textContent.split("/ ")[1], document.querySelectorAll("#pl-bands span").length, true, localStorage.getItem("tintype.player-skip")]`);
  const stripOut = await evalJS(`[document.querySelectorAll("#pl-strip-bands span").length, document.querySelectorAll("#pl-strip-bands span.out").length]`);
  check("a period left out stays on the strip, dimmed", stripOut[0] >= 3 && stripOut[1] >= 1, JSON.stringify(stripOut));
  await evalJS(`document.querySelector('#pl-incl button[data-p="night"]').click()`);
  for (let i = 0; i < 20 && (await evalJS(`document.getElementById("pl-pos").textContent.split("/ ")[1]`)) !== total; i++) await sleep(150);
  check("Include leaves a period out, and back", Number(without[0]) === Number(total) - 2 && without[1] === 1 && without[2] && without[3] === '["night"]' &&
    (await evalJS(`document.getElementById("pl-pos").textContent.split("/ ")[1]`)) === total, `${total} → ${JSON.stringify(without)}`);
  {
    const r = await evalJS(`(() => { const r = document.getElementById("pl-seek").getBoundingClientRect(); return { x: r.left + r.width * 0.3, y: r.top + r.height / 2 }; })()`);
    await send("Input.dispatchMouseEvent", { type: "mouseMoved", x: r.x, y: r.y });
    await sleep(100);
    const bubble = await evalJS(`(() => { const b = document.getElementById("pl-bubble"); return b.classList.contains("show") ? b.textContent : null; })()`);
    await send("Input.dispatchMouseEvent", { type: "mouseMoved", x: 5, y: 5 });
    check("the time and period show above the pointer", !!bubble && /\d\d:\d\d · (default|night)$/.test(bubble), bubble);
  }
  // Playing, moving keeps it playing: a step, and a drag on the bar or the
  // picture once let go (paused while dragging, so the picture follows).
  const vPlaying = () => evalJS(`!document.getElementById("pl-video").flipbook.paused`);
  await evalJS(`(() => { const v = document.getElementById("pl-video").flipbook; v.loop = true; v.playbackRate = 0.25; return v.play().then(() => 1); })()`);
  await keyLb("ArrowRight"); await sleep(200);
  const afterStep = await vPlaying();
  await evalJS(`(() => { const b = document.getElementById("pl-seek"); b.value = 5; b.dispatchEvent(new Event("input")); })()`);
  const whileBar = await vPlaying();
  const bigWhileBar = await evalJS(`document.getElementById("pl-big").hidden`);
  await evalJS(`document.getElementById("pl-seek").dispatchEvent(new Event("change"))`); await sleep(200);
  const afterBar = await vPlaying();
  {
    const r = await evalJS(`(() => { const r = document.getElementById("pl-stage").getBoundingClientRect(); return { x: r.left + r.width / 2, y: r.top + r.height / 2 }; })()`);
    await send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [r] });
    for (let k = 1; k <= 5; k++) { await send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: [{ x: r.x - k * 12, y: r.y }] }); await sleep(30); }
  }
  const whileScrub = await vPlaying();
  await send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] }); await sleep(200);
  const afterScrub = await vPlaying();
  check("no ▶ over the picture while scrubbing", bigWhileBar);
  check("a full-screen button", await evalJS(`!document.getElementById("pl-fs").hidden`));
  check("playing, a step or a drag keeps playing", afterStep && !whileBar && afterBar && !whileScrub && afterScrub,
    JSON.stringify({ afterStep, whileBar, afterBar, whileScrub, afterScrub }));
  await evalJS(`document.getElementById("pl-video").flipbook.pause()`);
  // Like a video app: double-tap a side to jump (by "Jump by"), hold for 2×.
  const tapAt = async (pt, n = 1) => { for (let k = 0; k < n; k++) {
    await send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [pt] });
    await send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] }); await sleep(90); } };
  let sr = await evalJS(`(() => { const r = document.getElementById("pl-stage").getBoundingClientRect(); return { l: r.left, t: r.top, w: r.width, h: r.height }; })()`);
  await evalJS(`document.getElementById("pl-video").flipbook.pause(); document.getElementById("pl-first").click(); document.querySelector('#pl-step [data-step="1h"]').click()`);
  await tapAt({ x: sr.l + sr.w * 0.85, y: sr.t + sr.h / 2 }, 2); await sleep(400);
  const posDouble = await evalJS(`document.getElementById("pl-pos").textContent`);
  check("double-tapping the right side jumps an hour, still paused", posDouble.startsWith("2 /") && await evalJS(`document.getElementById("pl-video").flipbook.paused`), posDouble);
  await send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: [{ x: sr.l + sr.w / 2, y: sr.t + sr.h / 2 }] });
  await sleep(700);
  const held = await evalJS(`[document.getElementById("pl-video").flipbook.playbackRate, !document.getElementById("pl-video").flipbook.paused, document.getElementById("pl-fast").classList.contains("show")]`);
  await send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] }); await sleep(200);
  const let_go = await evalJS(`[document.getElementById("pl-video").flipbook.playbackRate, document.getElementById("pl-video").flipbook.paused]`);
  check("holding plays 2× until let go", held[0] === 2 && held[1] && held[2] && let_go[0] === 1 && let_go[1], JSON.stringify([held, let_go]));
  await evalJS(`document.querySelector('#pl-seg [data-r="all"]').click()`); await sleep(300);
  check("the ranges pick All", await evalJS(`document.querySelector('#pl-seg [data-r="all"]').getAttribute("aria-checked") === "true"`));
  // The control board: the stretch, speed (sticks to tens when close), what a save gives.
  const setSpeed = (v) => evalJS(`(() => { const s = document.getElementById("pl-speed"); s.value = ${v}; s.dispatchEvent(new Event("input")); return [s.value, document.getElementById("pb-speed").textContent, document.getElementById("pl-video").flipbook.playbackRate]; })()`);
  const snapped = await setSpeed(29), kept = await setSpeed(34);
  const board = await evalJS(`[document.getElementById("pb-from").textContent, document.getElementById("pb-to").textContent, document.getElementById("pb-len").textContent, document.getElementById("pb-size").textContent]`);
  check("speed sticks to tens, and plays at it", JSON.stringify(snapped) === JSON.stringify(["30", "30/s", 3]) && kept[0] === "34" && kept[1] === "34/s", JSON.stringify([snapped, kept]));
  check("the board shows the stretch and the clip", /^[A-Z][a-z]{2} \d+ [A-Z][a-z]{2} 08:00$/.test(board[0]) && /^[A-Z][a-z]{2} \d+ [A-Z][a-z]{2} 10:00$/.test(board[1]) && board[2] === `${(9 / 34).toFixed(1)} s` && /^9 photos.*MB$/.test(board[3]), JSON.stringify(board));
  const arch = await evalJS(`(() => { const a = document.getElementById("pl-archive"); return [a.hidden, a.getAttribute("href")]; })()`);
  check("Open in archive links the same stretch", !arch[0] && /^https:\/\/archive\.example\/timelapse\?from=\d{8}-\d{6}&to=\d{8}-\d{6}$/.test(arch[1]), JSON.stringify(arch));
  // Save video: made in the browser (WebCodecs), named by its dates and speed.
  await evalJS(`(() => { window.__dl = null; const click = HTMLAnchorElement.prototype.click;
    HTMLAnchorElement.prototype.click = function () { if (this.download) { window.__dl = this.download; HTMLAnchorElement.prototype.click = click; } else click.call(this); };
    document.getElementById("pl-save").click(); })()`);
  for (let i = 0; i < 60 && !(await evalJS(`window.__dl`)) && !/couldn|can't/i.test(await evalJS(`document.getElementById("toast")?.textContent || ""`)); i++) await sleep(150);
  const savedAs = (await evalJS(`window.__dl`)) || (await evalJS(`document.getElementById("toast")?.textContent || ""`));
  check("Save video makes the stretch at that speed (or says the browser can't)", /^timelapse-\d{8}-\d{4}-\d{8}-\d{4}-34fps\.mp4$/.test(savedAs) || /can.t (make|encode)/.test(savedAs), savedAs);
  await setSpeed(10);
  await evalJS(`document.getElementById("pl-frame").click(); document.getElementById("pl-frame").click()`);
  // A hidden tab lets go of its pictures (and downloads), and gets them back at the same one.
  const setHidden = (h) => evalJS(`Object.defineProperty(document, "hidden", { configurable: true, get: () => ${h} }); document.dispatchEvent(new Event("visibilitychange"))`);
  await evalJS(`document.getElementById("pl-video").flipbook.pause()`); await keyLb("ArrowRight"); await sleep(300);
  const posVisible = await evalJS(`document.getElementById("pl-pos").textContent`);
  await setHidden(true); await sleep(200);
  const released = await evalJS(`document.getElementById("pl-video").flipbook.pictures === 0`);
  await setHidden(false);
  for (let i = 0; i < 30 && !(await evalJS(`document.getElementById("pl-video").flipbook.readyState >= 2`)); i++) await sleep(150);
  check("a hidden player lets go of its pictures, and resumes at the same frame", released && (await evalJS(`document.getElementById("pl-pos").textContent`)) === posVisible,
    `${posVisible} → ${await evalJS(`document.getElementById("pl-pos").textContent`)}`);
  // Framing in the player, as on the live view: Frame and draw a box; then a
  // drag pans instead of scrubbing; the chip goes back to the whole picture.
  const plScale = () => evalJS(`(() => { const m = getComputedStyle(document.getElementById("pl-video")).transform; return m === "none" ? 1 : new DOMMatrix(m).a; })()`);
  await evalJS(`document.getElementById("pl-frame").click()`);
  let st = await evalJS(`(() => { const r = document.getElementById("pl-stage").getBoundingClientRect(); return { x: r.left, y: r.top, w: r.width, h: r.height }; })()`);
  await touch(Array.from({ length: 8 }, (_, k) => ({ x: st.x + st.w * (0.35 + k * 0.03), y: st.y + st.h * (0.4 + k * 0.03) })));
  await sleep(200);
  check("the player frames a drawn box", (await plScale()) > 1.5 && !(await evalJS(`document.getElementById("pl-frame-chip").hidden`)), `scale ${(await plScale()).toFixed(2)}`);
  const posBefore = await evalJS(`document.getElementById("pl-pos").textContent`);
  const tBefore = await evalJS(`getComputedStyle(document.getElementById("pl-video")).transform`);
  await touch(Array.from({ length: 8 }, (_, k) => ({ x: st.x + st.w * (0.6 - k * 0.04), y: st.y + st.h * 0.5 })));
  await sleep(200);
  check("framed, a drag pans instead of scrubbing", (await evalJS(`document.getElementById("pl-pos").textContent`)) === posBefore
    && (await evalJS(`getComputedStyle(document.getElementById("pl-video")).transform`)) !== tBefore, posBefore);
  await evalJS(`document.getElementById("pl-frame-chip").click()`); await sleep(100);
  check("the chip shows the whole picture again", (await plScale()) === 1);
  await openTab("photos"); await sleep(300);
  check("leaving the tab stops the player", (await path()) === "/photos" && await evalJS(`document.getElementById("player").hidden && document.getElementById("pl-video").flipbook.duration === 0`), await path());
  // Days fold away and stay folded after a reload of the list.
  await evalJS(`document.querySelector("#g-body .day-toggle").click()`);
  const foldedGrid = () => evalJS(`document.querySelector("#g-body .day .grid").offsetHeight`);
  check("a day folds away", (await foldedGrid()) === 0 && (await evalJS(`document.querySelector("#g-body .day-toggle").getAttribute("aria-expanded")`)) === "false");
  await evalJS(`document.querySelector('[data-filter="fav"]').click(); document.querySelector('[data-filter="all"]').click()`);
  check("folded days are remembered", (await foldedGrid()) === 0);
  await evalJS(`document.querySelector("#g-body .day-toggle").click()`);
  check("and unfold", (await foldedGrid()) > 0);
  // The Live tab's latest photos open in the viewer.
  await openTab("live");
  await evalJS(`document.querySelector("#latest a").click()`);
  await sleep(200);
  check("latest photo opens in the viewer, at its own address", (await path()).startsWith("/photo/") && (await lbTitle()) !== null
    && await evalJS(`document.body.dataset.tab === "live"`), await path());
  await keyLb("Delete");
  check("viewer delete asks in a dialog", await evalJS(`!document.getElementById("lb-confirm").hidden && document.getElementById("lb-confirm-img").src.includes("/thumbs/")`));
  await keyLb("Escape");
  check("Escape closes only the dialog", await evalJS(`document.getElementById("lb-confirm").hidden && !document.getElementById("lb").hidden`));
  await evalJS(`document.getElementById("lb-close").click()`);
  // The schedule's editor: on the Timelapse tab (folded), and reached from Settings › Schedule.
  await reloadAt("/settings");
  const schedSum = await evalJS(`document.getElementById("sum-schedule").textContent`);
  await evalJS(`document.getElementById("sched-link").click()`); await sleep(500);
  check("Settings › Schedule opens the schedule on the Timelapse tab", /\d\d:\d\d–\d\d:\d\d/.test(schedSum) && (await path()).startsWith("/timelapse") &&
    await evalJS(`!document.getElementById("tl-setup").hidden && document.querySelectorAll("#periods > *").length > 0`), `${schedSum} · ${await path()}`);
  // Plantings: Settings › Days, then a planting with its Day N everywhere.
  await reloadAt("/settings/days");
  check("Settings › Days: when a new day starts", await evalJS(`!document.querySelector('[data-page="days"]').hidden && document.getElementById("days-start").value === "00:00" &&
    document.querySelectorAll("#days-rows .day-picks button").length >= 2`));
  await reloadAt("/timelapse/all");
  check("no planting yet: the line offers one", (await evalJS(`document.getElementById("tl-planting").textContent`)).includes("Start a planting"), await evalJS(`document.getElementById("tl-planting").textContent`));
  const older = await evalJS(`(() => { const d = new Date(Date.now() - 2 * 86400000); return d.getFullYear() + "-" + String(d.getMonth() + 1).padStart(2, "0") + "-" + String(d.getDate()).padStart(2, "0"); })()`);
  await evalJS(`document.getElementById("tl-planting").click()`);
  await evalJS(`(() => { const i = document.getElementById("gs-day1"); i.value = "${older}"; i.dispatchEvent(new Event("input")); document.getElementById("gs-name").value = "Basil"; })()`);
  const todayIs = await evalJS(`document.getElementById("gs-today").textContent`);
  await evalJS(`document.getElementById("gs-save").click()`);
  for (let i = 0; i < 20 && !(await evalJS(`document.getElementById("tl-planting").textContent`)).includes("Basil"); i++) await sleep(150);
  check("starting a planting: today is its Day 3", todayIs === "Day 3" && (await evalJS(`document.getElementById("tl-planting").textContent`)).includes("Day 3"), `${todayIs} · ${await evalJS(`document.getElementById("tl-planting").textContent`)}`);
  check("This planting is a range", await evalJS(`!document.getElementById("pl-seg-planting").hidden`));
  await openTab("photos"); await sleep(300);
  const ages = await evalJS(`[...document.querySelectorAll("#g-body .day-age")].map((e) => e.textContent)`);
  check("each day in the gallery says its Day", JSON.stringify(ages) === JSON.stringify(["Day 2", "Day 1"]), JSON.stringify(ages));
  await evalJS(`document.querySelector("#g-body .tile").click()`); await sleep(500);
  check("the viewer's stamp has the Day", /^\d{4}-\d\d-\d\d \d\d:\d\d  Day 2$/.test(await evalJS(`document.getElementById("lb-stamp").dataset.text`)), await evalJS(`document.getElementById("lb-stamp").dataset.text`));
  await keyLb("Escape"); await sleep(200);
  // The server numbers the days: the frames carry Day and planting, the player only shows them.
  const frameDays = await evalJS(`fetch("/api/timelapse?from=0").then((r) => r.json()).then((v) => v.frames.map((f) => f[3] + "/" + f[4]))`);
  check("timelapse frames carry the server's Day and planting", frameDays.length > 0 && frameDays.every((d) => /^[12]\/1$/.test(d)), JSON.stringify(frameDays));
  // − moves Day 1 a day later (today is Day 2); End keeps it in the history.
  await openTab("timelapse"); await sleep(300);
  await evalJS(`document.getElementById("tl-planting").click(); document.getElementById("gs-minus").click()`);
  check("− / + move Day 1", (await evalJS(`document.getElementById("gs-today").textContent`)) === "Day 2", await evalJS(`document.getElementById("gs-today").textContent`));
  await evalJS(`document.getElementById("gs-end").click()`);
  for (let i = 0; i < 20 && !(await evalJS(`document.getElementById("tl-planting").textContent`)).includes("Start a planting"); i++) await sleep(150);
  await evalJS(`document.getElementById("tl-planting").click()`);
  check("ending a planting keeps it among the earlier ones", (await evalJS(`document.getElementById("gs-hist").textContent`)).includes("Basil"), await evalJS(`document.getElementById("gs-hist").textContent`));
  await evalJS(`document.getElementById("gs-cancel").click()`);
  // Last: a pinch on the grid resizes it, not the page. (Last, because Chrome's
  // emulated touch screen sends no more touches after a two-finger gesture
  // and a page load: a test-browser quirk, not the dashboard's.)
  await evalJS(`location.href = "/photos"`); await sleep(2500);
  const perRow = () => evalJS(`getComputedStyle(document.querySelector("#g-body .grid")).gridTemplateColumns.split(" ").length`);
  const pinchGrid = async (from, to) => {
    const g = await evalJS(`(() => { const r = document.getElementById("g-body").getBoundingClientRect(); return { x: r.left + r.width / 2, y: Math.max(r.top, 0) + Math.min(200, r.height / 2) }; })()`);
    const pts = (d) => [{ x: g.x - d, y: g.y, id: 0 }, { x: g.x + d, y: g.y, id: 1 }];
    await send("Input.dispatchTouchEvent", { type: "touchStart", touchPoints: pts(from) });
    for (let k = 1; k <= 8; k++) { await send("Input.dispatchTouchEvent", { type: "touchMove", touchPoints: pts(from + ((to - from) * k) / 8) }); await sleep(30); }
    // Lift one finger, then the other (ending both at once leaves Chrome's
    // emulated touch screen thinking a finger is still down).
    await send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [pts(to)[0]] });
    await send("Input.dispatchTouchEvent", { type: "touchEnd", touchPoints: [] }); await sleep(200);
  };
  const rows0 = await perRow();
  await pinchGrid(40, 90); // fingers apart: bigger
  const rowsBig = await perRow();
  await pinchGrid(100, 25); // together: denser
  const rowsDense = await perRow();
  const pageZoom = await evalJS(`visualViewport.scale`);
  check("a pinch resizes the grid, not the page", rows0 === 4 && rowsBig < 4 && rowsDense > rowsBig && pageZoom === 1, `${rows0} → ${rowsBig} → ${rowsDense} a row, page zoom ${pageZoom}`);
  check("dense grids hide the time", rowsDense < 6 || await evalJS(`getComputedStyle(document.querySelector("#g-body .tile .t-time")).display === "none"`));
  await pinchGrid(25, 25 * rowsDense / 4); // back to 4 a row
  check("pinching back; a pinch never selects", (await perRow()) === 4 && !(await evalJS(`document.body.classList.contains("selecting")`)), `${await perRow()} a row`);
  // The photo viewer: a pinch zooms the photo (not the page), one finger then
  // pans it instead of changing photo, a tap zooms back out, and swiping works again.
  await touch([await tileAt(0)]); await sleep(500);
  const vTitle = await lbTitle();
  const scale = () => evalJS(`new DOMMatrix(getComputedStyle(document.getElementById("lb-img")).transform).a`);
  const shift = () => evalJS(`new DOMMatrix(getComputedStyle(document.getElementById("lb-img")).transform).e`);
  await pinchGrid(20, 160);
  const zoomed = await scale();
  check("a pinch zooms the photo, not the page", zoomed >= 3.9 && (await evalJS(`visualViewport.scale`)) === 1 && (await lbTitle()) === vTitle,
    `scale ${zoomed}, page zoom ${await evalJS(`visualViewport.scale`)}, ${await lbTitle()}`);
  const e0 = await shift();
  await touch(Array.from({ length: 8 }, (_, k) => ({ x: 120 + k * 20, y: 300 })));
  await sleep(300);
  check("zoomed, a drag pans instead of changing photo", (await lbTitle()) === vTitle && (await shift()) > e0 && (await scale()) === zoomed, `${e0} → ${await shift()}, ${await lbTitle()}`);
  await touch([{ x: 200, y: 300 }]); await sleep(200);
  check("a tap zooms back out", (await scale()) === 1, `scale ${await scale()}`);
  await touch(Array.from({ length: 8 }, (_, k) => ({ x: 330 - k * 30, y: 300 }))); await sleep(400);
  check("then swiping changes photo again", (await lbTitle()) !== vTitle, `${vTitle} → ${await lbTitle()}`);

  // Focus assist: a box move the camera did not get says so on the box, and is
  // tried again until it is saved.
  await reloadAt("/");
  await evalJS(`window.__fail = true; window.__f0 = window.fetch; window.fetch = (u, o) => window.__fail && String(u).includes("/api/settings") && o?.method === "PATCH" ? Promise.resolve(new Response(JSON.stringify({ error: "camera unreachable" }), { status: 503 })) : window.__f0(u, o)`);
  await evalJS(`document.getElementById("btn-focus").click()`); await sleep(500);
  // A tap at 20% of the picture (drawn with object-fit: contain), clear of the buttons on it.
  const pr = await evalJS(`(() => {
    const p = document.getElementById("poster"), r = p.getBoundingClientRect(), s = Math.min(r.width / p.naturalWidth, r.height / p.naturalHeight);
    const x = r.left + (r.width - p.naturalWidth * s) / 2 + p.naturalWidth * s * 0.2, y = r.top + (r.height - p.naturalHeight * s) / 2 + p.naturalHeight * s * 0.2;
    return { x, y, shown: !p.hidden, button: !!document.elementFromPoint(x, y)?.closest("button, a") };
  })()`);
  // A mouse tap (the same Pointer Events path): at this point of the run, emulated touches do not reach the page.
  for (const type of ["mousePressed", "mouseReleased"]) await send("Input.dispatchMouseEvent", { type, x: pr.x, y: pr.y, button: "left", clickCount: 1 });
  await sleep(300);
  const unsaved = () => evalJS(`document.getElementById("focus-marker").classList.contains("unsaved") && getComputedStyle(document.getElementById("focus-unsaved")).display !== "none" ? document.getElementById("focus-unsaved").textContent : ""`);
  const note = await unsaved();
  check("a box move that fails shows Not saved on the box", pr.shown && !pr.button && note.startsWith("Not saved"), JSON.stringify([pr, note]));
  await evalJS(`window.__fail = false`);
  let cleared = false;
  for (let i = 0; i < 30 && !cleared; i++) { await sleep(100); cleared = (await unsaved()) === ""; }
  const spot = await serverValue("focus.spot");
  check("it is tried again: once saved the note goes", cleared && Math.abs(spot.x - 0.2) < 0.05 && Math.abs(spot.y - 0.2) < 0.05, JSON.stringify(spot));
  await evalJS(`window.fetch = window.__f0; document.getElementById("btn-focus").click()`);
  ws.close();
} finally {
  await stopChrome(chrome, profile);
}
console.log(failures ? `${failures} FAILED` : "all touch tests passed");
process.exit(failures ? 1 : 0);
