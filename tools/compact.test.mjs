// Unit tests of the gallery's Compact selection: node --test tools/compact.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { few } from "../web/js/compact.js";

const mk = (n, profile, start = 0) => Array.from({ length: n }, (_, i) => ({ name: `p${profile}${start + i}`, profile, t: start + i }));
const count = (ps, label) => ps.filter((p) => p.profile === label).length;

test("an empty day gives nothing", () => {
  assert.deepEqual(few([]), []);
});

test("a day with one label gets up to 6 from it", () => {
  assert.equal(few(mk(4, "default")).length, 4);
  assert.equal(few(mk(40, "default")).length, 6);
});

test("3 default and 3 night, by label and not by the clock", () => {
  // the "night" photos are in the middle of the day on purpose
  const day = [...mk(20, "default", 0), ...mk(20, "night", 20), ...mk(20, "default", 40)];
  const out = few(day);
  assert.equal(out.length, 6);
  assert.equal(count(out, "default"), 3);
  assert.equal(count(out, "night"), 3);
});

test("fewer than 3 of a label: it gives all it has, the other keeps its 3", () => {
  const out = few([...mk(10, "default"), ...mk(2, "night", 10)]);
  assert.equal(count(out, "default"), 3);
  assert.equal(count(out, "night"), 2);
  assert.equal(few([...mk(1, "default"), ...mk(1, "night", 1)]).length, 2);
});

test("many photos are well spaced inside each label", () => {
  const out = few(mk(60, "default"));
  assert.deepEqual(out.map((p) => p.t), [5, 15, 25, 35, 45, 55]);
  const two = few([...mk(30, "default"), ...mk(30, "night", 30)]);
  assert.deepEqual(two.filter((p) => p.profile === "default").map((p) => p.t), [5, 15, 25]);
  assert.deepEqual(two.filter((p) => p.profile === "night").map((p) => p.t), [35, 45, 55]);
});

test("the order of the day is kept, newest first or oldest first", () => {
  const day = mk(60, "default");
  const asc = few(day).map((p) => p.t), desc = few([...day].reverse()).map((p) => p.t);
  assert.deepEqual(asc, [...asc].sort((a, b) => a - b));
  assert.deepEqual(desc, [...desc].sort((a, b) => b - a));
});

test("photos with no label form a label of their own; 3 labels get 2 each", () => {
  const out = few([...mk(5, ""), ...mk(5, "default", 5), ...mk(5, "night", 10)]);
  assert.equal(out.length, 6);
  assert.equal(count(out, ""), 2);
});
