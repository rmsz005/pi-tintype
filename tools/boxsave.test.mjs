// Unit tests of the focus box's saver: node --test tools/boxsave.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { latestSaver } from "../web/js/boxsave.js";

// Saves that end only when the test says so, and a clock the test moves.
const manual = (delays = [10, 20]) => {
  const started = [], ends = [], states = [], planned = [];
  const save = (item) => new Promise((ok, fail) => { started.push(item); ends.push({ ok, fail }); });
  const later = (fn, ms) => { const p = { fn, ms, cancelled: false }; planned.push(p); return () => { p.cancelled = true; }; };
  const s = latestSaver(save, (st) => states.push(st), { delays, later });
  const tick = () => new Promise((r) => setImmediate(r));
  const fire = () => { const p = planned.find((x) => !x.cancelled && !x.fired); p.fired = true; p.fn(); return p.ms; };
  return { s, started, ends, states, planned, tick, fire };
};

test("a save that works says saved", async () => {
  const { s, started, ends, states, tick } = manual();
  s.want("a");
  ends[0].ok();
  await tick();
  assert.deepEqual(started, ["a"]);
  assert.deepEqual(states, ["saving", "saved"]);
});

test("a failed save says so and tries again, then gives up", async () => {
  const { s, started, ends, states, tick, fire } = manual([10, 20]);
  s.want("a");
  ends[0].fail(new Error("offline"));
  await tick();
  assert.equal(states.at(-1), "retrying");
  assert.equal(fire(), 10);
  ends[1].fail(new Error("offline"));
  await tick();
  assert.equal(fire(), 20);
  ends[2].fail(new Error("offline"));
  await tick();
  assert.deepEqual(started, ["a", "a", "a"]);
  assert.equal(states.at(-1), "failed");
});

test("a try again that works clears the note", async () => {
  const { s, ends, states, tick, fire } = manual();
  s.want("a");
  ends[0].fail(new Error("offline"));
  await tick();
  fire();
  ends[1].ok();
  await tick();
  assert.equal(states.at(-1), "saved");
});

test("while a save runs only the newest box waits", async () => {
  const { s, started, ends, states, tick } = manual();
  s.want("a");
  s.want("b");
  s.want("c");
  ends[0].ok();
  await tick();
  assert.deepEqual(started, ["a", "c"]);
  assert.notEqual(states.at(-1), "saved"); // c is not saved yet
  ends[1].ok();
  await tick();
  assert.equal(states.at(-1), "saved");
});

test("a new box replaces the one waiting to try again", async () => {
  const { s, started, ends, planned, tick } = manual();
  s.want("a");
  ends[0].fail(new Error("offline"));
  await tick();
  s.want("b");
  assert.equal(planned[0].cancelled, true);
  assert.deepEqual(started, ["a", "b"]);
});

test("a failed save with a newer box waiting saves the newer box at once", async () => {
  const { s, started, ends, planned, tick } = manual();
  s.want("a");
  s.want("b");
  ends[0].fail(new Error("offline"));
  await tick();
  assert.deepEqual(started, ["a", "b"]);
  assert.equal(planned.length, 0);
});
