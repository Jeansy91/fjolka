import { test } from "node:test";
import assert from "node:assert/strict";
import { openPlayer, type Page } from "./testing/page.ts";
import { track, tracks } from "./testing/server.ts";

const playing = (page: Page) => [page.player.current?.id, page.player.playing];

test("playing a list starts at the given song with its source and media metadata", async (t) => {
  const page = await openPlayer(t);
  const list = tracks(1, 2, 3);
  page.player.playTracks(list, 1, "album:7");
  await page.settle();
  assert.deepEqual(page.ids, [1, 2, 3]);
  assert.equal(page.player.index, 1);
  assert.deepEqual(playing(page), [2, true]);
  assert.equal(page.player.duration, 200);
  assert.equal(page.player.context, "album:7");
  assert.equal(page.player.owning, true);
  assert.deepEqual(page.player.upNext.map((x) => x.id), [3]);
  assert.equal(page.audio.src, "/api/tracks/2/stream");
  assert.equal(page.media.metadata.title, "Song 2");
  assert.equal(page.media.metadata.artwork[0].src, "/api/albums/2/cover?size=256&v=1");
  // The queue is a copy: the caller's list stays as it was.
  page.player.enqueue(tracks(4));
  assert.equal(list.length, 3);
});

test("the start index is clamped, an empty list changes nothing", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2), 9);
  assert.equal(page.player.index, 1);
  page.player.playTracks(tracks(1, 2), -3);
  assert.equal(page.player.index, 0);
  page.player.playTracks([]);
  assert.deepEqual(page.ids, [1, 2]);
});

test("next and previous walk the queue", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2, 3));
  page.player.next();
  await page.settle();
  assert.deepEqual(playing(page), [2, true]);
  page.player.previous();
  await page.settle();
  assert.deepEqual(playing(page), [1, true]);
});

test("previous restarts a song that is more than three seconds in, and the first song", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2), 1);
  await page.settle();
  await page.listen(3);
  page.player.previous();
  assert.equal(page.player.current!.id, 1, "3 seconds still goes back");
  await page.settle();
  page.player.next();
  await page.settle();
  await page.listen(4);
  page.player.previous();
  assert.equal(page.player.current!.id, 2);
  assert.equal(page.audio.currentTime, 0);
  page.player.playAt(0);
  page.player.previous();
  assert.equal(page.player.index, 0);
});

test("the next song starts when one ends", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2));
  await page.settle();
  page.audio.finish();
  await page.settle();
  assert.deepEqual(playing(page), [2, true]);
});

test("the end of the queue pauses on the last song, at its start; there is no repeat", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2), 1);
  await page.settle();
  await page.listen(10);
  page.audio.finish();
  await page.settle();
  assert.deepEqual(playing(page), [2, false]);
  assert.equal(page.player.currentTime, 0);
  assert.equal(page.audio.currentTime, 0);
  page.player.play();
  await page.settle();
  assert.deepEqual(playing(page), [2, true]);
  page.player.next();
  await page.settle();
  assert.deepEqual(playing(page), [2, false], "next on the last song does the same");
});

test("play, pause and toggle; a pause from outside counts too", async (t) => {
  const page = await openPlayer(t);
  page.player.toggle();
  page.player.play();
  assert.equal(page.audio.calls.length, 0, "nothing to play");
  page.player.playTracks(tracks(1));
  await page.settle();
  page.player.toggle();
  await page.settle();
  assert.equal(page.player.playing, false);
  page.player.toggle();
  await page.settle();
  assert.equal(page.player.playing, true);
  page.audio.pause(); // headset button
  await page.settle();
  assert.equal(page.player.playing, false);
});

test("play next goes right after the current song, enqueue to the end", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2, 3));
  page.player.playNext(tracks(4, 5));
  page.player.enqueue(tracks(6));
  assert.deepEqual(page.ids, [1, 4, 5, 2, 3, 6]);
  page.player.playNext(tracks(7));
  assert.deepEqual(page.ids, [1, 7, 4, 5, 2, 3, 6], "a later play next goes before an earlier one");
  assert.equal(new Set(page.player.keys).size, 7);
  assert.equal(page.player.current!.id, 1);
});

test("play next and enqueue on an empty player start playing", async (t) => {
  const page = await openPlayer(t);
  page.player.playNext(tracks(1));
  await page.settle();
  assert.deepEqual(playing(page), [1, true]);
  page.player.reset();
  page.player.enqueue(tracks(2, 3));
  await page.settle();
  assert.deepEqual(page.ids, [2, 3]);
  assert.deepEqual(playing(page), [2, true]);
});

test("the same song can be queued twice, with its own key", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1));
  page.player.enqueue(tracks(1));
  assert.deepEqual(page.ids, [1, 1]);
  assert.notEqual(page.player.keys[0], page.player.keys[1]);
});

