// Stream sources, songs that don't play, play reports and the radio.
import { test, type TestContext } from "node:test";
import assert from "node:assert/strict";
import type { RadioBatch } from "./api/index.ts";
import { openPlayer, START, type Page } from "./testing/page.ts";
import { Failure, slowStream, track, tracks } from "./testing/server.ts";

const iso = (ms: number) => new Date(ms).toISOString();

test("the original is streamed when the browser can play it, a transcode otherwise", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks([track(1), track(2, { format: "flac" })]);
  assert.equal(page.audio.src, "/api/tracks/1/stream");
  page.player.next();
  assert.equal(page.audio.src, "/api/tracks/2/stream?format=mp3&bitrate=320");
});

test("the player knows whether the original or a transcode sounds", async (t) => {
  const page = await openPlayer(t);
  assert.equal(page.player.streamsOriginal, false, "nothing is loaded");
  page.player.playTracks([track(1), track(2, { format: "flac" })]);
  assert.equal(page.player.streamsOriginal, true);
  page.player.next();
  assert.equal(page.player.streamsOriginal, false);
  page.player.playAt(0);
  await page.settle();
  page.audio.fail();
  await page.settle();
  assert.equal(page.player.streamsOriginal, false, "the fallback is a transcode");
});

test("the quality setting picks the bitrate", async (t) => {
  const page = await openPlayer(t, { before: (local) => local.setItem("fjolka.quality", "low") });
  page.player.playTracks(tracks(1));
  assert.equal(page.audio.src, "/api/tracks/1/stream?format=mp3&bitrate=96");
});

test("without transcoding on the server the original goes out anyway", async (t) => {
  const page = await openPlayer(t, { transcoding: false });
  page.player.playTracks([track(1, { format: "flac" })]);
  assert.equal(page.audio.src, "/api/tracks/1/stream");
});

test("seeking past what a transcode has delivered starts the stream anew there", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks([track(1, { format: "flac" })]);
  await page.settle();
  page.audio.buffered_ = [[0, 30]];
  page.player.seek(20);
  assert.equal(page.audio.currentTime, 20);
  assert.equal(page.audio.src, "/api/tracks/1/stream?format=mp3&bitrate=320");
  page.player.seek(100);
  assert.equal(page.audio.src, "/api/tracks/1/stream?format=mp3&bitrate=320&start=100.0");
  await page.settle();
  await page.listen(2);
  assert.equal(page.player.currentTime, 102, "positions count from the stream's start");
  page.audio.duration = 33;
  page.audio.emit("durationchange");
  await page.settle();
  assert.equal(page.player.duration, 200, "a transcode's duration is not trusted");
  page.player.pause();
  await page.settle();
  page.player.seek(10);
  await page.settle();
  assert.equal(page.audio.src, "/api/tracks/1/stream?format=mp3&bitrate=320&start=10.0");
  assert.equal(page.player.playing, false, "a paused seek stays paused");
});

/** The current song is there far enough ahead. */
async function buffered(page: Page) {
  page.audio.readyState = 4;
  page.audio.buffered_ = [[0, 200]];
  await page.listen(1);
}

const stream = (page: Page, id: number) => page.server.sent(`GET /api/tracks/${id}/stream`);

/** Where the element's source comes from: the address, or "copy" for one fetched ahead. */
const source = (page: Page) => (page.blobs.has(page.audio.src) ? "copy" : page.audio.src);

test("the next song is fetched completely while the current one plays, and starts from that copy", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2, 3, 4, 5));
  await page.settle();
  await buffered(page);
  await buffered(page);
  assert.equal(stream(page, 2).length, 1);
  assert.equal(stream(page, 2)[0].priority, "low");
  assert.equal(stream(page, 2)[0].cache, "no-store");
  assert.equal(page.audio.src, "/api/tracks/1/stream");
  page.audio.finish();
  await page.settle();
  assert.equal(source(page), "copy");
  assert.equal(page.blobs.get(page.audio.src)!.type, "audio/flac", "the type the server sent");
  assert.equal(page.blobs.get(page.audio.src)!.size, 1000);
  assert.equal(page.player.playing, true);
  const first = page.audio.src;
  // A copy needs no bandwidth: the list is filled up at once.
  assert.equal(stream(page, 5).length, 0);
  await page.listen(1);
  assert.equal(stream(page, 5).length, 1);
  assert.ok(page.blobs.has(first), "still in use");
  page.player.next();
  await page.settle();
  assert.equal(source(page), "copy");
  assert.ok(!page.blobs.has(first));
  assert.equal(page.blobs.size, 3);
});

