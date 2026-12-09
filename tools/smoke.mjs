// Post-deploy smoke test: loads the dashboard in headless Chrome and fails on
// any JavaScript exception or console error (syntax checks can't catch runtime
// errors, e.g. an API that only exists on HTTPS pages), then does the same on the timelapse player.
//   node tools/smoke.mjs http://pi:8080/
// A camera with a login token: TINTYPE_TOKEN=... node tools/smoke.mjs ...
import { spawn } from "node:child_process";
import { mkdtempSync } from "node:fs";
import { chromePath as findChrome, chromeFlags, stopChrome, useToken } from "./chrome.mjs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const url = process.argv[2] || "http://pi:8080/";
const chromePath = findChrome();
const port = 9400 + Math.floor(Math.random() * 500);
const profile = mkdtempSync(join(tmpdir(), "tintype-smoke-"));
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
// The Pi redirects to HTTPS with its own local certificate authority, which
// the machine running this needn't trust: it's a check of our own device.
const chrome = spawn(chromePath, ["--headless=new", ...chromeFlags(), "--password-store=basic", "--ignore-certificate-errors", `--remote-debugging-port=${port}`, `--user-data-dir=${profile}`, "about:blank"], { stdio: "ignore", detached: true });
const problems = [];
try {
  let target;
  for (let i = 0; i < 120 && !target; i++) { // up to 30 s: a cold CI runner starts Chrome slowly
    await sleep(250);
    target = await fetch(`http://127.0.0.1:${port}/json`).then((r) => r.json()).then((l) => l.find((t) => t.type === "page")).catch(() => null);
  }
  const ws = new WebSocket(target.webSocketDebuggerUrl);
  let id = 0;
  const pending = new Map();
  ws.onmessage = (m) => {
    const d = JSON.parse(m.data);
    if (d.method === "Runtime.exceptionThrown") problems.push("exception: " + (d.params.exceptionDetails.exception?.description || d.params.exceptionDetails.text).split("\n")[0]);
    if (d.method === "Runtime.consoleAPICalled" && d.params.type === "error") problems.push("console.error: " + d.params.args.map((a) => a.value ?? a.description).join(" "));
    pending.get(d.id)?.(d.result);
  };
  await new Promise((r) => (ws.onopen = r));
  const send = (method, params = {}) => new Promise((r) => { pending.set(++id, r); ws.send(JSON.stringify({ id, method, params })); });
  await send("Runtime.enable");
  await useToken(url, send);
  // A Pi Zero just after a restart can take several seconds: each check waits up to 15 s.
  const settles = async (expression) => {
    for (let t = 0; t < 30; t++) {
      await sleep(500);
      // No result while the page is still navigating (its context is gone): try again.
      if ((await send("Runtime.evaluate", { expression, awaitPromise: true, returnByValue: true }))?.result?.value) return true;
    }
    return false;
  };
  await send("Page.navigate", { url });
  // The page must have rendered its own state, i.e. its script ran to the end.
  if (!(await settles(`document.getElementById("dash-chip").textContent.includes("open") && !document.getElementById("dash-chip").textContent.startsWith("–")`)))
    problems.push("dashboard did not finish loading (state never rendered)");
  // The timelapse player draws the Pi's move markers on its strip: as many as the Pi lists (none from an older Pi).
  await send("Page.navigate", { url: new URL("timelapse/all", url).href });
  if (!(await settles(`fetch("/api/timelapse?from=0").then((r) => r.json()).then((d) => (d.moves || []).length === document.querySelectorAll("#pl-moves .mv").length || !document.getElementById("player") || document.getElementById("player").hidden)`)))
    problems.push("the player's strip does not show the Pi's move markers");
  ws.close();
} catch (e) {
  problems.push("smoke test could not run: " + e.message);
} finally {
  await stopChrome(chrome, profile);
}
if (problems.length) {
  console.error("SMOKE TEST FAILED\n  " + problems.join("\n  "));
  process.exit(1);
}
console.log("smoke test passed: dashboard loads with no JavaScript errors");
