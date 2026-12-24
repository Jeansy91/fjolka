import { test } from "node:test";
import assert from "node:assert/strict";
import "./testing/hooks.ts";

const { ApiError } = await import("./api/index.ts");
const { duplicatesOf } = await import("./playlistDuplicates.ts");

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