/** Streams of a song that the test sends itself, one for every request. */
function held(page: Page, id: number) {
  const made: ReturnType<typeof slowStream>[] = [];
  page.server.on(`GET /api/tracks/${id}/stream`, () => {
    const slow = slowStream();
    made.push(slow);
    return slow.response;
  });
  return made;
}

async function finishStream(page: Page, slow: ReturnType<typeof slowStream>) {
  slow.end();
  await page.settle();
}

const asked = (page: Page, ...ids: number[]) => ids.map((id) => stream(page, id).length);

async function playing(t: TestContext, ...ids: number[]) {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(...ids));
  await page.settle();
  return page;
}

test("the next three songs are fetched one after another, the fourth only when a song started", async (t) => {
  const page = await playing(t, 1, 2, 3, 4, 5, 6);
  const two = held(page, 2);
  const three = held(page, 3);
  const four = held(page, 4);
  await buffered(page);
  assert.deepEqual(asked(page, 2, 3, 4), [1, 0, 0]);
  await finishStream(page, two[0]);
  assert.deepEqual(asked(page, 2, 3, 4), [1, 1, 0], "without waiting for the player");
  await finishStream(page, three[0]);
  await finishStream(page, four[0]);
  await buffered(page);
  assert.deepEqual(asked(page, 2, 3, 4, 5), [1, 1, 1, 0]);
  assert.equal(page.blobs.size, 3);
  page.player.next();
  await page.settle();
  await page.listen(1);
  assert.deepEqual(asked(page, 5, 6), [1, 0]);
});

test("skipping twice plays copies and fills up again", async (t) => {
  const page = await playing(t, 1, 2, 3, 4, 5, 6);
  await buffered(page);
  page.player.next();
  assert.equal(source(page), "copy");
  page.player.next();
  assert.equal(source(page), "copy");
  await page.settle();
  await page.listen(1);
  assert.deepEqual(asked(page, 2, 3, 4, 5, 6), [1, 1, 1, 1, 1]);
  assert.equal(page.blobs.size, 4, "the current song and three more");
  page.player.signOut();
  assert.equal(page.blobs.size, 0);
});

test("skipping to a ready copy keeps the download of the song after it", async (t) => {
  const page = await playing(t, 1, 2, 3, 4);
  const three = held(page, 3);
  await buffered(page);
  page.player.next();
  await page.settle();
  await page.listen(1);
  assert.equal(source(page), "copy");
  assert.equal(stream(page, 3)[0].signal!.aborted, false);
  await finishStream(page, three[0]);
  assert.deepEqual(asked(page, 3, 4), [1, 1]);
  assert.equal(page.blobs.size, 3);
});

test("a song that is streamed stops the unfinished download and keeps the complete ones", async (t) => {
  const page = await playing(t, 1, 2, 3, 4);
  held(page, 3);
  await buffered(page);
  page.player.playAt(2);
  await page.settle();
  assert.equal(page.audio.src, "/api/tracks/3/stream");
  assert.equal(stream(page, 3)[0].signal!.aborted, true);
  assert.equal(page.blobs.size, 1);
  await page.advance(20_000);
  assert.deepEqual(asked(page, 3, 4), [1, 0]);
  await buffered(page);
  assert.deepEqual(asked(page, 4), [1]);
  assert.equal(page.blobs.size, 1, "what is no longer to come is gone");
});

