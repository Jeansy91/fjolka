// What is stored for a reload, what comes back, and signing out.
import { test } from "node:test";
import assert from "node:assert/strict";
import type { PlaybackState } from "./playbackState.ts";
import { openPlayer, START, type Page } from "./testing/page.ts";
import { Failure, track, tracks } from "./testing/server.ts";
import type { FakeStorage } from "./testing/browser.ts";

const QUEUE = "fjolka.playback.queue";
const PROGRESS = "fjolka.playback.progress";
const ID = "fjolka.playback.id";

/** Plays songs 1-4 from the second one, 20 seconds in, stored. */
async function listening(page: Page) {
  page.server.add(...tracks(1, 2, 3, 4));
  page.player.playTracks(tracks(1, 2, 3, 4), 1, "album:5");
  await page.advance(300);
  await page.listen(20);
}

/** A stored state as another page would have left it. */
function store(s: FakeStorage, over: Partial<PlaybackState> = {}) {
  const state: PlaybackState = {
    v: 1,
    userId: 1,
    trackIds: [1, 2, 3],
    context: "",
    radio: null,
    radioSeen: [],
    reasons: {},
    suggestions: {},
    shuffled: false,
    original: [],
    next: [],
    index: 1,
    position: 30,
    playing: false,
    casting: false,
    played: [1],
    startedAt: "2025-12-31T00:00:00.000Z",
    listenedMs: 30000,
    savedAt: START,
    ...over,
  };
  s.setItem(QUEUE, JSON.stringify({ ...state, id: "q" }));
  s.setItem(PROGRESS, JSON.stringify({ ...state, id: "q" }));
  s.setItem(ID, "q");
}

test("the queue is stored 300 ms after a change, in the tab and for the browser", async (t) => {
  const page = await openPlayer(t);
  let saves = 0;
  page.player.onSave = () => saves++;
  page.player.playTracks(tracks(1, 2, 3), 0, "album:5");
  await page.advance(200);
  assert.equal(page.local.getItem(QUEUE), null);
  page.player.enqueue(tracks(4));
  await page.advance(299);
  assert.equal(page.local.getItem(QUEUE), null, "each change starts the wait anew");
  await page.advance(1);
  for (const s of [page.local, page.session]) {
    assert.deepEqual(s.json(QUEUE).trackIds, [1, 2, 3, 4]);
    assert.equal(s.json(QUEUE).userId, 1);
    assert.equal(s.json(QUEUE).context, "album:5");
    assert.equal(s.json(PROGRESS).index, 0);
    assert.equal(s.json(PROGRESS).playing, true);
    assert.equal(s.json(PROGRESS).id, s.json(QUEUE).id);
  }
  assert.ok(saves > 0);
});

test("while playing the position is stored every five seconds, without rewriting the queue", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1));
  await page.advance(300);
  page.local.writes.length = 0;
  for (let i = 0; i < 12; i++) {
    await page.advance(1000);
    await page.listen(1);
  }
  assert.deepEqual(page.local.writes, [PROGRESS, PROGRESS]);
  assert.equal(page.local.json(PROGRESS).position, 10);
  assert.equal(page.local.json(PROGRESS).listenedMs, 10000);
});

test("pause, seek and hiding the page store the progress at once", async (t) => {
  const page = await openPlayer(t);
  await listening(page);
  page.player.seek(90);
  assert.equal(page.local.json(PROGRESS).position, 90);
  page.player.pause();
  await page.settle();
  assert.equal(page.local.json(PROGRESS).playing, false);
  page.player.enqueue(tracks(9));
  await page.visibility("hidden");
  assert.equal(page.local.json(QUEUE).trackIds.length, 5, "without waiting for the timer");
});

test("signed out nothing is stored", async (t) => {
  const page = await openPlayer(t, { user: null });
  page.player.playTracks(tracks(1));
  await page.advance(6000);
  await page.window("pagehide");
  assert.equal(page.local.getItem(QUEUE), null);
  assert.equal(page.player.snapshot(), null);
  assert.equal(page.player.share(), null);
});

test("a reload while playing brings the queue back and plays on from the position", async (t) => {
  const page = await openPlayer(t);
  await listening(page);
  const next = await page.reload();
  await next.advance(300);
  assert.deepEqual(next.ids, [1, 2, 3, 4]);
  assert.equal(next.player.index, 1);
  assert.equal(next.player.context, "album:5");
  assert.equal(next.player.currentTime, 20);
  assert.equal(next.audio.src, "/api/tracks/2/stream");
  assert.equal(next.audio.currentTime, 20);
  assert.equal(next.player.playing, true);
  assert.equal(next.player.owning, true, "it plays, so it is the player");
  // The same play goes on.
  await next.listen(5);
  next.player.next();
  await next.settle();
  assert.deepEqual([next.server.plays.at(-1).startedAt, next.server.plays.at(-1).playedMs], [new Date(START).toISOString(), 25000]);
});