test("only upcoming songs can be removed", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2, 3, 4), 1);
  page.player.remove(0); // before the current one
  page.player.remove(1); // the current one
  page.player.remove(4); // out of range
  assert.deepEqual(page.ids, [1, 2, 3, 4]);
  page.player.remove(2);
  assert.deepEqual(page.ids, [1, 2, 4]);
  assert.equal(page.player.keys.length, 3);
  assert.equal(page.player.current!.id, 2);
});

test("only upcoming songs can be moved, and only among themselves", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2, 3, 4), 1);
  const keys = [...page.player.keys];
  page.player.move(0, 3);
  page.player.move(1, 3);
  page.player.move(3, 1);
  page.player.move(3, 0);
  page.player.move(2, 4);
  assert.deepEqual(page.ids, [1, 2, 3, 4]);
  page.player.move(3, 2);
  assert.deepEqual(page.ids, [1, 2, 4, 3]);
  assert.deepEqual([...page.player.keys], [keys[0], keys[1], keys[3], keys[2]]);
});

test("clearing the upcoming songs keeps what is behind", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2, 3, 4), 1);
  page.player.clearUpcoming();
  assert.deepEqual(page.ids, [1, 2]);
  assert.equal(page.player.keys.length, 2);
  assert.equal(page.player.current!.id, 2);
});

test("jumping to a song plays it from the start; out of range does nothing", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2, 3));
  page.player.pause();
  page.player.playAt(2);
  await page.settle();
  assert.deepEqual(playing(page), [3, true]);
  page.player.playAt(3);
  page.player.playAt(-1);
  assert.equal(page.player.index, 2);
  page.player.playAt(0);
  assert.equal(page.player.index, 0, "also backwards");
});

const ten = () => Array.from({ length: 10 }, (_, i) => track(i + 1));
const sorted = (list: number[]) => [...list].sort((a, b) => a - b);

test("shuffle keeps the current song playing and can be switched off again", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(ten(), 3);
  await page.settle();
  await page.listen(5);
  const key = page.player.keys[3];
  const calls = page.audio.calls.length;
  page.player.toggleShuffle();
  assert.equal(page.player.shuffled, true);
  assert.equal(page.player.index, 0, "nothing was played before it");
  assert.equal(page.player.keys[0], key);
  assert.deepEqual(sorted(page.ids), sorted(ten().map((x) => x.id)));
  assert.equal(page.audio.calls.length, calls, "the audio element is not touched");
  assert.equal(page.player.currentTime, 5);
  page.player.toggleShuffle();
  assert.equal(page.player.shuffled, false);
  assert.deepEqual(page.ids, ten().map((x) => x.id));
  assert.equal(page.player.index, 3);
});

test("shuffling keeps what was played before and what was put in with play next", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(ten());
  page.player.playAt(5);
  page.player.playAt(2);
  page.player.playNext([track(50), track(51)]);
  page.player.toggleShuffle();
  assert.deepEqual(page.ids.slice(0, 5), [1, 6, 3, 50, 51], "played in play order, current, play next");
  assert.equal(page.player.index, 2);
});

test("songs added while shuffled keep their place in the original order", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2, 3));
  page.player.toggleShuffle();
  page.player.enqueue(tracks(4));
  page.player.playNext(tracks(5));
  page.player.toggleShuffle();
  assert.deepEqual(page.ids, [1, 5, 2, 3, 4]);
});

test("songs removed while shuffled don't come back", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2, 3, 4));
  page.player.toggleShuffle();
  page.player.remove(page.ids.indexOf(3));
  page.player.toggleShuffle();
  assert.deepEqual(page.ids, [1, 2, 4]);
});

test("shuffle() starts a random order that goes back to the list's own order", async (t) => {
  const page = await openPlayer(t);
  page.player.shuffle(ten(), "playlist:1");
  await page.settle();
  assert.equal(page.player.shuffled, true);
  assert.equal(page.player.index, 0);
  assert.equal(page.player.context, "playlist:1");
  assert.equal(page.player.playing, true);
  const first = page.player.current!.id;
  page.player.toggleShuffle();
  assert.deepEqual(page.ids, ten().map((x) => x.id));
  assert.equal(page.player.current!.id, first);
});

test("playlist suggestions stay marked and spread out when shuffled", async (t) => {
  const page = await openPlayer(t);
  const list = tracks(1, 2, 3, 4, 5, 6);
  const why = { code: "genre" as const, genre: "Jazz" };
  page.player.playTracks(list, 0, "playlist:1", [undefined, undefined, why, undefined, undefined, why]);
  assert.deepEqual(page.player.suggestionAt(2), why);
  assert.equal(page.player.suggestionAt(1), undefined);
  page.player.toggleShuffle();
  const marked = page.ids.filter((_, i) => page.player.suggestionAt(i));
  assert.deepEqual(sorted(marked), [3, 6]);
  assert.ok(page.player.suggestionAt(5), "the last suggestion comes after the last song");
});