test("reordering keeps the copies still wanted and fetches the nearest missing song first", async (t) => {
  const page = await playing(t, 1, 2, 3, 4);
  await buffered(page);
  page.player.move(3, 1);
  await buffered(page);
  page.player.toggleShuffle();
  await buffered(page);
  assert.deepEqual(asked(page, 2, 3, 4), [1, 1, 1]);
  assert.equal(page.blobs.size, 3);

  const six = held(page, 6);
  const seven = held(page, 7);
  page.player.playTracks(tracks(5, 8, 6));
  await page.settle();
  await buffered(page);
  page.player.playNext(tracks(7));
  await buffered(page);
  assert.equal(stream(page, 6)[0].signal!.aborted, true);
  assert.deepEqual(asked(page, 7, 6), [1, 1]);
  await finishStream(page, seven[0]);
  assert.deepEqual(asked(page, 7, 6, 8), [1, 2, 1]);
  await finishStream(page, six[1]);
  assert.equal(page.blobs.size, 3);
});

test("copies stay within the memory limit, without asking again and again", async (t) => {
  const page = await playing(t, 1, 2, 3, 4, 5, 6);
  for (let id = 2; id <= 6; id++) {
    page.server.on(`GET /api/tracks/${id}/stream`, () => new Response("song", { headers: { "Content-Length": String(90 * 1024 * 1024) } }));
  }
  await buffered(page);
  await page.advance(20_000);
  await buffered(page);
  await buffered(page);
  assert.deepEqual(asked(page, 2, 3, 4, 5), [1, 1, 1, 0]);
  assert.equal(page.blobs.size, 2);
  page.player.next();
  await page.settle();
  await page.listen(1);
  await page.listen(1);
  assert.deepEqual(asked(page, 4, 5), [2, 1], "there is room for one more now");
  assert.equal(page.blobs.size, 3, "the current song doesn't count");
});

test("a song that can't be had doesn't block the ones after it", async (t) => {
  const page = await playing(t, 1, 2, 3, 4);
  page.server.on("GET /api/tracks/2/stream", () => new Failure(500));
  const three = held(page, 3);
  await buffered(page);
  three[0].break();
  await page.settle();
  assert.deepEqual(asked(page, 2, 3, 4), [1, 1, 1]);
  await page.advance(15_000);
  await buffered(page);
  assert.deepEqual(asked(page, 2, 3, 4), [1, 2, 1]);
});

test("a retry waits for the download under way and then goes first", async (t) => {
  const page = await playing(t, 1, 2, 3, 4);
  const two = held(page, 2);
  const three = held(page, 3);
  await buffered(page);
  two[0].break();
  await page.advance(15_000);
  await buffered(page);
  assert.equal(stream(page, 3)[0].signal!.aborted, false);
  assert.deepEqual(asked(page, 2, 3, 4), [1, 1, 0]);
  await finishStream(page, three[0]);
  assert.deepEqual(asked(page, 2, 4), [2, 0]);
});

test("a song queued twice is fetched once", async (t) => {
  const page = await playing(t, 1, 2, 2, 3);
  await buffered(page);
  assert.deepEqual(asked(page, 2, 3), [1, 1]);
  assert.equal(page.blobs.size, 2);
  page.player.next();
  await page.settle();
  const copy = page.audio.src;
  await page.listen(1);
  page.player.next();
  assert.equal(page.audio.src, copy);
  assert.ok(page.blobs.has(copy));
  assert.deepEqual(asked(page, 2), [1]);
  page.player.signOut();
  assert.equal(page.blobs.size, 0);
});

test("nothing is fetched before the current song is far enough ahead", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2));
  await page.settle();
  await page.listen(6);
  assert.equal(stream(page, 2).length, 0, "not ready to play");
  page.audio.readyState = 4;
  page.audio.buffered_ = [[0, 20]];
  await page.listen(1);
  await page.advance(1000);
  assert.equal(stream(page, 2).length, 0, "thirteen seconds ahead");
  page.audio.buffered_ = [[0, 22]];
  await page.advance(500);
  assert.equal(stream(page, 2).length, 1);
});

test("the end of the song counts as far enough", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2));
  await page.settle();
  page.audio.readyState = 4;
  page.audio.duration = 3;
  page.audio.buffered_ = [[0, 2.8]];
  await page.listen(1);
  assert.equal(stream(page, 2).length, 1);
});

