// The less travelled paths between tabs, the server's session and the receiver.
import { test, type TestContext } from "node:test";
import assert from "node:assert/strict";
import type { RadioBatch } from "./api";
import { openPlayer, type Page, type PageOptions } from "./testing/page.ts";
import { Failure, track, tracks } from "./testing/server.ts";

const LOCK = "fjolka.cast";

async function playingHere(t: TestContext, options: PageOptions = {}) {
  const page = await openPlayer(t, options);
  page.server.add(...tracks(1, 2, 3));
  page.player.playTracks(tracks(1, 2, 3), 0, "album:1");
  await page.advance(300);
  await page.listen(20);
  return page;
}

async function onServer(t: TestContext) {
  const page = await playingHere(t);
  await page.player.castTo("kitchen");
  await page.advance(100);
  return page;
}

async function onReceiver(t: TestContext, options: PageOptions = {}) {
  const page = await playingHere(t, { castSdk: true, ...options });
  page.sdk.connect();
  await page.advance(100);
  page.sdk.state("PLAYING");
  return page;
}

const last = (trackId: number, index: number, position: number) => ({ trackId, index, position, startedAt: "2026-01-01T11:00:00.000Z", listenedMs: 57000, playing: true });
const loaded = (page: Page) => page.sdk.loads.at(-1).media.contentId;

test("taking a session back follows the server to the song it had reached", async (t) => {
  const page = await onServer(t);
  page.server.last = last(2, 1, 7);
  page.player.stopCasting();
  await page.advance(100);
  assert.equal(page.player.current!.id, 2);
  assert.equal(page.player.currentTime, 7);
  assert.equal(page.audio.src, "/api/tracks/2/stream");
  assert.equal(page.audio.currentTime, 7);
  assert.equal(page.player.playing, true);
});

test("taking a session back seeks when the server was more than three seconds further", async (t) => {
  const page = await onServer(t);
  page.server.last = last(1, 0, 90);
  page.player.stopCasting();
  await page.advance(100);
  assert.equal(page.audio.currentTime, 90);
});

test("if the listener moved on while the session was taken back, its play is reported", async (t) => {
  const page = await onServer(t);
  page.server.last = last(1, 0, 57);
  page.player.stopCasting();
  page.player.next();
  await page.advance(100);
  assert.equal(page.player.current!.id, 2);
  assert.deepEqual(page.server.plays, [{ trackId: 1, startedAt: "2026-01-01T11:00:00.000Z", playedMs: 57000, durationMs: 200000, skipped: true, context: "album:1" }]);
});

test("a tab that loses the receiver lock falls silent; play takes the receiver back", async (t) => {
  const page = await onReceiver(t, { locks: true });
  for (let at = 21; at <= 25; at++) {
    await page.advance(1000);
    page.sdk.time(at);
  }
  page.locks.steal(LOCK);
  await page.settle();
  assert.equal(page.player.playing, false);
  assert.equal(page.player.owning, false);
  assert.equal(page.audio.getAttribute("src"), null);
  assert.deepEqual(page.server.plays.map((p) => [p.trackId, p.playedMs, p.skipped]), [[1, 25000, false]]);
  const loads = page.sdk.loads.length;
  page.sdk.time(40);
  page.sdk.idle("FINISHED");
  await page.advance(100);
  assert.equal(page.player.current!.id, 1, "the receiver's events are the other tab's now");
  page.player.play();
  await page.advance(100);
  assert.equal(page.sdk.loads.length, loads + 1);
  assert.equal(page.player.owning, true);
});

/** Reloads while on the receiver; the caller lets the session come back. */
async function reloaded(t: TestContext, prepare: (page: Page) => Promise<void> | void = () => {}, options: PageOptions = {}) {
  const before = await onReceiver(t, options);
  await prepare(before);
  const page = await before.reload();
  await page.advance(300);
  return page;
}

test("a returning session waits a second for the lock, then stands by", async (t) => {
  const page = await reloaded(t, undefined, { locks: true });
  page.locks.steal(LOCK);
  page.sdk.resume({ path: "/tracks/1/stream", time: 30 });
  await page.advance(900);
  assert.equal(page.audio.getAttribute("src"), "/api/tracks/1/stream", "still waiting");
  await page.advance(200);
  assert.equal(page.audio.getAttribute("src"), null);
  assert.equal(page.player.playing, false);
  assert.equal(page.sdk.loads.length, 0);
});

