// Every request to tintype goes through req(): it identifies this dashboard,
// says what it is doing, and always times out, so a weak link can never leave
// calls hanging.
import { emit } from "./bus.js";

// This page load's dashboard id (a fresh one per load).
// crypto.randomUUID() only exists on HTTPS/localhost pages; this page is plain
// HTTP on the LAN, so build the id from getRandomValues (available everywhere).
export const DASH_ID = [...crypto.getRandomValues(new Uint8Array(12))].map((b) => b.toString(16).padStart(2, "0")).join("");

// What this dashboard is doing ("idle", "live", "focus", "live+focus"); set by main.js.
let activity = () => "idle";
export const setActivitySource = (fn) => { activity = fn; };

// signal (optional) lets the caller cancel the request too.
export async function req(method, url, body, timeoutMs = 10000, signal = null) {
  const headers = { "X-Dashboard-Id": DASH_ID, "X-Dashboard-Activity": activity() };
  // On every change, also without a body: the server refuses changes without it.
  if (method !== "GET") headers["Content-Type"] = "application/json";
  const res = await fetch(url, { method, headers, body: body ? JSON.stringify(body) : undefined, signal: anySignal([AbortSignal.timeout(timeoutMs), signal]) });
  const data = await res.json().catch(() => ({}));
  if (res.status === 410 && data.stopped) { emit("stopped"); throw new Error(data.error); }
  // The camera has a login token: log in, then come back here.
  if (res.status === 401 && data.error === "login needed") {
    location.href = `/login?next=${encodeURIComponent(location.pathname + location.search)}`;
    throw new Error(data.error);
  }
  if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
  return data;
}

// The first of several abort signals (AbortSignal.any is too new for some phones).
function anySignal(signals) {
  signals = signals.filter(Boolean);
  if (signals.length === 1) return signals[0];
  const c = new AbortController();
  for (const s of signals) {
    if (s.aborted) { c.abort(); break; }
    s.addEventListener("abort", () => c.abort(), { once: true });
  }
  return c.signal;
}