test("a live transcode is only a little ahead: the next song waits until the browser is idle", async (t) => {
  const page = await openPlayer(t);
  const slow = slowStream();
  page.server.on("GET /api/tracks/2/stream", () => slow.response);
  page.player.playTracks([track(1, { format: "flac" }), track(2)]);
  await page.settle();
  page.audio.readyState = 4;
  page.audio.duration = Infinity;
  const play = async (seconds: number) => {
    for (let i = 0; i < seconds; i++) {
      page.audio.buffered_ = [[0, page.audio.currentTime + 3.3]];
      await page.listen(1);
    }
    await page.advance(500);
  };
  await play(8);
  assert.equal(stream(page, 2).length, 0, "still loading");
  page.audio.networkState = 1;
  await play(1);
  assert.equal(stream(page, 2).length, 1);
  page.audio.networkState = 2;
  slow.send();
  await page.settle();
  slow.send();
  slow.end();
  await page.advance(2000);
  assert.equal(page.blobs.size, 0, "held");
  page.audio.networkState = 1;
  await page.advance(500);
  assert.equal(page.blobs.size, 1);
});

test("the download holds while the current song runs dry", async (t) => {
  const page = await openPlayer(t);
  const slow = slowStream();
  page.server.on("GET /api/tracks/2/stream", () => slow.response);
  page.player.playTracks(tracks(1, 2));
  await page.settle();
  await buffered(page);
  page.audio.readyState = 2;
  slow.send();
  await page.settle();
  slow.send(); // the read that was waiting took the first; this one stays
  slow.end();
  await page.advance(2000);
  assert.equal(page.blobs.size, 0);
  page.audio.readyState = 4;
  await page.advance(500);
  assert.equal(page.blobs.size, 1);
  assert.equal([...page.blobs.values()][0].size, 2000);
});

test("a changed queue, shuffle or quality switches the download", async (t) => {
  const page = await openPlayer(t);
  page.server.on("GET /api/tracks/2/stream", () => slowStream().response);
  page.player.playTracks(tracks(1, 2));
  await page.settle();
  await buffered(page);
  page.player.playNext(tracks(3));
  await buffered(page);
  assert.equal(stream(page, 2)[0].signal!.aborted, true);
  assert.equal(stream(page, 3).length, 1);
  assert.equal(page.blobs.size, 1);
  page.streaming.setQuality("low");
  await buffered(page);
  assert.equal(stream(page, 3)[1].query.get("bitrate"), "96");
  assert.equal(page.blobs.size, 1, "the former copy is gone");
  page.player.clearUpcoming();
  page.player.enqueue(tracks(4, 5, 6, 7));
  page.player.toggleShuffle();
  await buffered(page);
  const next = page.player.queue[1].id;
  assert.equal(stream(page, next).length, 1);
  assert.equal(page.blobs.size, 3);
  page.player.next();
  await page.settle();
  assert.equal(source(page), "copy");
  assert.equal(page.blobs.size, 3);
});

test("skipping while the download is unfinished aborts it and streams normally", async (t) => {
  const page = await openPlayer(t);
  page.server.on("GET /api/tracks/2/stream", () => slowStream().response);
  page.player.playTracks(tracks(1, 2));
  await page.settle();
  await buffered(page);
  page.player.next();
  await page.settle();
  assert.equal(page.audio.src, "/api/tracks/2/stream");
  assert.equal(stream(page, 2)[0].signal!.aborted, true);
  await page.advance(20_000);
  assert.equal(stream(page, 2).length, 1);
  assert.equal(page.blobs.size, 0);
});

test("a song the server refuses or that is too large is not asked for again", async (t) => {
  const page = await openPlayer(t);
  page.server.on("GET /api/tracks/2/stream", () => new Failure(500));
  const huge = slowStream({ "Content-Length": String(100 * 1024 * 1024 + 1) });
  page.server.on("GET /api/tracks/4/stream", () => huge.response);
  const endless = slowStream();
  page.server.on("GET /api/tracks/6/stream", () => endless.response);
  for (const [current, next] of [[1, 2], [3, 4], [5, 6]]) {
    page.player.playTracks(tracks(current, next));
    await page.settle();
    await buffered(page);
    if (next === 6) {
      endless.send(60 * 1024 * 1024);
      await page.settle();
      endless.send(60 * 1024 * 1024);
      await page.settle();
    }
    await page.advance(20_000);
    await buffered(page);
    assert.equal(stream(page, next).length, 1);
    assert.equal(stream(page, next)[0].signal!.aborted, true);
    assert.equal(page.blobs.size, 0);
    page.player.next();
    assert.equal(page.audio.src, `/api/tracks/${next}/stream`);
  }
});

