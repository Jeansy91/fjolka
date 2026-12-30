// The player inside the Android app: the native player owns the queue, the
// page mirrors it and sends what the listener does (docs/android.md).
import { test, type TestContext } from "node:test";
import assert from "node:assert/strict";
import { describeDevice } from "./deviceName.ts";
import { FakeNativeApp } from "./testing/native.ts";
import { openPlayer, START, type Page, type PageOptions } from "./testing/page.ts";
import { track, tracks } from "./testing/server.ts";

const iso = (ms: number) => new Date(ms).toISOString();

async function inApp(t: TestContext, options: PageOptions = {}) {
  const app = new FakeNativeApp();
  const page = await openPlayer(t, { ...options, native: app });
  return { app, page };
}

/** Songs 1-3 playing in the app, 20 seconds into the first. */
async function playing(t: TestContext) {
  const { app, page } = await inApp(t);
  page.server.add(...tracks(1, 2, 3));
  page.player.playTracks(tracks(1, 2, 3), 0, "album:1");
  await page.advance(300);
  app.listen(20);
  await page.settle();
  return { app, page };
}

const plays = (page: Page) => page.server.plays.map((p) => [p.trackId, p.playedMs, p.skipped]);

function radioSongs(page: Page, ids: number[]) {
  page.server.add(...ids.map((id) => track(id)));
  return { context: "radio:1", seed: { title: "Seed", artistName: "A" }, items: ids.map((id) => ({ track: track(id), reason: { code: "similar" } })) };
}

test("the app is greeted and then sent the queue to start", async (t) => {
  const { app, page } = await playing(t);
  const [hello] = app.got("hello");
  assert.deepEqual(hello, { type: "hello", v: 1, userId: 1, quality: "original", transcode: true, range: 2 });
  assert.deepEqual(app.got("theme").at(-1), { type: "theme", background: "#102030", dark: true, name: "nordlicht" });
  assert.deepEqual(app.got("volume").at(-1), { type: "volume", volume: 1 });
  const [queue] = app.got("queue");
  assert.deepEqual(queue.tracks.map((s: { id: number }) => s.id), [1, 2, 3]);
  assert.deepEqual(queue.keys, [...page.player.keys]);
  assert.deepEqual([queue.seq, queue.index, queue.position, queue.play, queue.startedAt, queue.listenedMs, queue.context, queue.radio], [1, 0, 0, true, iso(START), 0, "album:1", null]);
  assert.deepEqual(app.commands(), ["queue"]);
  assert.equal(page.audio, undefined, "no audio element of the page's own");
  assert.equal(page.media.metadata, null);
  assert.equal(page.media.handlers.size, 0);
  assert.equal(page.cast.supported, false);
  assert.equal(page.player.playing, true);
  assert.equal(page.player.currentTime, 20);
});

test("another song of the same queue is a jump; the page reports with the app's figures", async (t) => {
  const { app, page } = await playing(t);
  page.player.next();
  await page.settle();
  const [jump] = app.got("jump");
  assert.deepEqual([jump.key, jump.position, jump.play, jump.listenedMs], [page.player.keys[1], 0, true, 0]);
  assert.deepEqual(plays(page), [[1, 20000, true]]);
  assert.equal(page.server.plays[0].startedAt, iso(START));
  assert.equal(app.got("queue").length, 1);
  assert.equal(app.reports.length, 0);
});

test("pause, play and seek are sent; volume and settings too", async (t) => {
  const { app, page } = await playing(t);
  page.player.pause();
  assert.equal(page.player.playing, false);
  await page.settle();
  page.player.toggle();
  await page.settle();
  page.player.seek(50);
  await page.settle();
  assert.deepEqual(app.commands(), ["queue", "pause", "play", "seek"]);
  assert.equal(app.position, 50);
  page.player.setVolume(0.3);
  page.streaming.setQuality("low");
  await page.settle();
  assert.deepEqual(app.got("volume").at(-1), { type: "volume", volume: 0.3 });
  assert.deepEqual(app.got("settings"), [{ type: "settings", quality: "low", transcode: true, range: 2 }]);
  app.restyle("light", "rgb(255, 255, 255)");
  assert.deepEqual(app.got("theme").at(-1), { type: "theme", background: "#ffffff", dark: false, name: "nordlicht" });
  // Only the colour theme changes, the background stays.
  app.root.dataset.theme = "glut";
  app.restyle("light", "rgb(255, 255, 255)");
  assert.deepEqual(app.got("theme").at(-1), { type: "theme", background: "#ffffff", dark: false, name: "glut" });
  app.root.dataset.theme = "unknown";
  app.restyle("light", "rgb(255, 255, 255)");
  assert.deepEqual(app.got("theme").at(-1), { type: "theme", background: "#ffffff", dark: false });
});

