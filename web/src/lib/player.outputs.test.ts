// Handing playback to a Chromecast and back: through the server (serverCast)
// and through the browser's Cast SDK.
import { test, type TestContext } from "node:test";
import assert from "node:assert/strict";
import { openPlayer, type Page, type PageOptions } from "./testing/page.ts";
import { Failure, track, tracks } from "./testing/server.ts";

/** Songs 1-3 playing here, 20 seconds into the first. */
async function playingHere(t: TestContext, options: PageOptions = {}) {
  const page = await openPlayer(t, options);
  page.server.add(...tracks(1, 2, 3));
  page.player.playTracks(tracks(1, 2, 3), 0, "album:1");
  await page.advance(300);
  await page.listen(20);
  return page;
}

/** The same, then moved to a device of the server. */
async function onServer(t: TestContext) {
  const page = await playingHere(t);
  await page.player.castTo("kitchen");
  await page.advance(100);
  return page;
}

/** The server's session changes and the player reads it. */
async function report(page: Page, change: Record<string, unknown>) {
  page.server.session = { ...page.server.session!, ...change };
  await page.advance(2000);
}

const sentSessions = (page: Page) => page.server.sent("PUT /api/cast/player").map((r) => r.body);

test("moving to a device hands over queue, position and the play; local audio stops", async (t) => {
  const page = await onServer(t);
  const [body] = sentSessions(page);
  assert.deepEqual(body.trackIds, [1, 2, 3]);
  assert.deepEqual(body.keys, [...page.player.keys]);
  assert.deepEqual([body.deviceId, body.index, body.position, body.play, body.quality, body.context, body.listenedMs], ["kitchen", 0, 20, true, "original", "album:1", 20000]);
  assert.ok(body.startedAt);
  assert.equal(page.player.remote, true);
  assert.equal(page.player.casting, true);
  assert.equal(page.player.outputName, "Kitchen");
  assert.equal(page.player.playing, true);
  assert.equal(page.audio.paused, true);
  assert.equal(page.audio.getAttribute("src"), null);
  assert.equal(page.server.plays.length, 0, "the server records the play");
  assert.equal(page.local.json("fjolka.playback.progress").playing, false, "a reload must not start music here");
});

test("with a session, commands go to the server and not to the audio element", async (t) => {
  const page = await onServer(t);
  const calls = page.audio.calls.length;
  page.player.pause();
  assert.equal(page.player.playing, false);
  await page.settle();
  page.player.toggle();
  assert.equal(page.player.playing, true);
  await page.settle();
  page.player.next();
  assert.equal(page.player.current!.id, 2);
  await page.settle();
  page.player.playAt(2);
  await page.settle();
  page.player.previous();
  await page.settle();
  page.player.seek(50);
  page.player.seek(60);
  await page.advance(200);
  page.player.setVolume(0.2);
  await page.advance(200);
  assert.deepEqual(page.server.commands, [["pause"], ["play"], ["next"], ["jump", 2], ["previous"], ["seek", 60], ["volume", 0.2]]);
  assert.equal(page.audio.calls.length, calls);
  assert.equal(page.audio.volume, 1, "the device's own volume is kept");
  assert.equal(page.local.getItem("fjolka.volume"), null);
  assert.equal(page.server.plays.length, 0);
});

test("next on the last song pauses the session on it", async (t) => {
  const page = await onServer(t);
  page.player.playAt(2);
  await page.settle();
  page.player.next();
  await page.settle();
  assert.equal(page.player.current!.id, 3);
  assert.equal(page.player.playing, false);
  assert.equal(page.player.currentTime, 0);
  assert.deepEqual(page.server.commands.at(-1), ["next"]);
});

test("the player mirrors the session and counts the position on between readings", async (t) => {
  const page = await onServer(t);
  await report(page, { index: 1, position: 40, volume: 0.7 });
  assert.equal(page.player.current!.id, 2);
  assert.equal(page.player.volume, 0.7);
  const before = page.player.currentTime;
  await page.advance(1000);
  assert.ok(Math.abs(page.player.currentTime - before - 1) <= 0.5);
  await report(page, { status: "paused", muted: true });
  assert.equal(page.player.playing, false);
  assert.equal(page.player.volume, 0);
  const paused = page.player.currentTime;
  await page.advance(1000);
  assert.equal(page.player.currentTime, paused);
});

