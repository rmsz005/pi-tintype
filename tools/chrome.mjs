// Finding Chrome, and stopping the headless Chrome a test started (spawned with detached: true,
// so it leads its own process group): the whole group, helpers included,
// then its throwaway profile. On Linux the helpers outlive the main process
// and keep writing the profile; removing it is best effort and never fails
// a test (it's a temporary folder).
import { existsSync, rmSync } from "node:fs";
import { spawnSync } from "node:child_process";

export async function stopChrome(chrome, profile) {
  const exited = new Promise((r) => (chrome.exitCode !== null ? r() : chrome.once("exit", r)));
  try { process.kill(-chrome.pid, "SIGTERM"); } catch { chrome.kill(); }
  await Promise.race([exited, new Promise((r) => setTimeout(r, 3000))]);
  try { process.kill(-chrome.pid, "SIGKILL"); } catch {} // anything left
  // Linux: the zygote helpers lead process groups of their own; find them by
  // the profile they use.
  spawnSync("pkill", ["-KILL", "-f", `--user-data-dir=${profile}`]);
  await new Promise((r) => setTimeout(r, 200));
  try { rmSync(profile, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 }); } catch {}
}

// A camera with a login token: $TINTYPE_TOKEN. useToken gives
// the browser the login cookie (send: the test's CDP call) and makes the
// test's own fetch calls to the dashboard at url carry the token. Without
// $TINTYPE_TOKEN it does nothing.
export async function useToken(url, send) {
  const token = process.env.TINTYPE_TOKEN;
  if (!token) return;
  const origin = new URL(url).origin, plain = globalThis.fetch;
  globalThis.fetch = (u, o = {}) => new URL(u, url).origin !== origin ? plain(u, o)
    : plain(u, { ...o, headers: { Authorization: `Bearer ${token}`, ...o.headers } });
  await send("Network.setCookie", { name: "tintype_token", value: token, url, httpOnly: true, sameSite: "Strict" });
}

// Where Chrome is: $CHROME, else the usual place on this system.
export function chromePath() {
  if (process.env.CHROME) return process.env.CHROME;
  const candidates = process.platform === "darwin"
    ? ["/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"]
    : ["/usr/bin/google-chrome", "/usr/bin/google-chrome-stable", "/usr/bin/chromium", "/usr/bin/chromium-browser", "/snap/bin/chromium"];
  return candidates.find((p) => existsSync(p)) || candidates[0];
}

// Extra Chrome flags from the environment. CHROME_NO_SANDBOX=1 adds --no-sandbox, for a
// container where Chrome's sandbox can't start (e.g. CI in a container). Off by default.
export function chromeFlags() {
  return process.env.CHROME_NO_SANDBOX === "1" ? ["--no-sandbox"] : [];
}