test("queue edits go out once, a moment later and without a position", async (t) => {
  const { app, page } = await playing(t);
  page.player.enqueue([track(4)]);
  page.player.enqueue([track(5)]);
  assert.equal(app.got("queue").length, 1);
  await page.advance(200);
  assert.equal(app.got("queue").length, 2);
  const edit = app.got("queue")[1];
  assert.deepEqual(edit.tracks.map((s: { id: number }) => s.id), [1, 2, 3, 4, 5]);
  assert.equal(edit.position, undefined);
  assert.equal(edit.play, undefined);
  assert.equal(page.player.currentTime, 20);
});

test("a waiting edit goes along with a jump", async (t) => {
  const { app, page } = await playing(t);
  page.player.playNext([track(4)]);
  page.player.next();
  await page.advance(300);
  assert.deepEqual(app.commands(), ["queue", "queue"]);
  assert.equal(app.current!.id, 4);
  assert.equal(app.got("queue")[1].position, 0);
});

test("when the app moves on by itself the page follows and reports nothing", async (t) => {
  const { app, page } = await playing(t);
  app.skip();
  await page.settle();
  assert.equal(page.player.current!.id, 2);
  assert.equal(page.player.currentTime, 0);
  assert.ok(page.player.recent.has(1));
  assert.equal(page.server.plays.length, 0);
  assert.equal(app.reports.length, 1);
  assert.deepEqual(app.commands(), ["queue"]);
});

test("closing the page reports nothing: the music goes on", async (t) => {
  const { app, page } = await playing(t);
  await page.window("pagehide");
  assert.equal(page.server.plays.length, 0);
  assert.equal(page.beacons.length, 0);
  assert.equal(app.playing, true);
});

test("a state from before the last command is ignored", async (t) => {
  const { app, page } = await playing(t);
  const old = app.state();
  page.player.next();
  app.send(old);
  app.send({ ...old, ack: 0 });
  await page.settle();
  assert.equal(page.player.current!.id, 2);
  assert.equal(page.player.currentTime, 0);
});

test("a key the page doesn't have makes it ask for the queue", async (t) => {
  const { app, page } = await playing(t);
  app.queue!.keys.push(99);
  app.queue!.tracks.push(track(9));
  app.skip(3);
  await page.settle();
  assert.equal(app.got("sync").length, 1);
  assert.deepEqual(page.ids, [1, 2, 3, 9]);
  assert.equal(page.player.current!.id, 9);
  assert.deepEqual(app.commands(), ["queue"]);
});

test("what the car chooses is taken over while the page runs", async (t) => {
  const { app, page } = await playing(t);
  app.fromCar(tracks(7, 8), "playlist:3");
  await page.settle();
  assert.deepEqual(page.ids, [7, 8]);
  assert.deepEqual([...page.player.keys], [1000, 1001]);
  assert.equal(page.player.context, "playlist:3");
  assert.equal(page.player.playing, true);
  assert.equal(page.server.plays.length, 0);
  await page.advance(500);
  assert.deepEqual(app.commands(), ["queue"]);
  page.player.next();
  assert.equal(app.got("jump")[0].key, 1001);
});