test("the session's volume shows at once, and a drag sends its last value only", async (t) => {
  const page = await onServer(t);
  await report(page, { muted: true });
  page.serverCast.setVolume(0.3);
  page.serverCast.setVolume(0.6);
  page.serverCast.setVolume(1.4);
  page.serverCast.setVolume(0.7);
  assert.deepEqual([page.serverCast.session!.volume, page.serverCast.session!.muted], [0.7, false]);
  await page.advance(200);
  assert.deepEqual(page.server.commands, [["volume", 0.7]]);
});

test("a tab that doesn't follow the session keeps its own volume", async (t) => {
  const page = await playingHere(t);
  page.server.session = page.server.makeSession(tracks(4, 5));
  await page.advance(30_000);
  assert.equal(page.player.remote, false);
  page.serverCast.setVolume(0.2);
  assert.equal(page.serverCast.session!.volume, 0.2);
  await page.advance(200);
  assert.deepEqual(page.server.commands, [["volume", 0.2]]);
  assert.equal(page.player.volume, 1);
  assert.equal(page.audio.volume, 1);
  assert.equal(page.local.getItem("fjolka.volume"), null);
});

test("queue edits are sent after a moment; a stale queue is read again", async (t) => {
  const page = await onServer(t);
  page.player.enqueue(tracks(4));
  page.player.remove(1);
  await page.advance(300);
  assert.equal(page.server.sent("PUT /api/cast/player/queue").length, 0);
  await page.advance(100);
  const [sent] = page.server.sent("PUT /api/cast/player/queue");
  assert.deepEqual(sent.body.trackIds, [1, 3, 4]);
  assert.equal(sent.body.index, 0);
  page.server.on("PUT /api/cast/player/queue", () => new Failure(409, "stale"));
  page.player.enqueue(tracks(5));
  await page.advance(2500);
  assert.equal(page.toast.message, "scast_stale");
  assert.deepEqual(page.ids, [1, 3, 4], "what the server has replaces the edit");
});

test("stopping the session goes on here at the same spot and takes the play back", async (t) => {
  const page = await onServer(t);
  await report(page, { position: 55 });
  page.server.last = { trackId: 1, index: 0, position: 57, startedAt: "2026-01-01T11:00:00.000Z", listenedMs: 57000, playing: true };
  const position = page.player.currentTime;
  page.player.stopCasting();
  assert.equal(page.player.remote, false);
  assert.equal(page.audio.src, "/api/tracks/1/stream");
  assert.equal(page.audio.currentTime, position);
  await page.settle();
  assert.equal(page.player.playing, true);
  assert.deepEqual(page.server.commands.at(-1), ["stop", 1]);
  await page.advance(100);
  page.player.next();
  await page.settle();
  assert.deepEqual(page.server.plays.map((p) => [p.startedAt, p.playedMs]), [["2026-01-01T11:00:00.000Z", 57000]]);
});

test("a session the server ended leaves the queue here, paused", async (t) => {
  const page = await onServer(t);
  await report(page, { position: 80 });
  page.server.session = null;
  await page.advance(2000);
  assert.equal(page.player.remote, false);
  assert.equal(page.player.playing, false);
  assert.equal(page.player.current!.id, 1);
  assert.ok(page.player.currentTime >= 80);
  assert.equal(page.audio.getAttribute("src"), "/api/tracks/1/stream");
  assert.equal(page.audio.paused, true);
  assert.equal(page.toast.message, "scast_ended");
});

test("if the device can't be reached, playback goes on here", async (t) => {
  const page = await playingHere(t);
  page.server.on("PUT /api/cast/player", () => new Failure(502, "device_unreachable"));
  await page.player.castTo("kitchen");
  await page.advance(100);
  assert.equal(page.player.remote, false);
  assert.equal(page.player.playing, true);
  assert.equal(page.audio.currentTime, 20);
  assert.equal(page.toast.message, "scast_unreachable");
  page.player.next();
  await page.settle();
  assert.equal(page.server.plays[0].playedMs, 20000, "still the same play");
});

