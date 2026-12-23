import { test } from "node:test";
import assert from "node:assert/strict";
import { createPublisher, takeoverState, type Report, type Shared } from "./deviceSync.ts";

const queue = { userId: 1, trackIds: [5, 6], context: "", radio: null, radioSeen: [], reasons: {}, suggestions: {}, shuffled: false, original: [], next: [] };
const progress = { index: 0, position: 0, playing: true, casting: true, played: [0], startedAt: "2026-01-02T03:04:05.000Z", listenedMs: 4000, savedAt: 1 };

function setup() {
  let time = 0;
  const player = { queueId: "a", trackId: 5, position: 0, playing: true, owns: true, index: 0 };
  const sent: Report[] = [];
  const pending: { resolve(): void; reject(e: unknown): void }[] = [];
  const timers: { fn: () => void; ms: number }[] = [];
  const read = (): Shared => ({
    queueId: player.queueId,
    trackId: player.trackId,
    queueLength: 2,
    progress: { ...progress, index: player.index, position: player.position, playing: player.playing },
    queue: () => queue,
  });
  const publisher = createPublisher({
    read,
    owns: () => player.owns,
    send: (r) => {
      sent.push(r);
      return new Promise((resolve, reject) => pending.push({ resolve, reject }));
    },
    now: () => time,
    wait: (fn, ms) => {
      const timer = { fn, ms };
      timers.push(timer);
      return () => {
        const i = timers.indexOf(timer);
        if (i >= 0) timers.splice(i, 1);
      };
    },
  });
  const settle = async (ok = true, error: unknown = new Error("offline")) => {
    const p = pending.shift()!;
    if (ok) p.resolve();
    else p.reject(error);
    await new Promise((r) => setImmediate(r));
  };
  const later = (ms: number) => {
    time += ms;
    player.position += player.playing ? ms / 1000 : 0;
  };
  return { player, sent, timers, publisher, settle, later };
}

test("the queue goes along only when it changed", async () => {
  const s = setup();
  s.publisher.changed();
  assert.ok(s.sent[0].queue);
  await s.settle();
  s.later(1000);
  s.player.playing = false;
  s.publisher.changed();
  assert.equal(s.sent[1].queue, undefined);
  assert.equal(s.sent[1].state.playing, false);
  await s.settle();
  s.player.queueId = "b";
  s.publisher.changed();
  assert.ok(s.sent[2].queue);
});

test("a steady song is sent every 10 seconds, a seek at once", async () => {
  const s = setup();
  s.publisher.changed();
  await s.settle();
  s.later(5000);
  s.publisher.changed();
  assert.equal(s.sent.length, 1);
  s.later(5000);
  s.publisher.changed();
  assert.equal(s.sent.length, 2);
  await s.settle();
  s.later(100);
  s.player.position = 90;
  s.publisher.changed();
  assert.equal(s.sent[2].state.positionMs, 90000);
});

test("one request at a time, then only the newest state", async () => {
  const s = setup();
  s.publisher.changed();
  s.player.trackId = 6;
  s.publisher.changed();
  s.player.playing = false;
  s.publisher.changed();
  assert.equal(s.sent.length, 1);
  await s.settle();
  assert.equal(s.sent.length, 2);
  assert.equal(s.sent[1].state.trackId, 6);
  assert.equal(s.sent[1].state.playing, false);
  await s.settle();
  assert.equal(s.sent.length, 2);
});

test("a failed report is tried again with its queue, with growing delays", async () => {
  const s = setup();
  s.publisher.changed();
  await s.settle(false);
  assert.equal(s.timers[0].ms, 2000);
  s.timers.shift()!.fn();
  assert.ok(s.sent[1].queue);
  await s.settle(false);
  assert.equal(s.timers[0].ms, 4000);
});

test("a refused report is not repeated", async () => {
  const s = setup();
  s.publisher.changed();
  await s.settle(false, { status: 413 });
  assert.equal(s.timers.length, 0);
});

test("flush resolves once a state taken after the call has arrived", async () => {
  const s = setup();
  s.publisher.changed();
  let done = false;
  const flushed = s.publisher.flush(true).then(() => (done = true));
  await s.settle();
  assert.equal(done, false);
  assert.ok(s.sent[1].queue);
  await s.settle();
  await flushed;
  assert.equal(done, true);
});

test("closing says that nothing plays any more, without the queue", async () => {
  const s = setup();
  s.publisher.changed();
  await s.settle();
  const last = s.publisher.close();
  assert.equal(last?.queue, undefined);
  assert.equal(last?.state.playing, false);
  assert.equal(last?.state.progress.playing, false);
  s.publisher.changed();
  assert.equal(s.sent.length, 1);
});

test("closing a tab that wasn't playing says nothing", () => {
  const s = setup();
  s.player.owns = false;
  s.player.playing = false;
  assert.equal(s.publisher.close(), null);
});

test("another device's state becomes one of ours", () => {
  const state = takeoverState({ queue, progress, positionMs: 61500 });
  assert.equal(state?.position, 61.5);
  assert.equal(state?.casting, false);
  assert.equal(state?.startedAt, progress.startedAt);
  assert.equal(state?.listenedMs, 4000);
  assert.deepEqual(state?.trackIds, [5, 6]);
});

test("a device without a usable queue gives nothing", () => {
  assert.equal(takeoverState({ positionMs: 0 }), null);
  assert.equal(takeoverState({ queue: { ...queue, trackIds: [] }, progress, positionMs: 0 }), null);
});