test("a returning session whose song has ended goes on with the next one", async (t) => {
  const page = await reloaded(t);
  page.sdk.resume({ path: "/tracks/1/stream", idleReason: "FINISHED", state: "IDLE" });
  await page.advance(100);
  assert.equal(page.player.current!.id, 2);
  assert.match(loaded(page), /\/tracks\/2\/stream$/);
  // The reload has sent this play already; the server merges the two.
  assert.deepEqual(page.server.plays.map((p) => [p.trackId, p.playedMs, p.skipped]), [[1, 20000, false]]);
});

test("a returning session without media: the song ran out while away", async (t) => {
  const page = await reloaded(t, (p) => p.player.seek(195));
  await page.advance(3000);
  page.sdk.resume();
  await page.advance(2500);
  assert.equal(page.player.current!.id, 2);
  assert.match(loaded(page), /\/tracks\/2\/stream$/);
});

test("a returning session without media: the song is loaded again where it was", async (t) => {
  const page = await reloaded(t);
  page.sdk.resume();
  await page.advance(2500);
  assert.equal(page.player.current!.id, 1);
  assert.equal(page.sdk.loads.at(-1).currentTime, 20);
  assert.equal(page.sdk.loads.at(-1).autoplay, true);
});

test("a returning session playing something else gets our song", async (t) => {
  const page = await reloaded(t);
  page.sdk.resume({ path: "/tracks/99/stream", time: 5 });
  await page.advance(100);
  assert.match(loaded(page), /\/tracks\/1\/stream$/);
  assert.equal(page.sdk.loads.at(-1).currentTime, 20);
});

test("a session that returns after the listener chose something loads that choice", async (t) => {
  const page = await playingHere(t, { castSdk: true });
  page.sdk.resume({ path: "/tracks/2/stream", time: 90 });
  await page.advance(100);
  assert.equal(page.player.current!.id, 1);
  assert.match(loaded(page), /\/tracks\/1\/stream$/);
  assert.equal(page.sdk.loads.at(-1).currentTime, 20);
  assert.equal(page.audio.getAttribute("src"), null);
});

test("after a dropout the state is re-synced without loading anew", async (t) => {
  const page = await onReceiver(t);
  const loads = page.sdk.loads.length;
  page.sdk.resume({ path: "/tracks/1/stream", time: 50, state: "PAUSED" });
  await page.advance(100);
  assert.equal(page.player.currentTime, 50);
  assert.equal(page.player.playing, false);
  page.sdk.resume({ path: "/tracks/99/stream", time: 5 });
  await page.advance(100);
  assert.equal(page.player.currentTime, 50, "someone else's media is left alone");
  assert.equal(page.sdk.loads.length, loads);
  page.sdk.resume({ path: "/tracks/1/stream", idleReason: "FINISHED", state: "IDLE" });
  await page.advance(100);
  assert.equal(page.player.current!.id, 2);
});

test("after a dropout with nothing on the receiver, play loads the song again", async (t) => {
  const page = await onReceiver(t);
  const loads = page.sdk.loads.length;
  page.sdk.resume();
  await page.advance(2500);
  assert.equal(page.player.playing, false);
  assert.equal(page.sdk.loads.length, loads);
  page.player.play();
  await page.advance(100);
  assert.equal(page.sdk.loads.length, loads + 1);
});

test("a session connected before the queue was restored is asked and adopted", async (t) => {
  const before = await onReceiver(t);
  const page = await before.reload({ user: null });
  page.sdk.resume({ path: "/tracks/2/stream", time: 90 });
  await page.advance(100);
  page.player.resume(1);
  await page.advance(100);
  assert.equal(page.player.current!.id, 2);
  assert.equal(page.player.currentTime, 90);
  assert.equal(page.player.playing, true);
  assert.equal(page.sdk.loads.length, 0);
});

test("taking over another device's queue during a server session hands it to the server", async (t) => {
  const page = await onServer(t);
  page.server.add(...tracks(7, 8));
  const state = { ...page.player.snapshot()!, trackIds: [7, 8], index: 1, position: 12, shuffled: false, original: [], played: [], next: [], startedAt: "2026-01-01T10:00:00.000Z", listenedMs: 9000 };
  assert.equal(await page.player.restore(state, { autoplay: true, own: true }), "restored");
  await page.advance(100);
  const body = page.server.sent("PUT /api/cast/player").at(-1)!.body;
  assert.deepEqual([body.trackIds, body.index, body.position, body.play, body.startedAt, body.listenedMs], [[7, 8], 1, 12, true, "2026-01-01T10:00:00.000Z", 9000]);
  page.server.on("PUT /api/cast/player", () => new Failure(502));
  assert.equal(await page.player.restore(state, { autoplay: true, own: true }), "replaced");
});

