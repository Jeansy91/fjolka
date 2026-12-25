import { test } from "node:test";
import assert from "node:assert/strict";
import type { CleanupItem, CleanupSide } from "./api/cleanup.ts";
import { diffFolders, fileOf, folderOf, folderPairs, formatLabel, sameQuality } from "./cleanupDuplicates.ts";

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

/** The segments as text, the differing ones in brackets. */
const marked = (a: string, b: string) => diffFolders(a, b).map((side) => side.map((s) => (s.differs ? `[${s.name}]` : s.name)).join("/"));

test("marks the differing folders", () => {
  assert.deepEqual(marked("A/Album (2015)", "A/Album (2000)"), ["A/[Album (2015)]", "A/[Album (2000)]"]);
  assert.deepEqual(marked("A/B", "A/B"), ["A/B", "A/B"]);
  assert.deepEqual(marked("a/B", "A/B"), ["[a]/B", "[A]/B"]);
});

test("marks folders of paths with a different number of segments", () => {
  assert.deepEqual(marked("A/B", "A/B/CD 1"), ["A/B", "A/B/[CD 1]"]);
  assert.deepEqual(marked("A/Old/B", "A/B"), ["A/[Old]/B", "A/B"]);
  assert.deepEqual(marked("", "A/B"), ["", "[A]/[B]"]);
});

test("tells files of the same quality", () => {
  const mp3 = { format: "mp3", lossless: false, bitDepth: 0, sampleRate: 44100, bitrate: 320 } as CleanupSide;
  const flac = { format: "flac", lossless: true, bitDepth: 16, sampleRate: 44100, bitrate: 900 } as CleanupSide;
  const same = (source: CleanupSide, target: CleanupSide, lengthDiffers = false) => sameQuality({ source, target, lengthDiffers });
  assert.equal(same(mp3, { ...mp3, bitrate: 304 }), true);
  assert.equal(same(mp3, { ...mp3, bitrate: 303 }), false);
  assert.equal(same(mp3, mp3, true), false);
  assert.equal(same(mp3, { ...mp3, format: "ogg" }), false);
  assert.equal(same({ ...mp3, bitrate: 0 }, { ...mp3, bitrate: 0 }), false);
  assert.equal(same(flac, { ...flac, bitrate: 700 }), true);
  assert.equal(same(flac, { ...flac, bitDepth: 24 }), false);
  assert.equal(same(flac, { ...flac, sampleRate: 96000 }), false);
  assert.equal(same({ ...flac, format: "m4a" }, { ...mp3, format: "m4a" }), false);
});
