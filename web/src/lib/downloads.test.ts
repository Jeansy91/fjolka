import { test } from "node:test";
import assert from "node:assert/strict";
import "./testing/hooks.ts";
import type { WantedAlbum } from "./api";

const { wantedChip } = await import("./downloads.ts");
const { m } = await import("./paraglide/messages.js");

const wanted = (over: Partial<WantedAlbum>) => ({ status: "wanted", detail: "", upgrade: false, download: null, ...over }) as WantedAlbum;

test("an EP that waits for an album", () => {
  assert.deepEqual(wantedChip(wanted({ detail: "waits_for_album" })), { tone: "info", label: m.dl_s_waits_for_album() });
  // What is happening now says more than why it waited.
  assert.deepEqual(wantedChip(wanted({ status: "searching", detail: "waits_for_album" })), { tone: "wait", label: m.dl_s_searching() });
});