test("a session is not taken over while something plays here, until asked to", async (t) => {
  const page = await playingHere(t);
  page.server.session = page.server.makeSession(tracks(8, 9), { index: 1, position: 3 });
  await page.advance(31_000);
  assert.equal(page.player.remote, false);
  page.player.joinSession();
  await page.advance(100);
  assert.equal(page.player.remote, true);
  assert.deepEqual(page.ids, [8, 9]);
  assert.equal(page.audio.getAttribute("src"), null);
  assert.deepEqual(page.server.plays.map((p) => [p.trackId, p.playedMs]), [[1, 20000]]);
});

test("taking the session over again after a reload brings shuffle and marks back", async (t) => {
  const page = await onServer(t);
  page.server.add(...tracks(4));
  page.player.toggleShuffle();
  page.player.playNext(tracks(4));
  await page.advance(2500);
  const order = page.ids;
  const next = await page.reload();
  await next.advance(100);
  assert.equal(next.player.remote, true);
  assert.equal(next.player.owning, true, "this tab was steering");
  assert.deepEqual(next.ids, order);
  assert.equal(next.player.shuffled, true);
  next.player.toggleShuffle();
  assert.deepEqual(next.ids, [1, 4, 2, 3]);
});

test("the server gets a window of a very long queue, moved on near its end", async (t) => {
  const page = await openPlayer(t);
  const long = Array.from({ length: 5300 }, (_, i) => track(i + 1));
  page.server.add(...long);
  page.player.playTracks(long, 200);
  await page.player.castTo("kitchen");
  await page.advance(100);
  const body = page.server.sent("PUT /api/cast/player")[0].body;
  assert.deepEqual([body.trackIds.length, body.trackIds[0], body.index], [5000, 101, 100]);
  page.server.session = { ...page.server.session!, index: 4950 };
  await page.advance(2500);
  const [moved] = page.server.sent("PUT /api/cast/player/queue");
  assert.deepEqual([moved.body.trackIds.length, moved.body.trackIds[0], moved.body.index], [5000, 301, 4750]);
  assert.equal(page.player.index, 5050);
  page.player.playAt(0);
  await page.advance(100);
  const back = page.server.sent("PUT /api/cast/player/queue").at(-1)!;
  assert.deepEqual([back.body.trackIds[0], back.body.index], [1, 0]);
  assert.deepEqual(page.server.commands.at(-1), ["jump", 0]);
});

test("a radio's songs that come after the server ran out start the session again", async (t) => {
  const page = await openPlayer(t);
  const batch = (ids: number[]): RadioBatch => ({
    seed: { kind: "artist", id: 9, name: "Nine", artistId: 9, artistName: "Nine" },
    context: "radio:artist:9",
    items: ids.map((id) => ({ track: track(id), reason: { code: "seed" } })),
  });
  let answer!: (b: RadioBatch) => void;
  page.server.add(...tracks(1, 2, 3, 4));
  page.server.on("GET /api/radio", (r) => (r.query.has("after") ? new Promise<RadioBatch>((resolve) => (answer = resolve)) : batch([1, 2])));
  await page.player.startRadio("artist", 9);
  await page.player.castTo("kitchen");
  await page.advance(100);
  page.server.session = { ...page.server.session!, index: 1 };
  await page.advance(2000);
  page.server.session = { ...page.server.session!, status: "ended" };
  await page.advance(2000);
  assert.equal(page.player.playing, false);
  answer(batch([3, 4]));
  await page.advance(100);
  assert.equal(page.player.current!.id, 3);
  assert.deepEqual(page.server.commands.at(-1), ["jump", 2]);
});

test("edits of a queue taken over from the server are sent back to it", async (t) => {
  const page = await openPlayer(t, { user: null });
  page.server.session = page.server.makeSession(tracks(4, 5));
  page.player.resume(1);
  await page.settle();
  page.player.enqueue(tracks(6));
  await page.advance(500);
  assert.deepEqual(page.server.sent("PUT /api/cast/player/queue")[0].body.trackIds, [4, 5, 6]);
});
