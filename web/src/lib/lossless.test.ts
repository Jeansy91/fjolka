import { test } from "node:test";
import assert from "node:assert/strict";
import { commonQuality, losslessDetail } from "./lossless.ts";

const bits = (n: number) => `${n} Bit`;

test("the detail names type, bit depth and sample rate in the locale's numbers", () => {
  assert.equal(losslessDetail("FLAC", 24, 96000, "de", bits), "FLAC, 24 Bit / 96 kHz");
  assert.equal(losslessDetail("ALAC", 16, 44100, "de", bits), "ALAC, 16 Bit / 44,1 kHz");
  assert.equal(losslessDetail("ALAC", 16, 44100, "en", bits), "ALAC, 16 Bit / 44.1 kHz");
  assert.equal(losslessDetail("WAV", 16, 11025, "en", bits), "WAV, 16 Bit / 11.025 kHz");
});

test("unknown parts are left out", () => {
  assert.equal(losslessDetail("FLAC", null, 48000, "en", bits), "FLAC, 48 kHz");
  assert.equal(losslessDetail("FLAC", 24, null, "en", bits), "FLAC, 24 Bit");
  assert.equal(losslessDetail("APE", undefined, undefined, "en", bits), "APE");
});

test("a mixed album has no type name", () => {
  assert.equal(losslessDetail("mixed", 16, 44100, "en", bits), "16 Bit / 44.1 kHz");
  assert.equal(losslessDetail("mixed", null, null, "en", bits), "");
});

test("an album shows only the values all its songs share", () => {
  const song = (bitDepth: number | null, sampleRate: number | null) => ({ bitDepth, sampleRate });
  assert.deepEqual(commonQuality([song(16, 44100), song(16, 44100)]), { bitDepth: 16, sampleRate: 44100 });
  assert.deepEqual(commonQuality([song(16, 44100), song(24, 44100)]), { bitDepth: null, sampleRate: 44100 });
  assert.deepEqual(commonQuality([]), { bitDepth: null, sampleRate: null });
});