test("a page opened while the app plays adopts its queue, with the stored order", async (t) => {
  const { app, page } = await inApp(t);
  page.server.add(...tracks(1, 2, 3, 4));
  page.player.shuffle(tracks(1, 2, 3, 4), "album:1");
  await page.advance(6000);
  const order = page.ids;
  app.listen(30);
  await page.settle();
  const sent = app.received.length;
  const again = await page.reload();
  await again.advance(2000);
  assert.deepEqual(again.ids, order);
  assert.equal(again.player.shuffled, true);
  assert.equal(again.player.playing, true);
  assert.equal(again.player.currentTime, 30);
  assert.deepEqual(app.commands(sent), [], "nothing is stopped or started");
  assert.equal(again.server.plays.length, 0);
  again.player.next();
  await again.settle();
  assert.deepEqual(again.server.plays.map((p) => p.playedMs), [30000]);
});

test("a session of the server does not stop what the app plays", async (t) => {
  const { app, page } = await playing(t);
  page.server.session = page.server.makeSession(tracks(8, 9));
  const again = await page.reload();
  await again.advance(3000);
  assert.equal(again.player.remote, false);
  assert.equal(app.playing, true);
});

test("without a queue in the app the stored one comes back, paused", async (t) => {
  const { app, page } = await playing(t);
  await page.advance(6000);
  app.queue = null;
  app.playing = false;
  const again = await page.reload();
  await again.advance(300);
  assert.deepEqual(again.ids, [1, 2, 3]);
  assert.equal(again.player.playing, false);
  const queue = app.got("queue").at(-1);
  assert.deepEqual([queue.play, queue.position, queue.listenedMs, queue.startedAt], [false, 20, 20000, iso(START)]);
});

test("an app that doesn't answer is waited for only a moment", async (t) => {
  const app = new FakeNativeApp();
  const page = await openPlayer(t, { native: app, user: null });
  app.answering = false;
  page.player.resume(1);
  await page.advance(1600);
  page.player.playTracks(tracks(1));
  assert.equal(app.current!.id, 1);
});

test("a queue the app dropped is given back on play", async (t) => {
  const { app, page } = await playing(t);
  app.queue = null;
  app.playing = false;
  app.emit();
  await page.settle();
  assert.equal(page.player.playing, false);
  page.player.play();
  assert.equal(app.got("queue").at(-1).position, 20);
  assert.equal(app.got("queue").at(-1).play, true);
});

test("the page refills a radio when few songs are left", async (t) => {
  const { app, page } = await inApp(t);
  let batch = 0;
  page.server.on("GET /api/radio", () => radioSongs(page, batch++ ? [20, 21] : [10, 11, 12, 13, 14, 15, 16]));
  await page.player.startRadio("track", 10);
  await page.advance(300);
  assert.equal(app.queue!.radio!.label, "Seed");
  assert.equal(batch, 1);
  app.skip();
  await page.advance(300);
  assert.equal(batch, 2);
  assert.deepEqual(app.queue!.tracks.map((s) => s.id), [10, 11, 12, 13, 14, 15, 16, 20, 21]);
  assert.equal(app.got("queue").at(-1).position, undefined);
});

test("a radio refilled by the app is taken over", async (t) => {
  const { app, page } = await inApp(t);
  page.server.on("GET /api/radio", () => radioSongs(page, [10, 11, 12, 13, 14, 15, 16]));
  await page.player.startRadio("track", 10);
  await page.advance(300);
  const sent = app.received.length;
  app.refill(tracks(30));
  await page.advance(300);
  assert.equal(page.ids.at(-1), 30);
  assert.equal(page.player.radio!.label, "Seed");
  assert.ok(page.player.reasonAt(1), "the reasons the page knows stay");
  assert.deepEqual(app.commands(sent), []);
});

test("signing out stops the app and lets it forget; a lost session only stops it", async (t) => {
  const { app, page } = await playing(t);
  page.player.signOut();
  page.player.reset();
  await page.settle();
  assert.deepEqual(app.got("stop").map((s) => s.forget), [true]);
  assert.deepEqual(page.ids, []);
  page.player.resume(1);
  await page.settle();
  page.player.playTracks(tracks(1));
  page.player.reset();
  await page.settle();
  assert.equal(app.got("stop").at(-1).forget, false);
  assert.equal(app.queue, null);
});

test("the reset before anyone is signed in leaves the app's music alone", async (t) => {
  const app = new FakeNativeApp();
  const page = await openPlayer(t, { native: app, user: null });
  page.player.reset();
  assert.deepEqual(app.commands(), []);
});

