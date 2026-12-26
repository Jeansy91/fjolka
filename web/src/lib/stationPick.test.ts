import { test } from "node:test";
import assert from "node:assert/strict";
import { pickStations } from "./stationPick.ts";
import type { RadioStation } from "./api";

const list = (...ids: number[]) => ids.map((id) => ({ artist: { id } }) as RadioStation);
const ids = (l: RadioStation[]) => l.map((s) => s.artist.id);
const pick = (top: number[], fresh: number[], liked: number[] = []) => {
  const r = pickStations({ top: list(...top), fresh: list(...fresh), liked: list(...liked), likedMore: false });
  return [ids(r.top), ids(r.fresh), ids(r.liked)];
};

test("four of each", () => {
  assert.deepEqual(pick([1, 2, 3, 4, 5], [6, 7, 8, 9, 10], [11]), [[1, 2, 3, 4], [6, 7, 8, 9], []]);
});

test("a short group is filled up with the other one", () => {
  assert.deepEqual(pick([1, 2], [3, 4, 5, 6, 7, 8, 9]), [[1, 2], [3, 4, 5, 6, 7, 8], []]);
  assert.deepEqual(pick([1, 2, 3, 4, 5, 6, 7], [8]), [[1, 2, 3, 4, 5, 6, 7], [8], []]);
});

test("then with liked artists, no artist twice", () => {
  assert.deepEqual(pick([1, 2], [2, 3], [1, 3, 4, 5, 6, 7, 8, 9, 10]), [[1, 2], [3], [4, 5, 6, 7, 8]]);
});