test("a new visit restores paused, even if the stored state was playing", async (t) => {
  const page = await openPlayer(t, {
    before: (local) => {
      store(local, { playing: true });
    },
    user: null,
  });
  page.server.add(...tracks(1, 2, 3));
  page.player.resume(1);
  await page.settle();
  assert.deepEqual(page.ids, [1, 2, 3]);
  assert.equal(page.player.currentTime, 30);
  assert.equal(page.player.playing, false);
  assert.equal(page.audio.calls.includes("play"), false);
});

test("a reload whose start the browser refuses waits for a click outside the player", async (t) => {
  const page = await openPlayer(t);
  await listening(page);
  const next = await page.reload({ user: null });
  next.audio.refuse = "NotAllowedError";
  next.player.resume(1);
  await next.settle();
  assert.equal(next.player.playing, false);
  next.audio.refuse = null;
  const footer = new (globalThis as any).HTMLElement("FOOTER");
  await next.window("click", { composedPath: () => [footer] });
  assert.equal(next.player.playing, false);
  await next.window("click", { composedPath: () => [] });
  assert.equal(next.player.playing, true);
});

test("the tab's own state wins over the browser's; another person's is ignored", async (t) => {
  const page = await openPlayer(t, {
    user: null,
    before: (local, session) => {
      store(local, { index: 0 });
      store(session, { index: 2 });
    },
  });
  page.server.add(...tracks(1, 2, 3));
  page.player.resume(1);
  await page.settle();
  assert.equal(page.player.current!.id, 3);
});

test("another person's stored state is not restored", async (t) => {
  const page = await openPlayer(t, { user: 2, before: (local, session) => (store(local), store(session)) });
  assert.deepEqual(page.ids, []);
  assert.equal(page.server.sent("POST /api/tracks/lookup").length, 0);
});

test("broken and outdated states are ignored", async (t) => {
  for (const spoil of [
    (s: FakeStorage) => s.setItem(QUEUE, "{broken"),
    (s: FakeStorage) => store(s, { v: 0 as never }),
    (s: FakeStorage) => (store(s), s.setItem(PROGRESS, JSON.stringify({ id: "other", index: 0 }))),
  ]) {
    const page = await openPlayer(t, { before: (local) => spoil(local) });
    assert.deepEqual(page.ids, []);
    t.mock.timers.reset();
  }
});

test("songs deleted meanwhile drop out, and the next one starts from its beginning", async (t) => {
  const page = await openPlayer(t, {
    user: null,
    before: (local) => store(local, { trackIds: [1, 2, 3, 4], suggestions: { 3: { code: "seed" } } }),
  });
  page.server.add(...tracks(1, 3, 4));
  page.player.resume(1);
  await page.settle();
  assert.deepEqual(page.ids, [1, 3, 4]);
  assert.equal(page.player.current!.id, 3);
  assert.equal(page.player.currentTime, 0);
  assert.equal(page.player.suggestionAt(2)!.code, "seed", "marks move with their songs");
});

test("while the server is away the state stays and is restored later", async (t) => {
  const page = await openPlayer(t, { user: null, before: (local) => store(local) });
  page.server.add(...tracks(1, 2, 3));
  page.server.on("POST /api/tracks/lookup", () => new Failure(502));
  page.player.resume(1);
  await page.settle();
  assert.deepEqual(page.ids, []);
  assert.ok(page.local.json(QUEUE));
  page.server.on("POST /api/tracks/lookup", (r) => ({ items: r.body.ids.map((id: number) => track(id)) }));
  await page.window("online");
  assert.deepEqual(page.ids, [1, 2, 3]);
});

test("a queue chosen while the restore was still looking up wins", async (t) => {
  const page = await openPlayer(t, { user: null, before: (local) => store(local) });
  let answer!: (value: unknown) => void;
  page.server.on("POST /api/tracks/lookup", () => new Promise((r) => (answer = r)));
  page.player.resume(1);
  await page.settle();
  page.player.playTracks(tracks(9));
  answer({ items: tracks(1, 2, 3) });
  await page.settle();
  assert.deepEqual(page.ids, [9]);
});

test("a tab that only restored doesn't overwrite what the browser has stored", async (t) => {
  const page = await openPlayer(t);
  await listening(page);
  const next = await page.reload({ navigation: "navigate" });
  next.local.writes.length = 0;
  await next.advance(300);
  await next.window("pagehide");
  assert.deepEqual(next.local.writes, []);
  next.player.enqueue(tracks(4));
  await next.advance(300);
  assert.ok(next.local.writes.includes(QUEUE), "until the listener does something");
});

