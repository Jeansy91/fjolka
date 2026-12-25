// Songs of a deleted album leave the player.
import { test } from "node:test";
import assert from "node:assert/strict";
import { openPlayer, type Page } from "./testing/page.ts";
import { FakeNativeApp } from "./testing/native.ts";
import { track } from "./testing/server.ts";

const ALBUM = 9;
const gone = (id: number) => track(id, { album: { id: ALBUM, name: "Deleted" } });
const state = (page: Page) => [page.player.current?.id, page.player.playing];

test("other songs of the album leave the queue while the current one plays on", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks([gone(1), track(2), gone(3), track(4), gone(5)], 1);
  await page.settle();
  await page.listen(5);
  page.player.dropAlbum(ALBUM);
  await page.settle();
  assert.deepEqual(page.ids, [2, 4]);
  assert.equal(page.player.index, 0);
  assert.deepEqual(state(page), [2, true]);
  assert.equal(page.player.currentTime, 5);
  assert.equal(page.server.plays.length, 0);
});

test("the current song is of the album: the next remaining one plays", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks([track(1), gone(2), gone(3), track(4)], 1);
  await page.settle();
  await page.listen(5);
  page.player.dropAlbum(ALBUM);
  await page.settle();
  assert.deepEqual(page.ids, [1, 4]);
  assert.deepEqual(state(page), [4, true]);
  assert.equal(page.audio.src, "/api/tracks/4/stream");
  assert.deepEqual(page.server.plays.map((p) => [p.trackId, p.skipped]), [[2, false]]);
});

test("a paused player stays paused on the next remaining song", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks([gone(1), track(2)]);
  await page.settle();
  page.player.pause();
  await page.settle();
  page.player.dropAlbum(ALBUM);
  await page.settle();
  assert.deepEqual(state(page), [2, false]);
  assert.equal(page.audio.paused, true);
});

test("with nothing following, the last remaining song is shown paused", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks([track(1), gone(2)], 1);
  await page.settle();
  page.player.dropAlbum(ALBUM);
  await page.settle();
  assert.deepEqual(page.ids, [1]);
  assert.deepEqual(state(page), [1, false]);
});

test("nothing left stops the player, also after a reload", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks([gone(1), gone(2)]);
  await page.advance(1000);
  page.player.dropAlbum(ALBUM);
  await page.advance(1000);
  assert.deepEqual(page.ids, []);
  assert.deepEqual(state(page), [undefined, false]);
  assert.equal(page.audio.getAttribute("src"), null);
  const again = await page.reload();
  assert.deepEqual(again.ids, []);
});

test("shuffle keeps the order to go back to, and the queue is stored without the songs", async (t) => {
  const page = await openPlayer(t);
  const list = [track(1), gone(2), track(3), track(4), gone(5), track(6)];
  page.server.add(...list);
  page.player.playTracks(list);
  page.player.toggleShuffle();
  page.player.dropAlbum(ALBUM);
  await page.advance(1000);
  const again = await page.reload();
  assert.equal(again.player.shuffled, true);
  assert.deepEqual([...again.ids].sort(), [1, 3, 4, 6]);
  again.player.toggleShuffle();
  assert.deepEqual(again.ids, [1, 3, 4, 6]);
});

test("the Android app gets the queue without the album", async (t) => {
  const app = new FakeNativeApp();
  const page = await openPlayer(t, { native: app });
  page.player.playTracks([gone(1), track(2), gone(3)]);
  await page.advance(1000);
  page.player.pause();
  await page.advance(1000);
  page.player.dropAlbum(ALBUM);
  await page.advance(1000);
  assert.deepEqual(app.queue!.tracks.map((x) => x.id), [2]);
  assert.equal(app.playing, false);
  assert.deepEqual(state(page), [2, false]);
});

test("a session of the server goes on with the next song", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks([gone(1), track(2)]);
  await page.settle();
  await page.player.castTo("kitchen");
  await page.advance(1000);
  page.player.dropAlbum(ALBUM);
  await page.advance(1000);
  assert.deepEqual(page.server.session!.tracks!.map((x) => x.id), [2]);
  assert.equal(page.server.session!.status, "playing");
  assert.deepEqual(page.ids, [2]);
});