test("casting through the server silences the app and comes back with the play", async (t) => {
  const { app, page } = await playing(t);
  await page.player.castTo("kitchen");
  await page.advance(100);
  assert.equal(page.player.remote, true);
  assert.equal(app.queue, null);
  assert.equal(app.got("stop")[0].forget, false);
  assert.equal(page.server.sent("PUT /api/cast/player")[0].body.listenedMs, 20000);
  page.server.last = { trackId: 1, position: 60, index: 0, startedAt: iso(START), listenedMs: 40000 } as never;
  page.player.stopCasting();
  await page.advance(100);
  assert.equal(page.player.remote, false);
  assert.equal(app.playing, true);
  assert.equal(app.position, 60);
  assert.equal(app.startedAt, iso(START));
  assert.equal(app.listenedMs, 40000);
  assert.equal(page.server.plays.length, 0);
});

test("taking over from another device replaces the app's queue; handing over leaves a fresh play", async (t) => {
  const { app, page } = await playing(t);
  await page.advance(6000);
  page.server.add(...tracks(5, 6));
  const state = { ...page.player.snapshot()!, trackIds: [5, 6], index: 1, position: 42, listenedMs: 9000, startedAt: iso(START - 1000) };
  await page.player.restore(state, { autoplay: true, own: true });
  await page.settle();
  const queue = app.got("queue").at(-1);
  assert.deepEqual([queue.index, queue.position, queue.play, queue.listenedMs], [1, 42, true, 9000]);
  assert.deepEqual(plays(page), [[1, 20000, true]]);
  page.player.handOver();
  await page.settle();
  assert.equal(app.playing, false);
  assert.equal(app.listenedMs, 0, "a later skip on the lock screen reports nothing twice");
  assert.deepEqual(plays(page)[1], [6, 9000, false]);
});

test("a very long queue goes as a window that moves on near its end", async (t) => {
  const { app, page } = await inApp(t);
  const many = Array.from({ length: 2500 }, (_, i) => track(i + 1));
  page.player.playTracks(many, 600);
  const first = app.got("queue")[0];
  assert.deepEqual([first.tracks.length, first.index, first.tracks[0].id], [1000, 100, 501]);
  page.player.playAt(700);
  assert.equal(app.got("jump").length, 1);
  app.skip(850);
  await page.advance(100);
  assert.equal(app.got("queue").length, 1);
  app.skip(901);
  await page.advance(100);
  const next = app.got("queue")[1];
  assert.deepEqual([next.tracks.length, next.index, next.keys[next.index]], [1000, 100, page.player.keys[1401]]);
  assert.equal(next.position, undefined);
  assert.equal(page.player.queue.length, 2500);
  page.player.playAt(10);
  assert.equal(app.got("queue").length, 3, "a song outside the window needs another one");
});

const sorted = (list: number[]) => [...list].sort((a, b) => a - b);

test("a shuffled queue goes with its original order, and so does switching it off", async (t) => {
  const { app, page } = await inApp(t);
  page.player.shuffle(tracks(1, 2, 3, 4), "album:1");
  const [first] = app.got("queue");
  const keyOf = (id: number) => first.keys[first.tracks.findIndex((s: { id: number }) => s.id === id)];
  assert.deepEqual(first.original, [1, 2, 3, 4].map(keyOf));
  page.player.toggleShuffle();
  await page.advance(300);
  assert.equal(app.got("queue").at(-1).original, null);
  assert.deepEqual(app.queue!.tracks.map((s) => s.id), [1, 2, 3, 4]);
  page.player.toggleShuffle();
  await page.advance(300);
  assert.deepEqual(app.got("queue").at(-1).original, first.keys.slice().sort((a: number, b: number) => a - b).map((_: number, i: number) => keyOf(i + 1)));
});