test("shuffle, play next and history survive a reload", async (t) => {
  const page = await openPlayer(t);
  page.server.add(...tracks(1, 2, 3, 4, 5));
  page.player.playTracks(tracks(1, 2, 3, 4));
  page.player.toggleShuffle();
  page.player.playNext(tracks(5));
  const order = page.ids;
  await page.advance(300);
  const next = await page.reload();
  assert.deepEqual(next.ids, order);
  assert.equal(next.player.shuffled, true);
  next.player.toggleShuffle();
  assert.deepEqual(next.ids, [1, 5, 2, 3, 4]);
  next.player.toggleShuffle();
  assert.deepEqual(next.ids.slice(0, 2), [1, 5], "still remembered as play next");
});

test("a radio survives a reload with its reasons", async (t) => {
  const page = await openPlayer(t);
  const list = tracks(1, 2, 3, 4, 5, 6, 7);
  page.server.add(...list);
  page.server.on("GET /api/radio", () => ({
    seed: { kind: "track", id: 1, title: "Song 1", artistId: 1, artistName: "Artist 1" },
    context: "radio:track:1",
    items: list.map((x) => ({ track: x, reason: { code: "seed" } })),
  }));
  await page.player.startRadio("track", 1);
  await page.advance(300);
  const next = await page.reload();
  assert.deepEqual({ ...next.player.radio }, { kind: "track", id: 1, label: "Song 1" });
  assert.equal(next.player.reasonAt(6)!.code, "seed");
});

test("snapshot and share describe the player; restore as its own takes another device's state over", async (t) => {
  const page = await openPlayer(t);
  await listening(page);
  const snapshot = page.player.snapshot()!;
  assert.deepEqual([snapshot.userId, snapshot.index, snapshot.position, snapshot.playing], [1, 1, 20, true]);
  const shared = page.player.share()!;
  assert.notEqual(shared.queueId, "");
  assert.equal(shared.trackId, 2);
  assert.equal(shared.queueLength, 4);
  assert.deepEqual(shared.queue().trackIds, [1, 2, 3, 4]);
  page.player.playTracks(tracks(9));
  assert.equal(page.player.share()!.queueId, "", "not stored yet");

  assert.equal(await page.player.restore({ ...snapshot, position: 500 }, { autoplay: true, own: true }), "restored");
  await page.settle();
  assert.deepEqual(page.ids, [1, 2, 3, 4]);
  assert.equal(page.player.currentTime, 200, "limited to the song's length");
  assert.equal(page.player.playing, true);
  assert.equal(page.player.owning, true);
  assert.equal(await page.player.restore({ ...snapshot, trackIds: [77], index: 0 }, { autoplay: true }), "empty");
});

test("signing out stops and forgets; reset keeps what is stored", async (t) => {
  const page = await openPlayer(t);
  await listening(page);
  page.player.reset();
  await page.settle();
  assert.deepEqual(page.ids, []);
  assert.equal(page.player.index, -1);
  assert.equal(page.player.playing, false);
  assert.equal(page.player.currentTime, 0);
  assert.equal(page.audio.getAttribute("src"), null);
  assert.equal(page.player.owning, false);
  assert.equal(page.local.json(QUEUE).trackIds.length, 4);
  assert.equal(page.local.json(PROGRESS).position, 20);
  assert.deepEqual(page.server.plays.map((p) => [p.trackId, p.skipped]), [[2, true]]);

  page.player.playTracks(tracks(1));
  await page.advance(300);
  page.player.signOut();
  await page.advance(1000);
  for (const s of [page.local, page.session]) for (const key of [ID, QUEUE, PROGRESS]) assert.equal(s.getItem(key), null);
});

test("another person signing in gets their own state, not the previous one", async (t) => {
  const page = await openPlayer(t);
  await listening(page);
  page.player.reset();
  page.player.resume(2);
  await page.settle();
  assert.deepEqual(page.ids, []);
});

test("what was heard lately is learned at sign-in and from reports", async (t) => {
  const page = await openPlayer(t, { user: null });
  page.server.history = [
    { track: track(7), startedAt: "2025-12-01T00:00:00Z", skipped: false },
    { track: track(7), startedAt: "2025-11-01T00:00:00Z", skipped: false },
  ];
  page.player.resume(1);
  await page.settle();
  assert.equal(page.player.recent.get(7), Date.parse("2025-12-01T00:00:00Z"));
  page.player.playTracks(tracks(8, 9));
  await page.settle();
  await page.listen(2);
  page.player.next();
  assert.equal(page.player.recent.get(8), START);
  page.player.reset();
  assert.equal(page.player.recent.size, 0);
});
