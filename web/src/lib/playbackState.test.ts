import { test } from "node:test";
import assert from "node:assert/strict";
import { clearPlayback, loadPlayback, parsePlaybackState, saveProgress, saveQueue, type ProgressState, type QueueState } from "./playbackState.ts";

const queue: QueueState = {
  userId: 1,
  trackIds: [5, 6, 7],
  context: "album:1",
  radio: null,
  radioSeen: [],
  reasons: {},
  suggestions: { 1: { code: "genre", genre: "Jazz" } },
  shuffled: true,
  original: [2, 0, 1],
  next: [2],
};
const progress: ProgressState = { index: 1, position: 12.5, playing: true, casting: false, played: [0, 1], startedAt: "2026-01-02T03:04:05.000Z", listenedMs: 4000, savedAt: 1 };

function memory() {
  const map = new Map<string, string>();
  const s = {
    getItem: (k: string) => map.get(k) ?? null,
    setItem: (k: string, v: string) => void map.set(k, v),
    removeItem: (k: string) => void map.delete(k),
  } as unknown as Storage;
  return { map, store: () => s };
}

test("a saved state comes back", () => {
  const { store } = memory();
  saveQueue(store, "a", queue);
  assert.equal(saveProgress(store, "a", progress), true);
  assert.deepEqual(loadPlayback(store), { v: 1, ...queue, ...progress });
  clearPlayback(store);
  assert.equal(loadPlayback(store), null);
});

test("the two parts have to belong together", () => {
  const { map, store } = memory();
  saveQueue(store, "a", queue);
  saveProgress(store, "a", progress);
  // Another tab stored its queue: progress for ours is refused.
  saveQueue(store, "b", queue);
  assert.equal(saveProgress(store, "a", progress), false);
  assert.equal(loadPlayback(store), null);
  map.set("fjolka.playback.progress", "{broken");
  assert.equal(loadPlayback(store), null);
});

test("corrupt and foreign states are refused or cleaned", () => {
  const good = { v: 1, ...queue, ...progress };
  for (const bad of [null, 1, "x", [], {}, { ...good, v: 2 }, { ...good, userId: "1" }, { ...good, trackIds: [] }, { ...good, trackIds: [1, -2] }, { ...good, index: 3 }, { ...good, index: 0.5 }]) {
    assert.equal(parsePlaybackState(bad), null, JSON.stringify(bad));
  }
  const p = parsePlaybackState({ ...good, position: -1, original: [0], played: [0, 9, "a", 0], radio: { kind: "x" }, startedAt: "yesterday", reasons: { 7: { code: "seed" }, 0: 3 } })!;
  assert.equal(p.position, 0);
  assert.equal(p.shuffled, false);
  assert.deepEqual(p.original, []);
  assert.deepEqual(p.played, [0]);
  assert.equal(p.radio, null);
  assert.deepEqual(p.reasons, {});
  assert.ok(!Number.isNaN(Date.parse(p.startedAt)));
});

test("storage that throws is ignored", () => {
  const store = () => {
    throw new Error("blocked");
  };
  saveQueue(store, "a", queue);
  saveProgress(store, "a", progress);
  clearPlayback(store);
  assert.equal(loadPlayback(store), null);
});
