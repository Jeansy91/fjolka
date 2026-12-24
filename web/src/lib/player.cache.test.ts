// The Android app's song cache (docs/android.md, "Offline"): what the page
// reads about it from the app and asks of it.
import { test, type TestContext } from "node:test";
import assert from "node:assert/strict";
import { parseMessage } from "./player/nativeBridge.ts";
import { FakeNativeApp } from "./testing/native.ts";
import { openPlayer } from "./testing/page.ts";

const inApp = (t: TestContext, app: FakeNativeApp) => openPlayer(t, { native: app });
const message = (over: Record<string, unknown>) => parseMessage(JSON.stringify({ type: "cache", ...over }));

test("cache messages are read; rubbish is ignored", () => {
  const all = { limit: 2_000_000_000, bytes: 5, songs: 1, mobile: true, playlists: true };
  assert.deepEqual(message(all), { type: "cache", ...all });
  assert.deepEqual(message({ limit: 0, bytes: -1, songs: "3", mobile: 1 }), { type: "cache", limit: 0, bytes: 0, songs: 0, mobile: false, playlists: false });
  for (const limit of [undefined, null, -1, "2"]) assert.equal(message({ ...all, limit }), null);
});

test("with an older app there is no cache", async (t) => {
  const app = new FakeNativeApp();
  app.cache = null;
  const page = await inApp(t, app);
  assert.equal(page.downloads.available, true);
  assert.equal(page.songCache.available, false);
  assert.equal(app.got("cache").length, 0);
});

test("the store mirrors the app and sends what the listener does", async (t) => {
  const app = new FakeNativeApp();
  app.cache = { limit: 2_000_000_000, bytes: 1000, songs: 3, mobile: false, playlists: true };
  const page = await inApp(t, app);
  const { songCache } = page;
  const state = () => [songCache.limit, songCache.bytes, songCache.songs, songCache.mobile, songCache.playlists];
  assert.equal(songCache.available, true);
  assert.deepEqual(state(), [2_000_000_000, 1000, 3, false, true]);

  app.sendCache({ bytes: 2000, songs: 4 });
  await page.settle();
  assert.deepEqual(state(), [2_000_000_000, 2000, 4, false, true]);

  songCache.setSettings({ mobile: true });
  songCache.setSettings({ playlists: false });
  songCache.setSettings({ limit: 5_000_000_000 });
  // Shown before the app answers.
  assert.deepEqual(state(), [5_000_000_000, 2000, 4, true, false]);
  await page.settle();
  songCache.clear();
  await page.settle();
  assert.deepEqual(state(), [5_000_000_000, 0, 0, true, false]);
  assert.deepEqual(app.got("cache"), [
    { type: "cache", mobile: true },
    { type: "cache", playlists: false },
    { type: "cache", limit: 5_000_000_000 },
    { type: "cache", action: "clear" },
  ]);

  page.player.reset();
  assert.deepEqual([songCache.available, songCache.limit, songCache.bytes, songCache.songs], [false, 0, 0, 0]);
});
