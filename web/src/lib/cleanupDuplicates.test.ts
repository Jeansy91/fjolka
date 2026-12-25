import { test } from "node:test";
import assert from "node:assert/strict";
import type { CleanupItem, CleanupSide } from "./api/cleanup.ts";
import { fileOf, folderOf, folderPairs, formatLabel } from "./cleanupDuplicates.ts";

const item = (id: number, from: string, to: string): CleanupItem => ({ id, category: "rename", path: from, detail: { from, to }, status: "pending" });

test("groups by both folders", () => {
  const pairs = folderPairs([item(1, "a/1.mp3", "b/1.mp3"), item(2, "a/2.mp3", "c/2.mp3"), item(3, "a/3.mp3", "b/3.mp3"), item(4, "4.mp3", "b/4.mp3")]);
  assert.deepEqual(
    pairs.map((p) => [p.from, p.to, p.items.map((i) => i.id)]),
    [
      ["a", "b", [1, 3]],
      ["a", "c", [2]],
      ["", "b", [4]],
    ],
  );
});

test("folder and file of a path", () => {
  assert.equal(folderOf("A/B/c.mp3"), "A/B");
  assert.equal(folderOf("c.mp3"), "");
  assert.equal(fileOf("A/B/c.mp3"), "c.mp3");
  assert.equal(fileOf("c.mp3"), "c.mp3");
});

test("names the format", () => {
  const side = { format: "flac", lossless: true, bitDepth: 24, sampleRate: 44100, bitrate: 900 } as CleanupSide;
  assert.equal(formatLabel(side, "en"), "FLAC · 24 bit · 44.1 kHz");
  assert.equal(formatLabel({ ...side, format: "mp3", lossless: false, bitrate: 320 }, "de"), "MP3 · 320 kbit/s");
});