test("the car's shuffle button is followed and can be undone on the page", async (t) => {
  const { app, page } = await playing(t);
  const keys = [...page.player.keys];
  app.shuffle();
  await page.settle();
  assert.equal(page.player.shuffled, true);
  assert.deepEqual(page.ids, [1, 3, 2]);
  assert.equal(page.player.current!.id, 1);
  await page.advance(500);
  assert.deepEqual(app.commands(), ["queue"], "nothing to send back");
  app.shuffle();
  await page.settle();
  assert.equal(page.player.shuffled, false);
  assert.deepEqual(page.ids, [1, 2, 3]);
  app.shuffle();
  await page.settle();
  page.player.toggleShuffle();
  await page.advance(300);
  assert.deepEqual([...page.player.keys], keys);
  assert.deepEqual(app.queue!.keys, keys);
  assert.equal(app.queue!.original, null);
});

test("an older app says nothing about shuffling, and the page's shuffle stays", async (t) => {
  const { app, page } = await inApp(t);
  page.player.shuffle(tracks(1, 2, 3), "album:1");
  await page.settle();
  delete app.queue!.original;
  app.emit(true);
  await page.settle();
  assert.equal(page.player.shuffled, true);
});

test("shuffling in the car keeps the songs of a very long queue outside the window", async (t) => {
  const { app, page } = await inApp(t);
  const all = Array.from({ length: 1500 }, (_, i) => i + 1);
  page.player.playTracks(all.map((i) => track(i)), 0);
  await page.settle();
  app.shuffle();
  await page.advance(300);
  assert.equal(page.player.shuffled, true);
  assert.deepEqual(sorted(page.ids), all);
  assert.equal(page.player.current!.id, 1);
  assert.ok(page.ids.slice(1, 1000).some((id) => id > 1000), "the whole queue is mixed");
  const mixed = app.got("queue").at(-1);
  assert.deepEqual([mixed.tracks.length, mixed.original.length, mixed.position], [1000, 1000, undefined]);
  assert.deepEqual(app.queue!.keys, page.player.keys.slice(0, 1000));
  app.shuffle();
  await page.advance(300);
  assert.equal(page.player.shuffled, false);
  assert.deepEqual(page.ids, all);
  assert.deepEqual(app.queue!.tracks.map((s) => s.id), all.slice(0, 1000));
  assert.equal(app.got("queue").at(-1).original, null);
  assert.equal(app.current!.id, 1);
});

test("the car's autoplay switch shows what the app says and tells it changes", async (t) => {
  const { app, page } = await inApp(t);
  assert.equal(page.player.carAutoplay, true);
  page.player.setCarAutoplay(false);
  assert.equal(page.player.carAutoplay, false);
  assert.deepEqual(app.got("car"), [{ type: "car", autoplay: false }]);
  const again = await page.reload();
  assert.equal(again.player.carAutoplay, false);
});

test("an older app has no autoplay switch", async (t) => {
  const app = new FakeNativeApp();
  app.carAutoplay = null;
  const page = await openPlayer(t, { native: app });
  assert.equal(page.player.carAutoplay, null);
});

test("what the app says about itself and its updates is shown, and the buttons reach it", async (t) => {
  const { app, page } = await inApp(t);
  assert.deepEqual([page.player.appInfo?.version, page.player.appInfo?.status, page.player.appInfo?.autoUpdate], ["0.3.0", "current", true]);
  app.sendAbout({ status: "ready", newVersion: "0.4.0", allowed: false });
  await page.settle();
  assert.deepEqual([page.player.appInfo?.status, page.player.appInfo?.newVersion, page.player.appInfo?.allowed], ["ready", "0.4.0", false]);
  app.send({ type: "app", version: "0.3.0", status: "someday" });
  await page.settle();
  assert.equal(page.player.appInfo?.status, "ready", "an unknown status changes nothing");
  page.player.setAutoUpdate(false);
  assert.equal(page.player.appInfo?.autoUpdate, false);
  page.player.appUpdate("allow");
  page.player.appUpdate("check");
  page.player.appUpdate("install");
  assert.deepEqual(app.got("app"), [{ type: "app", autoUpdate: false }]);
  assert.deepEqual(app.got("update").map((m) => m.action), ["allow", "check", "install"]);
});

