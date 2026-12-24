// Thumbs down: exclusive with the heart, and what it does to the queue.
import { test, type TestContext } from "node:test";
import assert from "node:assert/strict";
import { FakeNativeApp } from "./testing/native.ts";
import { openPlayer, type Page, type PageOptions } from "./testing/page.ts";
import { Failure, track, tracks } from "./testing/server.ts";

/** Songs 1, 2, 3, 2 playing from `context`, 20 seconds into the first. */
async function playing(t: TestContext, context = "mix:1", options: PageOptions = {}) {
  const page = await openPlayer(t, options);
  page.server.add(...tracks(1, 2, 3));
  page.player.playTracks(tracks(1, 2, 3, 2), 0, context);
  await page.advance(300);
  if (!options.native) await page.listen(20);
  return page;
}

/** The request is held back until the returned function is called. */
function held(page: Page, route: string) {
  let answer!: (result?: unknown) => void;
  page.server.on(route, () => new Promise((r) => (answer = r)));
  return async (result?: unknown) => {
    answer(result);
    await page.settle();
  };
}

const rating = (page: Page, id: number) => page.likes.rating(track(id));

test("a song is liked or disliked, never both", async (t) => {
  const page = await openPlayer(t);
  await page.likes.toggle(track(1));
  assert.deepEqual(rating(page, 1), { liked: true, disliked: false });
  await page.toggleDislike(track(1));
  assert.deepEqual(rating(page, 1), { liked: false, disliked: true });
  await page.likes.toggle(track(1));
  assert.deepEqual(rating(page, 1), { liked: true, disliked: false });
  assert.equal(page.server.sent("PUT /api/likes/1").length, 2);
  assert.equal(page.server.sent("PUT /api/dislikes/1").length, 1);
});

test("a failed request brings both back and skips nothing", async (t) => {
  const page = await playing(t);
  await page.likes.toggle(track(1));
  page.server.on("PUT /api/dislikes/1", () => new Failure(500));
  await page.toggleDislike(page.player.current!);
  await page.settle();
  assert.deepEqual(rating(page, 1), { liked: true, disliked: false });
  assert.equal(page.player.current!.id, 1);
  assert.equal(page.toast.message, "rating_failed");

  page.server.on("PUT /api/likes/2", () => new Failure(500));
  await page.toggleDislike(track(2));
  await page.likes.toggle(track(2));
  assert.deepEqual(rating(page, 2), { liked: false, disliked: true });
});

test("the current song is skipped once the server has the dislike", async (t) => {
  const page = await playing(t);
  const answer = held(page, "PUT /api/dislikes/1");
  const done = page.toggleDislike(page.player.current!);
  await page.settle();
  assert.equal(page.player.current!.id, 1);
  await answer();
  await done;
  assert.equal(page.player.current!.id, 2);
  assert.equal(page.player.playing, true);
  assert.equal(page.toast.message, "disliked_toast");
  assert.equal(page.toast.action!.label, "undo");
});

test("nothing is skipped when the song is no longer the current one", async (t) => {
  const page = await playing(t);
  const answer = held(page, "PUT /api/dislikes/1");
  const done = page.toggleDislike(page.player.current!);
  page.player.playAt(2);
  await answer();
  await done;
  assert.equal(page.player.current!.id, 3);
});

test("a paused player stays paused", async (t) => {
  const page = await playing(t);
  page.player.pause();
  await page.settle();
  await page.toggleDislike(page.player.current!);
  await page.settle();
  assert.equal(page.player.current!.id, 2);
  assert.equal(page.player.playing, false);
  assert.equal(page.audio.paused, true);
});

test("on the last song the player stops there", async (t) => {
  const page = await playing(t);
  page.player.playAt(3);
  await page.settle();
  await page.toggleDislike(page.player.current!);
  await page.settle();
  assert.equal(page.player.index, 3);
  assert.equal(page.player.playing, false);
  assert.equal(page.player.currentTime, 0);
});

for (const context of ["mix:1", "theme:4", "radio:track:9"]) {
  test(`a generated queue (${context}) loses what was still to come of the song`, async (t) => {
    const page = await playing(t, context);
    await page.toggleDislike(track(2));
    assert.deepEqual(page.ids, [1, 3]);
    assert.equal(page.player.current!.id, 1);
  });
}

test("any other queue keeps the song, except as a suggestion", async (t) => {
  const page = await playing(t, "album:1");
  await page.toggleDislike(track(2));
  assert.deepEqual(page.ids, [1, 2, 3, 2]);

  page.player.playTracks(tracks(4, 5, 6, 5), 0, "playlist:1", [undefined, { code: "similar" }]);
  await page.toggleDislike(track(5));
  assert.deepEqual(page.ids, [4, 6, 5]);
});

