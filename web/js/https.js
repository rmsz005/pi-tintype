// HTTPS (ADR 0018): tintype serves the dashboard over HTTPS too, with a
// certificate from its own certificate authority, which each device trusts
// once (Settings › Secure connection). Browsers keep some things to secure
// pages, like copying a photo; so a page opened over plain HTTP checks
// whether this device already trusts the secure address, and moves there,
// unless HTTPS is off on this device: encrypting costs the Pi Zero's CPU
// (about 0.2 s per MB sent: two thirds of it while a timelapse downloads),
// so a device that doesn't need it (Copy does) can stay on plain HTTP.
// The choice lives with the HTTP address (the one that decides to move).
import { $ } from "./dom.js";
import { req } from "./api.js";
import { on } from "./bus.js";

let info = {}; // {port, ca} when the Pi serves HTTPS
const secure = window.isSecureContext;
const httpsURL = () => `https://${location.hostname}${info.port && info.port !== 443 ? `:${info.port}` : ""}/`;
const httpURL = () => `http://${location.hostname}${info.httpPort && info.httpPort !== 80 ? `:${info.httpPort}` : ""}`;
const here = () => location.pathname + location.search;

// HTTPS on this device: kept by the HTTP page; "?https=off" brings the choice
// over from an HTTPS page.
const KEY = "tintype.https";
function httpsWanted() {
  if (location.protocol === "http:" && new URLSearchParams(location.search).get("https") === "off") {
    try { localStorage.setItem(KEY, "off"); } catch {}
    const u = new URL(location.href); u.searchParams.delete("https"); history.replaceState(history.state, "", u.pathname + u.search);
  }
  try { return localStorage.getItem(KEY) !== "off"; } catch { return true; }
}
function setHttps(on) {
  if (on) {
    try { localStorage.removeItem(KEY); } catch {}
    location.href = httpsURL().slice(0, -1) + here();
  } else {
    const u = new URL(httpURL() + here()); u.searchParams.set("https", "off"); location.href = u.href;
  }
}

async function start() {
  const wanted = httpsWanted();
  try { info = await req("GET", "/api/https"); } catch { return; }
  render();
  if (secure || !info.port || location.protocol !== "http:" || !wanted) return;
  // A request the browser only completes if it trusts the certificate.
  const ctl = new AbortController(), timer = setTimeout(() => ctl.abort(), 4000);
  try {
    await fetch(`${httpsURL()}api/https`, { mode: "no-cors", cache: "no-store", signal: ctl.signal });
    location.replace(httpsURL().slice(0, -1) + location.pathname + location.search);
  } catch {} finally { clearTimeout(timer); }
}

// ---- Settings › Secure connection ----

function guessOS() {
  const ua = navigator.userAgent;
  if (/iPhone|iPad|iPod/.test(ua) || (/Macintosh/.test(ua) && navigator.maxTouchPoints > 1)) return "ios";
  if (/Android/.test(ua)) return "android";
  if (/Windows/.test(ua)) return "windows";
  return "mac";
}
let os = guessOS();

function render() {
  const ca = info.ca || "tintype local CA";
  const off = location.protocol === "http:" && !httpsWanted();
  $("sum-secure").textContent = !info.port ? "off" : secure ? "on · this device trusts it" : off ? "off on this device" : "not set up on this device";
  $("secure-toggle").hidden = !info.port;
  $("secure-use").checked = secure;
  $("secure-toggle-hint").textContent = secure
    ? "On: the dashboard is encrypted, and Copy works. Encrypting costs the Pi's CPU: about two thirds of it while a timelapse downloads. Turn it off on a device that doesn't need Copy."
    : off ? "Off on this device: plain HTTP, no encryption cost on the Pi, but no Copy. Turn it on to use the secure address (set this device up below first)."
      : "Turning it on moves this device to the secure address (set it up below first).";
  const state = $("secure-state");
  state.className = `secure-state${secure ? " ok" : ""}`;
  if (!info.port) {
    state.textContent = "HTTPS is off on the Pi.";
    $("secure-setup").hidden = true;
    $("secure-note").textContent = "";
    return;
  }
  state.textContent = secure
    ? "✓ This dashboard is on a secure connection: copying photos works."
    : "This dashboard is on plain HTTP. Browsers keep some things to secure pages, like copying a photo. Set this device up once:";
  $("secure-setup").hidden = secure;
  // The owner's own certificate (a real domain): trusted everywhere as it is.
  const trusted = info.trusted && location.hostname !== info.trusted ? info.trusted : "";
  $("secure-trusted").hidden = !trusted;
  if (trusted) {
    const url = `https://${trusted}${info.port === 443 ? "" : `:${info.port}`}`;
    $("secure-trusted").innerHTML = `Easiest: <b>${url}</b> works on any device as it is, nothing to install (it has a publicly trusted certificate). Install the app from there.<br><a class="btn" href="${url}${location.pathname}${location.search}">Open</a>`;
    if (!secure) state.textContent = "This dashboard is on plain HTTP. Browsers keep some things to secure pages, like copying a photo or installing the app.";
  }
  for (const b of $("secure-os").children) b.setAttribute("aria-pressed", String(b.dataset.os === os));
  const dl = (href, label) => `<br><a class="btn" href="${href}" download>${label}</a>`;
  const open = `Open the secure dashboard: <b>${httpsURL()}</b><br><a class="btn" href="${httpsURL().slice(0, -1)}${location.pathname}${location.search}">Open</a>`;
  const steps = {
    ios: [`In Safari, download the profile.${dl("/tls/tintype.mobileconfig", "Download profile")}`,
      "Open <b>Settings</b>: tap <b>Profile Downloaded</b> at the top, then <b>Install</b>.",
      `Then <b>Settings › General › About › Certificate Trust Settings</b>: turn on <b>${ca}</b>.`, open],
    mac: [`Download the certificate.${dl("/tls/tintype-ca.crt", "Download certificate")}`,
      "Open <b>Keychain Access</b>, click <b>login</b> under Default Keychains on the left (not System Roots: macOS won't add to it), then drag <b>tintype-ca.crt</b> from Downloads into the window.",
      `In Keychain Access, double-click <b>${ca}</b>, open <b>Trust</b>, set <b>When using this certificate</b> to <b>Always Trust</b>, close the window and confirm with your password.`,
      `${open}<br><small>Safari and Chrome use the keychain; Firefox has its own certificates.</small>`],
    android: [`Download the certificate.${dl("/tls/tintype-ca.crt", "Download certificate")}`,
      "<b>Settings › Security › More security settings › Encryption &amp; credentials › Install a certificate › CA certificate</b>, then pick <b>tintype-ca.crt</b>.", open],
    windows: [`Download the certificate.${dl("/tls/tintype-ca.crt", "Download certificate")}`,
      "Open it: <b>Install Certificate…</b>, <b>Current User</b>, then <b>Place all certificates in the following store › Trusted Root Certification Authorities</b>.", open],
  }[os];
  $("secure-steps").innerHTML = steps.map((s) => `<li>${s}</li>`).join("");
  $("secure-note").textContent = `${ca} is tintype's own certificate authority, made on the Pi. It can only vouch for local names and private addresses, so trusting it can't affect any other website. Remove it from the same place to undo.`;
}
$("secure-use").onchange = (e) => setHttps(e.target.checked);
$("secure-os").onclick = (e) => {
  const b = e.target.closest("[data-os]");
  if (b) { os = b.dataset.os; render(); }
};
on("page", (p) => { if (p === "secure") render(); });

start();
