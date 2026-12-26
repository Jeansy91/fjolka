// Downloads and offline use in the Android app (docs/android.md, "Offline"):
// what the page reads from the app, asks of it and does without the server.
import { test, type TestContext } from "node:test";
import assert from "node:assert/strict";
import { parseMessage } from "./player/nativeBridge.ts";
import { downloadItem, FakeNativeApp } from "./testing/native.ts";
import { openPlayer, type PageOptions } from "./testing/page.ts";
import { Failure, tracks } from "./testing/server.ts";

async function inApp(t: TestContext, app = new FakeNativeApp(), options: PageOptions = {}) {
  const page = await openPlayer(t, { ...options, native: app });
  return { app, page };
}

const message = (over: Record<string, unknown>) => parseMessage(JSON.stringify(over));
const downloadsMessage = { type: "downloads", items: [], quality: "max", status: "idle", reason: null };

test("downloads messages are read; rubbish is ignored", () => {
  const read = message({
    ...downloadsMessage,
    reason: "nonsense",
    offline: true,
    bytes: -4,
    items: [downloadItem({ kind: "liked", id: 0 }), { kind: "song", id: 1, title: "x" }, { kind: "album", id: 0, title: "x" }, null, downloadItem({ albums: [{ id: 2 } as never, null as never] })],
  });
  assert.ok(read?.type === "downloads");
  assert.deepEqual(read.items.map((i) => [i.kind, i.id]), [["liked", 0], ["album", 1]]);
  assert.deepEqual(read.items[1].albums, [{ id: 2, hasCover: false, coverRev: 0 }]);
  assert.deepEqual([read.offline, read.forced, read.reason, read.bytes], [true, false, null, 0]);
  for (const bad of [{ items: 3 }, { status: "busy" }, { quality: "best" }]) assert.equal(message({ ...downloadsMessage, ...bad }), null);

  assert.deepEqual(message({ type: "downloadedSongs", all: [1, "2", 0, 3] }), { type: "downloadedSongs", all: [1, 3], added: [], removed: [] });
  assert.deepEqual(message({ type: "downloadedSongs", added: [4] }), { type: "downloadedSongs", added: [4], removed: [] });
  assert.equal(message({ type: "downloadedSongs" }), null);
  assert.equal(message({ type: "downloadedSongs", all: "1" }), null);
});

test("download progress is read only with three numbers", () => {
  const progress = { type: "downloadProgress", active: 6, bytes: 38_000_000, speed: 575_000 };
  assert.deepEqual(message(progress), progress);
  for (const bad of [{ active: -1 }, { bytes: "1" }, { speed: null }, { speed: undefined }]) assert.equal(message({ ...progress, ...bad }), null);
});

test("download progress is kept while a run is under way", async (t) => {
  const app = new FakeNativeApp();
  const { page } = await inApp(t, app);
  const { downloads } = page;
  assert.equal(downloads.progress, null);
  const progress = async () => {
    app.send({ type: "downloadProgress", active: 2, bytes: 500, speed: 100 });
    await page.settle();
    assert.deepEqual(downloads.progress, { active: 2, bytes: 500, speed: 100 });
  };

  app.sendDownloads({ status: "running" });
  await progress();
  app.sendDownloads({ status: "running" });
  await page.settle();
  assert.notEqual(downloads.progress, null);
  for (const status of ["waiting", "idle"] as const) {
    await progress();
    app.sendDownloads({ status });
    await page.settle();
    assert.equal(downloads.progress, null);
  }

  await progress();
  page.player.reset();
  assert.equal(downloads.progress, null);
});

test("without a downloads message nothing is offered", async (t) => {
  const app = new FakeNativeApp();
  app.downloads = null;
  const { page } = await inApp(t, app);
  assert.equal(page.downloads.available, false);
});

