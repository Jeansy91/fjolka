import { test } from "node:test";
import assert from "node:assert/strict";
import { roundRobin } from "./roundRobin.ts";

test("takes one from each list in turn", () => {
  assert.deepEqual(roundRobin([["a1", "a2"], ["b1", "b2"], ["c1", "c2"]]), ["a1", "b1", "c1", "a2", "b2", "c2"]);
});

test("short and empty lists drop out, the rest keeps its order", () => {
  assert.deepEqual(roundRobin([["a1", "a2", "a3"], [], ["c1"]]), ["a1", "c1", "a2", "a3"]);
});

test("nothing in, nothing out", () => {
  assert.deepEqual(roundRobin([]), []);
  assert.deepEqual(roundRobin([[], []]), []);
});
