// The Save bar and its confirmation. Settings edits only go to the Pi from
// here: the bar (on the Timelapse and Settings tabs) shows how many edits are
// waiting, and the tabs holding them carry a dot; Save opens a dialog listing
// them; confirming sends them as one change, then reports what the Pi said
// (saved, applied by each part) and reads the settings back to verify.
import { $ } from "./dom.js";
import { on } from "./bus.js";
import { pendingChanges, saveDraft, discardDraft, verifySaved, undoChange, effective, draftPaths } from "./settings.js";

let busy = false;

on("draft", (n) => {
  $("save-btn").disabled = n === 0;
  $("save-btn").textContent = n ? `Review & save (${n})` : "Review & save";
  $("save-discard").hidden = n === 0;
  $("save-status").textContent = n ? `${n} unsaved change${n > 1 ? "s" : ""}` : "All changes saved";
  $("savebar").classList.toggle("dirty", n > 0);
  // A dot on each tab holding unsaved edits: the schedule is on Timelapse, the rest on Settings.
  const paths = draftPaths(), sched = (p) => p === "periods" || p === "defaultProfile";
  document.querySelector('nav [data-tab="timelapse"] .unsaved-dot').hidden = !paths.some(sched);
  document.querySelector('nav [data-tab="settings"] .unsaved-dot').hidden = !paths.some((p) => !sched(p));
});

$("save-discard").onclick = () => discardDraft();
$("save-btn").onclick = openDialog;
$("save-cancel").onclick = closeDialog;
document.addEventListener("keydown", (e) => { if (e.key === "Escape" && !$("save-dlg").hidden) closeDialog(); });

function openDialog() {
  const changes = pendingChanges();
  if (!changes.length) return;
  $("save-title").textContent = `Save ${changes.length} change${changes.length > 1 ? "s" : ""}?`;
  $("save-list").innerHTML = "";
  for (const c of changes) {
    const li = document.createElement("li");
    li.innerHTML = `<b></b> <span class="old"></span> → <span class="new"></span>`;
    li.querySelector("b").textContent = `${c.label}:`;
    li.querySelector(".old").textContent = c.old;
    li.querySelector(".new").textContent = c.new;
    if (c.changedElsewhere) li.insertAdjacentHTML("beforeend", ` <span class="warn">(changed on another device since your edit)</span>`);
    $("save-list").appendChild(li);
  }
  $("save-result").innerHTML = "";
  $("save-confirm").hidden = false;
  $("save-confirm").disabled = false;
  $("save-confirm").textContent = "Save";
  $("save-cancel").textContent = "Cancel";
  $("save-undo").hidden = true;
  $("save-dlg").hidden = false;
  $("save-confirm").onclick = () => confirm(changes);
  $("save-confirm").focus();
}

function closeDialog() {
  if (busy) return;
  $("save-dlg").hidden = true;
}

function line(ok, text) {
  const div = document.createElement("div");
  div.className = ok ? "ok" : "bad";
  div.textContent = `${ok ? "✓" : "✗"} ${text}`;
  $("save-result").appendChild(div);
}

async function confirm(changes) {
  busy = true;
  $("save-confirm").disabled = true;
  $("save-confirm").textContent = "Saving…";
  $("save-cancel").disabled = true;
  const sent = changes.map((c) => ({ path: c.path, value: effective(c.path) }));
  try {
    const v = await saveDraft();
    line(true, v.change ? `Saved on the Pi (change #${v.change.id})` : "Saved on the Pi (nothing was different)");
    // How each part applied it; only the parts these changes concern.
    const touchesSchedule = changes.some((c) => c.path === "periods" || c.path === "defaultProfile");
    for (const a of v.applied || []) {
      if (a.name === "timelapse" && !touchesSchedule) continue;
      const what = a.name === "camera" ? "Applied to the camera" : a.name === "timelapse" ? "Timelapse schedule updated" : `Applied: ${a.name}`;
      line(!a.error, a.error ? `${what}: ${a.error}` : what);
    }
    const wrong = await verifySaved(sent);
    line(!wrong.length, wrong.length ? `Read back from the Pi: ${wrong.map((w) => w.path).join(", ")} differ` : "Read back from the Pi: every value is as saved");
    if (v.change) {
      $("save-undo").hidden = false;
      $("save-undo").onclick = async () => { $("save-dlg").hidden = true; await undoChange(v.change.id); };
    }
    $("save-confirm").hidden = true;
    $("save-cancel").textContent = "Close";
  } catch (e) {
    line(false, `Not saved: ${e.message}. Your edits are kept; fix them and save again.`);
    $("save-confirm").textContent = "Save";
    $("save-confirm").disabled = false;
  } finally {
    busy = false;
    $("save-cancel").disabled = false;
  }
}