test("an app that installs on a tap says so, and only the tap reaches it", async (t) => {
  const { app, page } = await inApp(t);
  app.sendAbout({ updates: "tap", status: "ready", newVersion: "0.7.0" });
  await page.settle();
  assert.deepEqual([page.player.appInfo?.updates, page.player.appInfo?.newVersion], ["tap", "0.7.0"]);
  page.player.appUpdate("install");
  assert.deepEqual(app.got("update").map((m) => m.action), ["install"]);
  // It has nothing to switch.
  assert.deepEqual(app.got("app"), []);
});

test("an older app says nothing about itself", async (t) => {
  const app = new FakeNativeApp();
  app.about = null;
  const page = await openPlayer(t, { native: app });
  assert.equal(page.player.appInfo, null);
});

test("the app's errors show up as messages; a lost sign-in is checked", async (t) => {
  const { app, page } = await playing(t);
  app.send({ type: "error", code: "skipped", title: "Song 1" });
  await page.settle();
  assert.equal(page.toast.message, 'play_failed_next {"title":"Song 1"}');
  app.send({ type: "error", code: "offline" });
  await page.settle();
  assert.equal(page.toast.message, "play_offline");
  const asked = page.server.sent("GET /api/plays").length;
  app.send({ type: "error", code: "unauthorized" });
  app.send("not a message");
  await page.settle();
  assert.equal(page.server.sent("GET /api/plays").length, asked + 1);
});

test("the app names itself as a device", () => {
  const ua = "Mozilla/5.0 (Linux; Android 15; K; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/130.0.0.0 Mobile Safari/537.36 FjolkaApp/0.1";
  assert.deepEqual(describeDevice(ua, 5), { name: "Fjolka App · Android", kind: "phone" });
});

test("a browser without the app plays with its own audio element", async (t) => {
  const page = await openPlayer(t);
  page.player.playTracks(tracks(1));
  await page.settle();
  assert.equal(page.audio.src, "/api/tracks/1/stream");
  assert.equal(page.media.handlers.size, 5);
});

test("the app searches for Chromecasts only once it has said that it can", async (t) => {
  const { app, page } = await inApp(t);
  const heard: unknown[] = [];
  const search = () => page.serverCast.appSearch!((devices, done) => heard.push([devices?.map((d) => d.id) ?? null, done]));
  assert.equal(page.player.canSearchCast, false);
  assert.equal(search(), false);
  app.sendAbout({ castSearch: true });
  await page.settle();
  assert.equal(page.player.canSearchCast, true);
  assert.equal(search(), true);
  assert.deepEqual(app.got("castSearch"), [{ type: "castSearch" }]);
  const device = { id: "a1", name: "Kitchen", model: "", kind: "audio", host: "192.168.1.20" };
  app.send({ type: "castDevices", devices: [device, { ...device, id: "no host", host: "x" }], done: false });
  app.send({ type: "castDevices", devices: [device], done: true });
  app.send({ type: "castDevices", devices: [], done: true });
  await page.settle();
  assert.deepEqual(heard, [[["a1"], false], [["a1"], true]]);
});

test("the app's Bluetooth devices are listed, and it opens the output switcher", async (t) => {
  const { app, page } = await inApp(t);
  assert.equal(page.player.bluetooth, null);
  const device = { name: "WH-1000XM5", active: true };
  app.send({ type: "audioOutputs", bluetooth: [device, null, { active: true }, { name: 5 }, { name: "" }, { name: "x".repeat(101), active: "yes" }] });
  await page.settle();
  assert.deepEqual(page.player.bluetooth, [device, { name: "", active: false }, { name: "x".repeat(100), active: false }]);
  app.send({ type: "audioOutputs", bluetooth: "none" });
  await page.settle();
  assert.equal(page.player.bluetooth!.length, 3);
  app.send({ type: "audioOutputs", bluetooth: Array.from({ length: 17 }, () => device) });
  await page.settle();
  assert.equal(page.player.bluetooth!.length, 16);
  app.send({ type: "audioOutputs", bluetooth: [] });
  await page.settle();
  assert.deepEqual(page.player.bluetooth, []);
  page.player.chooseOutput();
  assert.deepEqual(app.got("outputPicker"), [{ type: "outputPicker" }]);
  page.player.signOut();
  page.player.reset();
  assert.equal(page.player.bluetooth, null);
});