test("casting without a song only says so", async (t) => {
  const page = await openPlayer(t);
  await page.player.castTo("kitchen");
  assert.equal(page.player.remote, false);
  assert.equal(page.toast.message, "scast_pick_song");
  assert.equal(sentSessions(page).length, 0);
});

test("a running session is taken over at page load", async (t) => {
  const page = await openPlayer(t, { user: null });
  page.server.session = page.server.makeSession(tracks(4, 5), { index: 1, position: 33, context: "album:2" });
  page.player.resume(1);
  await page.settle();
  assert.equal(page.player.remote, true);
  assert.deepEqual(page.ids, [4, 5]);
  assert.equal(page.player.current!.id, 5);
  assert.equal(page.player.currentTime, 33);
  assert.equal(page.player.context, "album:2");
  assert.equal(page.player.playing, true);
  assert.equal(page.player.owning, false, "looking on doesn't make this tab the player");
});

test("signing out stops the server's session, reset only lets go", async (t) => {
  const page = await onServer(t);
  page.player.reset();
  await page.settle();
  assert.equal(page.player.remote, false);
  assert.deepEqual(page.server.commands, []);
  page.player.resume(1);
  await page.settle();
  assert.equal(page.player.remote, true);
  page.player.signOut();
  await page.settle();
  assert.deepEqual(page.server.commands, [["stop"]]);
  assert.equal(page.local.getItem("fjolka.playback.queue"), null);
});

/** The current song on the receiver, via the browser's Cast SDK. */
async function onReceiver(t: TestContext) {
  const page = await playingHere(t, { castSdk: true });
  page.sdk.connect(0.4);
  await page.advance(100);
  return page;
}

const loaded = (page: Page) => page.sdk.loads.at(-1);

test("connecting a receiver moves the song over at its position; local audio stops", async (t) => {
  const page = await onReceiver(t);
  assert.equal(page.player.casting, true);
  assert.equal(page.player.remote, false);
  assert.equal(page.player.outputName, "Living room");
  assert.equal(page.player.volume, 0.4);
  assert.equal(page.audio.paused, true);
  assert.equal(page.audio.getAttribute("src"), null);
  assert.equal(loaded(page).media.contentId, "http://fjolka.test/api/cast/token/tracks/1/stream");
  assert.equal(loaded(page).currentTime, 20);
  assert.equal(loaded(page).autoplay, true);
  assert.equal(page.player.playing, true);
  // Connecting itself stores nothing; the receiver's first word does.
  assert.equal(page.local.json("fjolka.playback.progress").casting, false);
  page.sdk.state("PLAYING");
  assert.equal(page.local.json("fjolka.playback.progress").casting, true);
});

test("on the receiver, commands go there and the position comes from there", async (t) => {
  const page = await onReceiver(t);
  const calls = page.audio.calls.length;
  page.player.pause();
  page.sdk.state("PAUSED");
  assert.equal(page.player.playing, false);
  page.player.play();
  page.sdk.state("PLAYING");
  assert.equal(page.player.playing, true);
  page.player.seek(100);
  page.player.setVolume(0.9);
  assert.deepEqual(page.sdk.calls, ["play/pause", "play/pause", "seek 100", "volume 0.9"]);
  await page.advance(1000);
  page.sdk.time(101);
  assert.equal(page.player.currentTime, 101);
  page.sdk.volume(0.1);
  assert.equal(page.player.volume, 0.1);
  assert.equal(page.audio.calls.length, calls);
});

test("listening on the receiver counts, jumps don't", async (t) => {
  const page = await onReceiver(t);
  for (let at = 21; at <= 30; at++) {
    await page.advance(1000);
    page.sdk.time(at);
  }
  await page.advance(1000);
  page.sdk.time(150);
  page.player.next();
  await page.settle();
  assert.deepEqual(page.server.plays.map((p) => [p.trackId, p.playedMs]), [[1, 30000]]);
});

test("the receiver's end of a song loads the next; after the last it shows it again, paused", async (t) => {
  const page = await onReceiver(t);
  page.sdk.idle("FINISHED");
  await page.advance(100);
  assert.equal(page.player.current!.id, 2);
  assert.match(loaded(page).media.contentId, /\/tracks\/2\/stream$/);
  page.player.playAt(2);
  await page.advance(100);
  page.sdk.idle("FINISHED");
  await page.advance(100);
  assert.equal(page.player.current!.id, 3);
  assert.equal(page.player.playing, false);
  assert.equal(page.player.currentTime, 0);
  assert.equal(loaded(page).autoplay, false);
});