test("a download the network broke is tried again after 15 seconds", async (t) => {
  const page = await openPlayer(t);
  const slow = slowStream();
  page.server.on("GET /api/tracks/2/stream", () => (stream(page, 2).length > 1 ? new Response("song") : slow.response));
  page.player.playTracks(tracks(1, 2));
  await page.settle();
  await buffered(page);
  slow.break();
  await page.advance(14_000);
  await buffered(page);
  assert.equal(stream(page, 2).length, 1);
  await page.advance(1000);
  await buffered(page);
  assert.equal(stream(page, 2).length, 2);
  assert.equal(page.blobs.size, 1);
});

test("the copy of a transcode is sought in locally", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks([track(1), track(2, { format: "flac" })]);
  await page.settle();
  await buffered(page);
  page.player.next();
  assert.equal(source(page), "copy");
  const copy = page.audio.src;
  // Before the metadata is there, nothing is seekable yet.
  page.player.seek(100);
  assert.equal(page.audio.src, copy);
  assert.equal(page.audio.currentTime, 100);
  page.audio.duration = 33;
  page.audio.emit("durationchange");
  await page.settle();
  assert.equal(page.player.duration, 200, "a transcode's duration is still not trusted");
  await page.listen(2);
  page.player.seek(10);
  assert.equal(page.audio.currentTime, 10);
  assert.equal(page.audio.src, copy);
  assert.equal(stream(page, 2).length, 1);
});

test("a seek that restarts a streamed transcode keeps the next song's copy", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks([track(1, { format: "flac" }), track(2)]);
  await page.settle();
  await buffered(page);
  assert.equal(page.blobs.size, 1);
  page.audio.buffered_ = [[0, 30]];
  page.player.seek(100);
  await page.settle();
  assert.equal(page.audio.src, "/api/tracks/1/stream?format=mp3&bitrate=320&start=100.0");
  await buffered(page);
  page.player.next();
  assert.equal(source(page), "copy");
  assert.equal(stream(page, 2).length, 1);
});

test("a broken copy falls back to the network at the same position", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2));
  await page.settle();
  await buffered(page);
  page.player.next();
  await page.settle();
  await page.listen(12);
  page.audio.fail();
  await page.settle();
  assert.equal(page.audio.src, "/api/tracks/2/stream", "the original, not yet given up");
  assert.equal(page.audio.currentTime, 12);
  assert.equal(page.player.playing, true);
  assert.equal(page.blobs.size, 0);
  page.audio.fail();
  await page.settle();
  assert.equal(page.audio.src, "/api/tracks/2/stream?format=mp3&bitrate=320&start=12.0");
});

test("AirPlay gets the network's stream, and nothing is fetched ahead for it", async (t) => {
  const page = await openPlayer(t);
  const airplay = async (on: boolean) => {
    Object.assign(page.audio, { webkitCurrentPlaybackTargetIsWireless: on });
    page.audio.emit("webkitcurrentplaybacktargetiswirelesschanged");
    await page.settle();
  };
  page.player.playTracks(tracks(1, 2, 3));
  await page.settle();
  await buffered(page);
  page.player.next();
  await page.settle();
  await page.listen(12);
  await airplay(true);
  assert.equal(page.audio.src, "/api/tracks/2/stream");
  assert.equal(page.audio.currentTime, 12);
  assert.equal(page.player.playing, true);
  assert.equal(page.blobs.size, 0);
  const asked = stream(page, 3).length;
  await buffered(page);
  assert.equal(stream(page, 3).length, asked);
  await airplay(false);
  await buffered(page);
  assert.equal(stream(page, 3).length, asked + 1);
});

