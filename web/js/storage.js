// Settings › Storage: where photos are copied (S3-compatible storage, RFD
// 0010), how far the copies are, the daily check of the bucket, and a Test.
// Where copies go is set on the Pi, not here: keys stay out of the settings.
import { $ } from "./dom.js";
import { hhmm } from "./format.js";
import { on } from "./bus.js";
import { req } from "./api.js";

const when = (t) => {
  if (!t) return "not yet";
  const d = new Date(t * 1000), today = new Date();
  return d.toDateString() === today.toDateString() ? `today ${hhmm(t)}` : `${d.toLocaleDateString()} ${hhmm(t)}`;
};

on("status", (st) => render(st.copies));

function render(c) {
  const state = $("storage-state");
  $("storage-info").hidden = $("storage-test-box").hidden = !c;
  if (!c) {
    state.className = "storage-state";
    state.textContent = "Off: photos are only on the Pi's SD card.";
    $("sum-storage").textContent = "off";
    $("storage-how").innerHTML = "To copy every photo to S3-compatible storage (Garage, MinIO, SeaweedFS, R2, AWS…), set "
      + "<code>AWS_ENDPOINT_URL</code>, <code>AWS_REGION</code>, <code>S3_BUCKET</code>, <code>AWS_ACCESS_KEY_ID</code> and "
      + "<code>AWS_SECRET_ACCESS_KEY</code> in tintype's environment on the Pi (a root-only file), then restart tintype.";
    $("storage-error").hidden = true;
    return;
  }
  $("storage-how").textContent = "";
  const failing = !!c.lastError;
  state.className = `storage-state${failing ? "" : " ok"}`;
  state.textContent = failing ? "Can't copy right now: photos wait on the Pi, nothing is lost."
    : c.waiting ? `Copying: ${c.waiting} photos to go.` : "✓ Every photo is copied.";
  $("sum-storage").textContent = failing ? "can't copy right now" : c.waiting ? `${c.copied} copied · ${c.waiting} waiting` : `${c.copied} copied`;
  $("storage-endpoint").textContent = c.endpoint.replace(/^https?:\/\//, "");
  $("storage-where").textContent = `${c.bucket} · ${c.camera}/`;
  $("storage-copied").textContent = `${c.copied} photos`;
  $("storage-waiting").textContent = String(c.waiting);
  $("storage-last").textContent = when(c.lastCopy);
  $("storage-check").textContent = !c.lastCheck ? "not yet" : `${when(c.lastCheck)} · ${c.checkMissing ? `${c.checkMissing} were missing, copied again` : "all there"}`;
  const err = $("storage-error");
  err.hidden = !failing;
  if (failing) err.textContent = `⚠ Since ${hhmm(c.lastErrorAt)}: ${c.lastError}. Trying again at ${hhmm(c.retryAt)}.`;
}

$("storage-test").onclick = async () => {
  const btn = $("storage-test"), list = $("storage-steps");
  btn.disabled = true;
  list.innerHTML = "<li>Testing…</li>";
  try {
    const r = await req("POST", "/api/storage/test", null, 40000);
    list.innerHTML = "";
    for (const s of r.steps) {
      const li = document.createElement("li");
      li.className = s.ok ? "ok" : "bad";
      li.textContent = `${s.ok ? "✓" : "✗"} ${s.name}${s.detail ? `: ${s.detail}` : ""}`;
      list.append(li);
    }
  } catch (e) {
    list.innerHTML = "";
    const li = document.createElement("li");
    li.className = "bad";
    li.textContent = `✗ ${e.message || e}`;
    list.append(li);
  } finally {
    btn.disabled = false;
  }
};