test("a song the receiver can't play is tried as a transcode, then skipped", async (t) => {
  const page = await onReceiver(t);
  page.sdk.idle("ERROR");
  await page.advance(100);
  assert.match(loaded(page).media.contentId, /\/tracks\/1\/stream\?format=mp3&bitrate=320&start=20\.0$/);
  page.sdk.idle("ERROR");
  await page.advance(100);
  assert.equal(page.player.current!.id, 2);
});

test("disconnecting goes on here at the receiver's position with the device's volume", async (t) => {
  const page = await onReceiver(t);
  await page.advance(1000);
  page.sdk.time(64);
  page.sdk.end();
  await page.settle();
  assert.equal(page.player.casting, false);
  assert.equal(page.audio.src, "/api/tracks/1/stream");
  assert.equal(page.audio.currentTime, 64);
  assert.equal(page.player.playing, true);
  assert.equal(page.player.volume, 1);
  assert.equal(page.audio.volume, 1);
});

test("disconnecting a paused receiver stays paused here", async (t) => {
  const page = await onReceiver(t);
  page.player.pause();
  page.sdk.state("PAUSED");
  page.sdk.end();
  await page.settle();
  assert.equal(page.audio.src, "/api/tracks/1/stream");
  assert.equal(page.player.playing, false);
  assert.equal(page.audio.paused, true);
});

test("after a reload the returning session is adopted without loading anew", async (t) => {
  const page = await onReceiver(t);
  const next = await page.reload();
  await next.advance(300);
  assert.equal(next.player.playing, false);
  assert.equal(next.audio.paused, true, "this device stays quiet meanwhile");
  next.sdk.resume({ path: "/tracks/2/stream", time: 90 });
  await next.advance(100);
  assert.equal(next.player.current!.id, 2, "the receiver had moved on within the queue");
  assert.equal(next.player.currentTime, 90);
  assert.equal(next.player.playing, true);
  assert.equal(next.sdk.loads.length, 0);
  assert.equal(next.audio.getAttribute("src"), null);
});

test("if no session comes back after a reload, the player gives up waiting after eight seconds", async (t) => {
  const page = await onReceiver(t);
  const next = await page.reload();
  await next.advance(300);
  assert.equal(next.local.json("fjolka.playback.progress").casting, true);
  await next.advance(8000);
  assert.equal(next.session.json("fjolka.playback.progress").casting, false);
  assert.equal(next.player.playing, false);
  assert.equal(next.audio.src, "/api/tracks/1/stream", "loaded here, but not started");
  assert.ok(!next.audio.calls.includes("play"));
  next.player.play();
  await next.settle();
  assert.equal(next.player.playing, true);
});

test("moving from the receiver to a server device ends the SDK session", async (t) => {
  const page = await onReceiver(t);
  await page.player.castTo("kitchen");
  await page.advance(100);
  assert.equal(page.player.remote, true);
  assert.ok(page.sdk.calls.includes("end session"));
  assert.equal(page.audio.getAttribute("src"), null, "nothing starts locally");
  assert.equal(sentSessions(page)[0].position, 20);
});

test("choosing a receiver in the browser while the server casts ends the server's session", async (t) => {
  const page = await playingHere(t, { castSdk: true });
  await page.player.castTo("kitchen");
  await page.advance(100);
  page.sdk.connect();
  await page.advance(200);
  assert.equal(page.player.remote, false);
  assert.equal(page.player.casting, true);
  assert.deepEqual(page.server.commands.at(-1), ["stop", 1]);
  assert.match(loaded(page).media.contentId, /\/tracks\/1\/stream$/);
});

test("reset while on the receiver stops it", async (t) => {
  const page = await onReceiver(t);
  page.player.reset();
  assert.ok(page.sdk.calls.includes("stop"));
  assert.deepEqual(page.ids, []);
});

test("a cover-less song has no artwork", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks([track(1, { hasCover: false })]);
  assert.deepEqual(page.media.metadata.artwork, []);
});