test("signing out drops the copies", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2, 3));
  await page.settle();
  await buffered(page);
  page.player.next();
  await page.settle();
  await page.listen(1);
  assert.equal(page.blobs.size, 2);
  page.player.signOut();
  assert.equal(page.blobs.size, 0);
});

test("casting drops the copies and the download", async (t) => {
  const page = await openPlayer(t, { castSdk: true });
  page.server.on("GET /api/tracks/3/stream", () => slowStream().response);
  page.player.playTracks(tracks(1, 2, 3));
  await page.settle();
  await buffered(page);
  page.player.next();
  await page.settle();
  await page.listen(1);
  assert.equal(page.blobs.size, 1);
  page.sdk.connect(0.4);
  await page.advance(100);
  assert.equal(page.player.casting, true);
  assert.equal(page.blobs.size, 0);
  assert.equal(stream(page, 3)[0].signal!.aborted, true);
});

test("with data saving on nothing is fetched ahead", async (t) => {
  const page = await openPlayer(t);
  Object.assign(page.navigator, { connection: { saveData: true } });
  page.player.playTracks(tracks(1, 2));
  await page.settle();
  await buffered(page);
  assert.equal(stream(page, 2).length, 0);
});

test("the last song of the queue has nothing to fetch ahead", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2));
  await page.settle();
  await buffered(page);
  page.player.next();
  await page.settle();
  await buffered(page);
  assert.equal(page.server.requests.filter((r) => r.path.endsWith("/stream")).length, 1);
  assert.equal(page.blobs.size, 1);
  page.audio.finish();
  await page.settle();
  assert.equal(page.player.playing, false);
});

test("an original that fails is tried once as a transcode, at the same position", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2));
  await page.settle();
  await page.listen(12);
  page.audio.fail();
  await page.settle();
  assert.equal(page.audio.src, "/api/tracks/1/stream?format=mp3&bitrate=320&start=12.0");
  assert.equal(page.player.playing, true);
  page.audio.fail();
  await page.settle();
  assert.equal(page.player.current!.id, 2);
  assert.equal(page.toast.message, 'play_failed_next {"title":"Song 1"}');
  assert.deepEqual(page.server.plays.map((p) => [p.trackId, p.playedMs, p.skipped]), [[1, 12000, false]]);
});

/** Lets the current song fail for good. */
async function broken(page: Page) {
  page.audio.fail();
  await page.settle();
}

test("after five songs in a row that don't play, the player stops", async (t) => {
  const page = await openPlayer(t, { transcoding: false });
  page.player.playTracks(tracks(1, 2, 3, 4, 5, 6, 7));
  for (let i = 0; i < 5; i++) await broken(page);
  assert.equal(page.player.current!.id, 5);
  assert.equal(page.player.playing, false);
  assert.equal(page.toast.message, 'play_failed {"title":"Song 5"}');
  // Pressing play loads it again and starts counting anew.
  page.audio.error = null;
  page.player.play();
  await page.settle();
  assert.equal(page.player.playing, true);
  await broken(page);
  assert.equal(page.player.current!.id, 6);
});

test("a song that plays resets the count of failures", async (t) => {
  const page = await openPlayer(t, { transcoding: false });
  page.player.playTracks(tracks(1, 2, 3, 4, 5, 6, 7, 8));
  for (let i = 0; i < 4; i++) await broken(page);
  await page.listen(1);
  page.player.next();
  for (let i = 0; i < 4; i++) await broken(page);
  assert.equal(page.player.current!.id, 8);
  await broken(page);
  assert.equal(page.toast.message, 'play_failed {"title":"Song 8"}', "the last song of the queue stops too");
});

test("when the server can't be reached the player stays on the song, without a message", async (t) => {
  const page = await openPlayer(t, { transcoding: false });
  page.server.on("GET /api/auth/status", () => new Failure(502));
  page.player.playTracks(tracks(1, 2));
  await broken(page);
  assert.equal(page.player.current!.id, 1);
  assert.equal(page.player.playing, false);
  assert.equal(page.toast.message, "");
  page.navigator.onLine = false;
  await broken(page);
  assert.equal(page.player.current!.id, 1);
});

