// The queue's own logic; how the player uses it is covered by the player tests.
import "../testing/hooks.ts";
import { test } from "node:test";
import assert from "node:assert/strict";
import { tracks } from "../testing/server.ts";

// Imported after the hooks, which compile the runes.
const { PlayQueue } = (await import(new URL("./queue.svelte.ts", import.meta.url).href)) as typeof import("./queue.svelte.ts");

function queueOf(...ids: number[]) {
  const queue = new PlayQueue();
  queue.start(tracks(...ids));
  queue.select(0);
  return queue;
}

test("a stored queue comes back without the songs that are gone", () => {
  const queue = new PlayQueue();
  const why = { code: "seed" as const };
  // Stored: songs 1 2 3, of which 2 is gone.
  queue.restore(tracks(1, 3), { reasons: { 2: why }, suggestions: { 1: why }, shuffled: true, original: [2, 1, 0], next: [2], played: [1, 0] }, (i) => [0, undefined, 1][i]);
  queue.select(0);
  assert.deepEqual(queue.serialise(), { trackIds: [1, 3], reasons: { 1: why }, suggestions: {}, shuffled: true, original: [1, 0], next: [1] });
  assert.deepEqual(queue.playedIndices(), [0]);
});

test("adopted keys are a snapshot, and new songs don't reuse them", () => {
  const queue = queueOf(1);
  const keys = queue.adopt(tracks(4, 5), [10, 11]);
  queue.append(tracks(6));
  assert.deepEqual(keys, [10, 11]);
  assert.deepEqual([...queue.keys], [10, 11, 12]);
});

test("an original order that no longer covers an adopted queue is dropped", () => {
  const queue = queueOf(1, 2);
  queue.toggleShuffle(new Map());
  queue.adopt(tracks(1, 2, 3), [...queue.keys, 99]);
  assert.equal(queue.shuffled, false);
});

test("removing by song leaves the index where the next remaining one is", () => {
  const queue = queueOf(1, 2, 3, 4);
  queue.select(1);
  assert.deepEqual(queue.removeWhere((t) => t.id === 9), { removed: false, current: false });
  assert.deepEqual(queue.removeWhere((t) => t.id === 1 || t.id === 3), { removed: true, current: false });
  assert.equal(queue.current!.id, 2);
  assert.deepEqual(queue.removeWhere((t) => t.id === 2), { removed: true, current: true });
  assert.equal(queue.current!.id, 4);
  assert.deepEqual(queue.playedIndices(), []);
  assert.deepEqual(queue.removeWhere((t) => t.id === 4), { removed: true, current: true });
  assert.equal(queue.index, 0);
  assert.equal(queue.current, undefined);
});
