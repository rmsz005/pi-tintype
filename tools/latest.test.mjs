// Unit tests of the focus picture's loader: node --test tools/latest.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { latestLoader } from "../web/js/latest.js";

// A load that finishes only when the test says so.
const manual = () => {
  const started = [], finish = [];
  const l = latestLoader((item, done) => { started.push(item); finish.push(done); });
  return { l, started, finish };
};

test("an idle loader loads at once", () => {
  const { l, started } = manual();
  l.want(1);
  assert.deepEqual(started, [1]);
});

test("a new item never cancels the load in progress", () => {
  const { l, started } = manual();
  l.want(1);
  l.want(2);
  assert.deepEqual(started, [1]);
});

test("while busy only the newest item waits, and it loads next", () => {
  const { l, started, finish } = manual();
  l.want(1);
  l.want(2);
  l.want(3);
  finish[0]();
  assert.deepEqual(started, [1, 3]);
  finish[1]();
  assert.deepEqual(started, [1, 3]);
  l.want(4);
  assert.deepEqual(started, [1, 3, 4]);
});

test("readings faster than pictures still show pictures", () => {
  // One reading per tick, each picture takes two ticks: half of them load.
  const { l, started, finish } = manual();
  for (let seq = 1; seq <= 10; seq++) {
    l.want(seq);
    if (seq % 2 === 0) finish[finish.length - 1]();
  }
  assert.deepEqual(started, [1, 2, 4, 6, 8, 10]);
});

test("done twice counts once", () => {
  const { l, started, finish } = manual();
  l.want(1);
  l.want(2);
  finish[0]();
  finish[0]();
  l.want(3);
  assert.deepEqual(started, [1, 2]);
});

test("reset forgets the load and the waiting item", () => {
  const { l, started, finish } = manual();
  l.want(1);
  l.want(2);
  l.reset();
  finish[0](); // the old load ends late: nothing follows
  assert.deepEqual(started, [1]);
  l.want(3);
  assert.deepEqual(started, [1, 3]);
});
