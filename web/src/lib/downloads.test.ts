import { test } from "node:test";
import assert from "node:assert/strict";
import "./testing/hooks.ts";
import type { WantedAlbum } from "./api";

const { wantedChip, sizeStops, sizeLimitText } = await import("./downloads.ts");
const { m } = await import("./paraglide/messages.js");

const wanted = (over: Partial<WantedAlbum>) => ({ status: "wanted", detail: "", upgrade: false, download: null, ...over }) as WantedAlbum;

test("an EP that waits for an album", () => {
  assert.deepEqual(wantedChip(wanted({ detail: "waits_for_album" })), { tone: "info", label: m.dl_s_waits_for_album() });
  // What is happening now says more than why it waited.
  assert.deepEqual(wantedChip(wanted({ status: "searching", detail: "waits_for_album" })), { tone: "wait", label: m.dl_s_searching() });
});

test("the stops of the size slider", () => {
  const usual = [50, 75, 100, 125, 150, 175, 200, 225, 250, 275, 300, 0];
  assert.deepEqual(sizeStops(100), usual);
  assert.deepEqual(sizeStops(0), usual);
  // A value set through the API is kept, in order and before "no limit".
  assert.deepEqual(sizeStops(130), [50, 75, 100, 125, 130, 150, 175, 200, 225, 250, 275, 300, 0]);
  assert.deepEqual(sizeStops(500), [...usual.slice(0, -1), 500, 0]);
});

test("the size limit is named for the cutoff, else the first format", () => {
  const formats = [
    { code: "flac", label: "FLAC", lossless: true, maxAlbumBytes: 1_000_000_000 },
    { code: "mp3_320", label: "MP3 320", lossless: false, maxAlbumBytes: 300_000_000 },
  ];
  const text = (cutoff: string, maxSizePercent: number, allowed = ["flac", "mp3_320"]) => sizeLimitText({ cutoff, formats: allowed, maxSizePercent }, formats, "en");
  assert.equal(text("mp3_320", 200), m.dl_profile_max_size_line({ format: "MP3 320", size: "600 MB" }));
  assert.equal(text("", 200), m.dl_profile_max_size_line({ format: "FLAC", size: "2 GB" }));
  assert.equal(text("", 0), "");
  assert.equal(text("", 200, []), "");
});