test("undo takes the dislike away and restores a like", async (t) => {
  const page = await playing(t);
  await page.likes.toggle(track(1));
  await page.toggleDislike(page.player.current!);
  page.toast.act();
  await page.settle();
  assert.deepEqual(rating(page, 1), { liked: true, disliked: false });
  assert.equal(page.server.sent("DELETE /api/dislikes/1").length, 0);
  assert.equal(page.toast.message, "");

  await page.toggleDislike(track(3));
  page.toast.act();
  await page.settle();
  assert.deepEqual(rating(page, 3), { liked: false, disliked: false });
  assert.equal(page.server.sent("DELETE /api/dislikes/3").length, 1);
});

test("a message with something to press stays longer, and while it is held", async (t) => {
  const page = await openPlayer(t);
  page.toast.show("plain");
  await page.advance(2600);
  assert.equal(page.toast.message, "");
  page.toast.show("undoable", { label: "undo", run: () => {} });
  await page.advance(5000);
  assert.equal(page.toast.message, "undoable");
  page.toast.hold();
  await page.advance(20_000);
  assert.equal(page.toast.message, "undoable");
  page.toast.resume();
  await page.advance(8000);
  assert.equal(page.toast.message, "");
});

test("on the server's session a paused song is replaced without playing", async (t) => {
  const page = await playing(t);
  await page.player.castTo("kitchen");
  await page.settle();
  page.player.pause();
  await page.settle();
  const commands = page.server.commands.length;
  await page.toggleDislike(page.player.current!);
  await page.advance(500);
  assert.equal(page.player.current!.id, 2);
  assert.equal(page.player.playing, false);
  assert.equal(page.server.session!.status, "paused");
  assert.equal(page.server.session!.tracks![page.server.session!.index].id, 2);
  assert.equal(page.server.commands.length, commands);
});

test("on the server's session a playing song is skipped, without what was to come of it", async (t) => {
  const page = await playing(t);
  await page.player.castTo("kitchen");
  await page.settle();
  await page.toggleDislike(track(2));
  await page.advance(500);
  assert.deepEqual(page.server.session!.tracks!.map((s) => s.id), [1, 3]);
  await page.toggleDislike(page.player.current!);
  await page.settle();
  assert.equal(page.player.current!.id, 3);
  assert.deepEqual(page.server.commands.at(-1), ["next"]);
});

async function inApp(t: TestContext) {
  const app = new FakeNativeApp();
  const page = await playing(t, "mix:1", { native: app });
  return { app, page };
}

test("the app is told about a rating once the server has it", async (t) => {
  const { app, page } = await inApp(t);
  const answer = held(page, "PUT /api/likes/3");
  const done = page.likes.toggle(track(3));
  await page.settle();
  assert.equal(app.got("rated").length, 0);
  await answer();
  await done;
  assert.deepEqual(app.got("rated"), [{ type: "rated", id: 3, liked: true, disliked: false }]);
  page.server.on("PUT /api/dislikes/1", () => new Failure(500));
  await page.toggleDislike(track(1));
  assert.equal(app.got("rated").length, 1);
});

test("in the app a paused player stays paused and gets the shorter queue", async (t) => {
  const { app, page } = await inApp(t);
  page.player.pause();
  await page.settle();
  await page.toggleDislike(page.player.current!);
  await page.advance(300);
  assert.equal(app.playing, false);
  assert.equal(app.current!.id, 2);
  await page.toggleDislike(track(3));
  await page.advance(300);
  assert.deepEqual(app.queue!.tracks.map((s) => s.id), [1, 2, 2]);
});

/** The car rates a song of the queue and the app says so. */
async function fromCar(app: FakeNativeApp, page: Page, id: number, rating: { liked?: boolean; disliked?: boolean }) {
  app.queue!.tracks = app.queue!.tracks.map((s) => (s.id === id ? { ...s, ...rating } : s));
  app.emit(true);
  await page.settle();
}

test("a rating from the car wins over an older one of this page", async (t) => {
  const { app, page } = await inApp(t);
  await page.likes.toggle(track(1));
  await page.advance(300);
  await fromCar(app, page, 1, { liked: false, disliked: true });
  assert.deepEqual(rating(page, 1), { liked: false, disliked: true });

  // Also one that only takes back what the page said.
  await page.likes.toggle(track(2));
  await page.advance(300);
  await fromCar(app, page, 2, { liked: false });
  assert.equal(page.likes.isLiked(track(2)), false);
});

test("an older app's queue doesn't undo what the page rated", async (t) => {
  const { app, page } = await inApp(t);
  app.rates = false;
  await page.likes.toggle(track(1));
  await page.advance(300);
  app.emit(true);
  await page.settle();
  assert.equal(page.likes.isLiked(page.player.current!), true);
  // Its own like button still counts.
  await fromCar(app, page, 2, { liked: true });
  assert.equal(page.likes.isLiked(track(2)), true);
});

test("the queue goes to the app with the ratings as they are now", async (t) => {
  const { app, page } = await inApp(t);
  await page.likes.toggle(track(2));
  page.player.enqueue([track(4)]);
  await page.advance(300);
  assert.equal(app.queue!.tracks[1].liked, true);
});