test("a refused start by the listener leaves the player paused, without waiting for a click", async (t) => {
  const page = await openPlayer(t);
  page.audio.refuse = "NotAllowedError";
  page.player.playTracks(tracks(1));
  await page.settle();
  assert.equal(page.player.playing, false);
  // Only an automatic start waits for a click (see the persistence tests).
  page.audio.refuse = null;
  await page.window("click", { composedPath: () => [] });
  assert.equal(page.player.playing, false);
});

test("leaving a song reports it, marked as skipped, with the time heard", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2), 0, "album:3");
  await page.settle();
  await page.listen(30);
  page.player.next();
  await page.settle();
  assert.deepEqual(page.server.plays, [{ trackId: 1, startedAt: iso(START), playedMs: 30000, durationMs: 200000, skipped: true, context: "album:3" }]);
});

test("a song that ends is reported once, not skipped", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2));
  await page.settle();
  await page.listen(200);
  page.audio.finish();
  await page.settle();
  assert.deepEqual(page.server.plays.map((p) => [p.trackId, p.playedMs, p.skipped]), [[1, 200000, false]]);
});

test("leaving after 90 percent of a song is no skip", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2, 3));
  await page.settle();
  await page.listen(180);
  page.player.next();
  await page.settle();
  await page.listen(179);
  page.player.next();
  await page.settle();
  assert.deepEqual(page.server.plays.map((p) => p.skipped), [false, true]);
});

test("less than a second is not reported, and seeking is not listening", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2, 3));
  await page.settle();
  await page.listen(0.9);
  page.player.next();
  await page.settle();
  page.player.seek(150);
  page.audio.emit("seeking");
  await page.settle();
  await page.listen(2);
  page.audio.currentTime = 190; // a jump without a seek from the player
  page.audio.emit("timeupdate");
  await page.settle();
  page.player.next();
  await page.settle();
  assert.deepEqual(page.server.plays.map((p) => [p.trackId, p.playedMs, p.skipped]), [[2, 2000, true]]);
});

test("replacing the queue and jumping report the song that was left", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2));
  await page.settle();
  await page.listen(5);
  page.player.playAt(1);
  await page.settle();
  await page.listen(6);
  page.player.playTracks(tracks(3));
  await page.settle();
  assert.deepEqual(page.server.plays.map((p) => [p.trackId, p.playedMs, p.skipped]), [[1, 5000, true], [2, 6000, true]]);
});

test("closing the page sends a beacon; what is heard afterwards adds to the same play", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1, 2));
  await page.settle();
  await page.listen(5);
  await page.window("pagehide");
  const first = JSON.parse(await page.beacons[0].text());
  assert.deepEqual([first.trackId, first.playedMs, first.skipped], [1, 5000, false], "a reload while playing is no skip");
  await page.window("pageshow");
  await page.listen(5);
  page.player.next();
  await page.settle();
  assert.deepEqual([page.server.plays[0].playedMs, page.server.plays[0].startedAt], [10000, first.startedAt]);
});

test("closing a paused page reports the play as skipped", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1));
  await page.settle();
  await page.listen(5);
  page.player.pause();
  await page.settle();
  await page.window("pagehide");
  assert.equal(JSON.parse(await page.beacons[0].text()).skipped, true);
});

function batch(ids: number[], context = "radio:artist:9"): RadioBatch {
  return {
    seed: { kind: "artist", id: 9, name: "Nine", artistId: 9, artistName: "Nine" },
    context,
    items: ids.map((id) => ({ track: track(id), reason: { code: "genre", genre: `g${id}` } })),
  };
}

const range = (from: number, to: number) => Array.from({ length: to - from + 1 }, (_, i) => from + i);