// One song per id; `artist` says whose it is.
const by = (artist: (id: number) => number, n: number) =>
  Array.from({ length: n }, (_, i) => track(i + 1, { artist: { id: artist(i + 1), name: "A" } }));

// Every place where an artist comes again within 8 places.
const tooClose = (artists: number[]) => artists.filter((a, i) => artists.slice(Math.max(i - 7, 0), i).includes(a));

test("shuffle keeps the artists just played away from the mix", async (t) => {
  const page = await openPlayer(t);
  // 20 artists with two songs each; the first seven songs are played.
  page.player.playTracks(by((id) => ((id - 1) % 20) + 1, 40));
  for (let i = 1; i < 7; i++) page.player.next();
  for (let run = 0; run < 50; run++) {
    page.player.toggleShuffle();
    assert.deepEqual(tooClose(page.player.queue.map((x) => x.artist.id)), []);
    page.player.toggleShuffle();
  }
});

test("shuffle keeps artists apart across songs and suggestions", async (t) => {
  const page = await openPlayer(t);
  // 40 songs and 8 suggestions (every sixth) by 24 artists, two of each.
  const suggestion = (i: number) => i % 6 === 5;
  const list = by((id) => ((id - 1) % 24) + 1, 48);
  const why = { code: "genre" as const, genre: "Jazz" };
  page.player.playTracks(list, 0, "playlist:1", list.map((_, i) => (suggestion(i) ? why : undefined)));
  for (let run = 0; run < 50; run++) {
    page.player.toggleShuffle();
    assert.deepEqual(tooClose(page.player.queue.map((x) => x.artist.id)), [], `run ${run}`);
    const marked = page.ids.flatMap((_, i) => (page.player.suggestionAt(i) ? [i] : []));
    assert.equal(marked.length, 8);
    assert.ok(marked.every((at, i) => i === 0 || at - marked[i - 1] <= 8), `${marked}`);
    page.player.toggleShuffle();
  }
});

test("volume is clamped and kept for the next visit; 0 mutes, there is no separate mute", async (t) => {
  const page = await openPlayer(t);
  page.player.setVolume(1.5);
  assert.equal(page.player.volume, 1);
  page.player.setVolume(-1);
  assert.equal(page.player.volume, 0);
  page.player.setVolume(0.3);
  assert.equal(page.audio.volume, 0.3);
  assert.equal(page.local.getItem("fjolka.volume"), "0.3");
  const next = await page.reload();
  assert.equal(next.player.volume, 0.3);
  assert.equal(next.audio.volume, 0.3);
});

test("an unusable stored volume is ignored", async (t) => {
  const page = await openPlayer(t, { before: (local) => local.setItem("fjolka.volume", "7") });
  assert.equal(page.player.volume, 1);
});

test("seeking is limited to zero at the low end; the upper end is not limited", async (t) => {
  const page = await openPlayer(t);
  page.player.seek(10);
  assert.equal(page.player.currentTime, 0, "no song");
  page.player.playTracks(tracks(1));
  page.player.seek(-5);
  assert.equal(page.player.currentTime, 0);
  page.player.seek(NaN);
  page.player.seek(Infinity);
  assert.equal(page.player.currentTime, 0);
  page.player.seek(500);
  assert.equal(page.player.currentTime, 500);
  assert.equal(page.audio.currentTime, 500);
});

test("the media keys drive the player", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2, 3));
  await page.settle();
  page.media.press("nexttrack");
  await page.settle();
  assert.equal(page.player.current!.id, 2);
  page.media.press("previoustrack");
  await page.settle();
  assert.equal(page.player.current!.id, 1);
  page.media.press("pause");
  await page.settle();
  assert.equal(page.player.playing, false);
  page.media.press("play");
  await page.settle();
  assert.equal(page.player.playing, true);
  page.media.press("seekto", { seekTime: 42 });
  assert.equal(page.audio.currentTime, 42);
  page.media.press("seekto");
  assert.equal(page.audio.currentTime, 42);
});

test("AirPlay state follows the element's events", async (t) => {
  const page = await openPlayer(t);
  page.audio.emit("webkitplaybacktargetavailabilitychanged", { availability: "available" });
  Object.assign(page.audio, { webkitCurrentPlaybackTargetIsWireless: true });
  page.audio.emit("webkitcurrentplaybacktargetiswirelesschanged");
  await page.settle();
  assert.equal(page.player.airplayAvailable, true);
  assert.equal(page.player.airplayActive, true);
});

test("handing over to another device pauses and reports the play as not skipped", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2));
  await page.settle();
  await page.listen(5);
  page.player.handOver();
  await page.settle();
  assert.equal(page.player.playing, false);
  assert.deepEqual(page.server.plays.map((p) => [p.trackId, p.skipped]), [[1, false]]);
  page.player.next();
  assert.equal(page.server.plays.length, 1, "not counted as skipped later");
});