test("the store mirrors the app and sends what the listener does", async (t) => {
  const app = new FakeNativeApp();
  app.songs = [1, 2];
  const { page } = await inApp(t, app);
  const { downloads } = page;
  assert.equal(downloads.available, true);
  assert.deepEqual([downloads.has(1), downloads.has(3)], [true, false]);
  app.send({ type: "downloadedSongs", added: [3], removed: [1] });
  await page.settle();
  assert.deepEqual([downloads.has(1), downloads.has(2), downloads.has(3)], [false, true, true]);

  downloads.set("playlist", 4, true);
  await page.settle();
  assert.deepEqual(app.got("download"), [{ type: "download", kind: "playlist", id: 4, on: true }]);
  assert.equal(downloads.item("playlist", 4)!.done, 0);
  assert.equal(downloads.complete("playlist", 4), false);
  app.sendDownloads({ items: [downloadItem({ kind: "playlist", id: 4 })] });
  await page.settle();
  assert.equal(downloads.complete("playlist", 4), true);

  downloads.setSettings({ offline: true });
  assert.equal(downloads.forced, true);
  await page.settle();
  assert.equal(downloads.offline, true);
  assert.deepEqual(app.got("downloadSettings"), [{ type: "downloadSettings", offline: true }]);

  page.player.reset();
  assert.deepEqual([downloads.available, downloads.items.length, downloads.has(2)], [false, 0, false]);
});

test("a play that can't be sent is handed to the app, once", async (t) => {
  const { app, page } = await inApp(t);
  page.server.add(...tracks(1, 2, 3));
  page.player.playTracks(tracks(1, 2, 3), 0, "album:1");
  await page.advance(300);

  page.server.on("POST /api/plays", () => new Failure(503, "offline"));
  app.listen(20);
  await page.settle();
  page.player.next();
  await page.settle();
  page.server.on("POST /api/plays", () => {
    throw new TypeError("Failed to fetch");
  });
  app.listen(30);
  await page.settle();
  page.player.next();
  await page.settle();
  assert.deepEqual(app.got("report").map((r) => [r.body.trackId, r.body.playedMs, r.body.context]), [[1, 20000, "album:1"], [2, 30000, "album:1"]]);
  assert.equal(page.server.plays.length, 2);
  assert.equal(page.toast.message, "");

  page.server.on("POST /api/plays", () => new Failure(500));
  app.listen(10);
  await page.settle();
  page.player.next();
  await page.settle();
  assert.equal(app.got("report").length, 2);
});

test("a change without the server says so once; one for the server's lookups doesn't", async (t) => {
  const { app, page } = await inApp(t);
  page.server.on("PUT /api/likes/1", () => new Failure(503, "offline"));
  await assert.rejects(page.api.setLike(1, true));
  assert.equal(page.toast.message, "");

  app.sendDownloads({ offline: true });
  await page.settle();
  await page.api.setLike(1, true).catch(() => page.toast.show("something else"));
  assert.equal(page.toast.message, "off_needs_server");
  await page.advance(100);
  page.toast.show("next");
  assert.equal(page.toast.message, "next");
});

test("a GET without an answer asks the app to check, at most every five seconds", async (t) => {
  const { app, page } = await inApp(t);
  page.server.on("GET /api/stats", () => {
    throw new TypeError("Failed to fetch");
  });
  await assert.rejects(page.api.stats());
  await assert.rejects(page.api.stats());
  assert.equal(app.got("check").length, 1);
  await page.advance(5000);
  await assert.rejects(page.api.stats());
  assert.equal(app.got("check").length, 2);
});

test("a change to a kept collection is told after it settled", async (t) => {
  const app = new FakeNativeApp();
  app.downloads!.items = [downloadItem({ kind: "liked", id: 0 }), downloadItem({ kind: "playlist", id: 7 })];
  const { page } = await inApp(t, app);
  const refreshes = () => app.got("downloads").filter((m) => m.action === "refresh").length;
  for (const route of ["PUT /api/likes/1", "DELETE /api/likes/1", "PATCH /api/playlists/8", "PATCH /api/playlists/7"]) page.server.on(route, () => undefined);

  await page.api.setLike(1, true);
  await page.advance(1500);
  await page.api.setLike(1, false);
  await page.advance(1500);
  assert.equal(refreshes(), 0);
  await page.advance(600);
  assert.equal(refreshes(), 1);

  await page.api.updatePlaylist(8, { name: "other" });
  await page.advance(3000);
  assert.equal(refreshes(), 1);
  await page.api.updatePlaylist(7, { name: "mine" });
  await page.advance(2000);
  assert.equal(refreshes(), 2);
});