test("a radio plays its first batch and shows why each song is there", async (t) => {
  const page = await openPlayer(t);
  page.server.on("GET /api/radio", () => batch(range(1, 20)));
  assert.equal(await page.player.startRadio("artist", 9), true);
  await page.settle();
  assert.deepEqual({ ...page.player.radio }, { kind: "artist", id: 9, label: "Nine" });
  assert.equal(page.player.context, "radio:artist:9");
  assert.equal(page.player.playing, true);
  assert.equal(page.player.reasonAt(2)!.genre, "g3");
  const [request] = page.server.sent("GET /api/radio");
  assert.equal(request.query.get("seed"), "artist:9");
  assert.equal(request.query.get("range"), "2");
  assert.equal(request.query.get("limit"), "20");
  page.player.toggleShuffle();
  assert.equal(page.player.shuffled, false, "a radio has no order to shuffle");
});

test("a radio fetches more when five songs are left, excluding what it had", async (t) => {
  const page = await openPlayer(t);
  page.server.on("GET /api/radio", (r) => batch(r.query.has("after") ? range(11, 13) : range(1, 10)));
  await page.player.startRadio("artist", 9);
  page.player.playAt(3);
  await page.settle();
  assert.equal(page.server.sent("GET /api/radio").length, 1, "six left");
  page.player.next();
  await page.settle();
  const more = page.server.sent("GET /api/radio")[1];
  assert.equal(more.query.get("after"), "10");
  assert.equal(more.query.get("exclude"), range(1, 10).join(","));
  assert.deepEqual(page.ids, range(1, 13));
  assert.equal(page.player.reasonAt(12)!.genre, "g13");
});

test("removing songs from a radio refills it too", async (t) => {
  const page = await openPlayer(t);
  page.server.on("GET /api/radio", (r) => batch(r.query.has("after") ? [8] : range(1, 7)));
  await page.player.startRadio("artist", 9);
  page.player.remove(6);
  await page.settle();
  assert.deepEqual(page.ids, [1, 2, 3, 4, 5, 6, 8]);
});

test("a radio that failed to refill tries again at the next song; an empty answer ends it", async (t) => {
  const page = await openPlayer(t);
  let refill: RadioBatch | Failure = new Failure(500);
  page.server.on("GET /api/radio", (r) => (r.query.has("after") ? refill : batch(range(1, 3))));
  await page.player.startRadio("artist", 9);
  await page.settle();
  page.player.next();
  await page.settle();
  const failed = page.server.sent("GET /api/radio").length;
  assert.deepEqual(page.ids, [1, 2, 3]);
  assert.equal(page.toast.message, "", "failures are silent");
  refill = batch([]);
  page.player.next();
  await page.settle();
  page.player.previous();
  await page.settle();
  assert.equal(page.server.sent("GET /api/radio").length, failed + 1, "not asked again after an empty answer");
  assert.ok(page.player.radio);
});

test("a radio without songs or with an error leaves playback alone", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1));
  page.server.on("GET /api/radio", () => batch([]));
  assert.equal(await page.player.startRadio("track", 5), false);
  page.server.on("GET /api/radio", () => new Failure(500));
  await assert.rejects(page.player.startRadio("track", 5));
  assert.deepEqual(page.ids, [1]);
  assert.equal(page.player.radio, null);
});

test("a late radio answer is dropped when something else was started", async (t) => {
  const page = await openPlayer(t);
  let answer!: (b: RadioBatch) => void;
  page.server.on("GET /api/radio", () => new Promise<RadioBatch>((r) => (answer = r)));
  const first = page.player.startRadio("artist", 9);
  await page.settle();
  page.player.playTracks(tracks(1));
  answer(batch([5]));
  assert.equal(await first, true);
  assert.deepEqual(page.ids, [1]);
  assert.equal(page.player.radio, null);
});

test("playing a list or stopping ends the radio; stopping keeps the queue", async (t) => {
  const page = await openPlayer(t);
  page.server.on("GET /api/radio", () => batch(range(1, 8)));
  await page.player.startRadio("artist", 9);
  page.player.stopRadio();
  assert.equal(page.player.radio, null);
  assert.equal(page.player.reasonAt(0), undefined);
  assert.deepEqual(page.ids, range(1, 8));
  page.player.playAt(5);
  await page.settle();
  assert.equal(page.server.sent("GET /api/radio").length, 1);
  await page.player.startRadio("artist", 9);
  page.player.playTracks(tracks(30));
  assert.equal(page.player.radio, null);
});
