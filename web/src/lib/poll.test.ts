import { test, type TestContext } from "node:test";
import assert from "node:assert/strict";
import { createPoller, poll } from "./poll.ts";

// Lets the awaits of a round finish; setImmediate is not mocked.
const flush = () => new Promise((r) => setImmediate(r));

async function tick(t: TestContext, ms: number) {
  t.mock.timers.tick(ms);
  await flush();
}

test("asks at once, then after the delay of the last answer", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  let calls = 0;
  let running = true;
  const stop = poll(async () => void calls++, () => (running ? 1000 : 10000));
  await flush();
  assert.equal(calls, 1);
  await tick(t, 999);
  assert.equal(calls, 1);
  running = false;
  await tick(t, 1);
  assert.equal(calls, 2);
  await tick(t, 9999);
  assert.equal(calls, 2);
  await tick(t, 1);
  assert.equal(calls, 3);
  stop();
});

test("keeps going after a failed round", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  let calls = 0;
  const stop = poll(async () => {
    calls++;
    throw new Error("offline");
  }, () => 1000);
  await flush();
  await tick(t, 1000);
  assert.equal(calls, 2);
  stop();
});

test("stop cancels the waiting round", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  let calls = 0;
  const stop = poll(async () => void calls++, () => 1000);
  await flush();
  stop();
  await tick(t, 5000);
  assert.equal(calls, 1);
});

test("stop during a round schedules nothing", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  let calls = 0;
  let answer = () => {};
  let wasCurrent: boolean | undefined;
  const stop = poll(async (current) => {
    calls++;
    await new Promise<void>((r) => (answer = r));
    wasCurrent = current();
  }, () => 1000);
  stop();
  answer();
  await flush();
  await tick(t, 5000);
  assert.equal(calls, 1);
  assert.equal(wasCurrent, false);
});

test("now() replaces the waiting round and outdates a running one", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  const answers: (() => void)[] = [];
  const seen: boolean[] = [];
  const p = createPoller(async (current) => {
    await new Promise<void>((r) => answers.push(r));
    seen.push(current());
  }, () => 1000);
  p.start();
  p.now();
  answers[1]();
  answers[0]();
  await flush();
  assert.deepEqual(seen, [true, false]);
  await tick(t, 1000);
  assert.equal(answers.length, 3); // one timer, not two
  p.stop();
});

test("hold pauses until now()", async (t) => {
  t.mock.timers.enable({ apis: ["setTimeout"] });
  let calls = 0;
  const p = createPoller(async () => void calls++, () => 1000);
  p.start();
  await flush();
  p.hold();
  await tick(t, 5000);
  assert.equal(calls, 1);
  await p.now();
  assert.equal(calls, 2);
  await tick(t, 1000);
  assert.equal(calls, 3);
  p.stop();
});
