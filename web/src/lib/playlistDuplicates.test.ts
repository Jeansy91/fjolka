import { test } from "node:test";
import assert from "node:assert/strict";
import "./testing/hooks.ts";

const { ApiError } = await import("./api/index.ts");
const { duplicatesOf, initialSelection, placedAfterRemoval, removesSong, selectedEntries } = await import("./playlistDuplicates.ts");

const duplicates = [{ trackId: 2, existing: { id: 1, title: "Song" } }];

test("the duplicates of a refused add", () => {
  const e = new ApiError(409, "already there", "duplicates", { code: "duplicates", duplicates });
  assert.deepEqual(duplicatesOf(e), duplicates);
});

test("any other error has none", () => {
  assert.equal(duplicatesOf(new ApiError(409, "changed", "conflict", { duplicates })), null);
  assert.equal(duplicatesOf(new ApiError(500, "boom")), null);
  assert.equal(duplicatesOf(new ApiError(409, "already there", "duplicates")), null);
  assert.equal(duplicatesOf(new TypeError("offline")), null);
  assert.equal(duplicatesOf(undefined), null);
});

const entry = (position: number, id: number) => ({ position, track: { id } as never });
const groups = [
  { keep: 3, entries: [entry(0, 10), entry(3, 11), entry(5, 10)] },
  { keep: 1, entries: [entry(1, 20), entry(2, 20)] },
];

test("everything but the entry to keep is ticked at first", () => {
  assert.deepEqual(initialSelection(groups), [0, 5, 2]);
});

test("the ticked entries are sent in playlist order", () => {
  assert.deepEqual(selectedEntries(groups, new Set(initialSelection(groups))), [
    { position: 0, trackId: 10 },
    { position: 2, trackId: 20 },
    { position: 5, trackId: 10 },
  ]);
  assert.deepEqual(selectedEntries(groups, new Set()), []);
});

test("a song leaves the playlist when all its entries are ticked", () => {
  assert.equal(removesSong(groups[1], new Set([1, 2])), true);
  assert.equal(removesSong(groups[1], new Set([2])), false);
});

test("suggestions move up by the entries removed before them", () => {
  const placed = [1, 3, 6].map((after) => ({ after, suggestion: {} as never }));
  assert.deepEqual(
    placedAfterRemoval(placed, [0, 2, 5]).map((p) => p.after),
    [0, 1, 3],
  );
});
