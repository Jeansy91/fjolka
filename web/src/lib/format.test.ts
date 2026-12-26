import { test } from "node:test";
import assert from "node:assert/strict";
import { transferSpeed } from "./format.ts";

test("a transfer speed is shown in bits, in the locale's writing", () => {
  assert.equal(transferSpeed(575_000, "en"), "4.6 Mbit/s");
  assert.equal(transferSpeed(575_000, "de"), "4,6 Mbit/s");
  assert.equal(transferSpeed(125_000, "en"), "1 Mbit/s");
  assert.equal(transferSpeed(1_562_500, "en"), "12.5 Mbit/s");
  assert.equal(transferSpeed(100_050, "en"), "800 kbit/s");
  assert.equal(transferSpeed(0, "de"), "0 kbit/s");
});
