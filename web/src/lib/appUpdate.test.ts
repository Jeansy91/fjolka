import { test } from "node:test";
import assert from "node:assert/strict";
import { dismissUpdateHint, tapUpdateView, updateToHint, updateView } from "./appUpdate.ts";
import { parseMessage, type NativeAppInfo } from "./player/nativeBridge.ts";

const info = (over: Partial<NativeAppInfo> = {}): NativeAppInfo => ({ type: "app", version: "1", autoUpdate: true, allowed: true, status: "current", ...over });
const parse = (message: object) => parseMessage(JSON.stringify(message));

test("the app message is read defensively", () => {
  assert.deepEqual(parse(info({ status: "ready", newVersion: "2" })), info({ status: "ready", newVersion: "2" }));
  assert.deepEqual(parse({ type: "app", version: "1", status: "off", newVersion: 2 }), info({ status: "off", autoUpdate: false, allowed: false, newVersion: undefined }));
  assert.equal(parse({ type: "app", version: "1", status: "soon" }), null);
  assert.equal(parse({ type: "app", status: "current" }), null);
});

test("the progress of a download", () => {
  const loading = (progress: unknown, status = "downloading") => parse({ ...info(), status, progress }) as NativeAppInfo;
  assert.deepEqual(loading({ loaded: 3, size: 6 }).progress, { loaded: 3, size: 6 });
  assert.deepEqual(loading({ loaded: 9, size: 6 }).progress, { loaded: 6, size: 6 });
  assert.deepEqual(loading({ loaded: -1, size: 6 }).progress, { loaded: 0, size: 6 });
  for (const progress of [undefined, null, 3, { loaded: 3 }, { loaded: 0, size: 0 }, { loaded: 3, size: "6" }]) {
    assert.equal("progress" in loading(progress), false);
  }
  assert.equal("progress" in loading({ loaded: 3, size: 6 }, "ready"), false);
});

test("what the settings show for an older app in each state", () => {
  assert.equal(updateView(info({ status: "off" })), null);
  assert.deepEqual(updateView(info()), { state: "current", button: "check", busy: false });
  assert.deepEqual(updateView(info({ status: "checking" })), { state: "checking", button: "check", busy: true });
  assert.deepEqual(updateView(info({ status: "downloading" })), { state: "downloading", button: "check", busy: true });
  assert.deepEqual(updateView(info({ status: "failed" })), { state: "failed", button: "check", busy: false });
  assert.deepEqual(updateView(info({ status: "ready" })), { state: "waiting", button: "install", busy: false });
  assert.deepEqual(updateView(info({ status: "ready", autoUpdate: false })), { state: "ready", button: "install", busy: false });
  assert.deepEqual(updateView(info({ status: "ready", allowed: false })), { state: "ready", button: "check", busy: false });
});

const tapping = (over: Partial<NativeAppInfo> = {}) => info({ updates: "tap", autoUpdate: false, ...over });

test("an app that installs only when asked to says so", () => {
  const said = parse({ type: "app", version: "1", updates: "tap", allowed: true, status: "ready", newVersion: "2", more: 1 });
  assert.deepEqual(said, tapping({ status: "ready", newVersion: "2" }));
  assert.equal("updates" in (parse(info()) as NativeAppInfo), false);
  assert.equal("updates" in (parse({ ...info(), updates: "someday" }) as NativeAppInfo), false);
});

test("what an app that installs on a tap shows", () => {
  assert.equal(tapUpdateView(tapping({ status: "off" })), null);
  assert.deepEqual(tapUpdateView(tapping()), { state: "current", version: undefined, busy: false });
  assert.deepEqual(tapUpdateView(tapping({ status: "checking" })), { state: "checking", version: undefined, busy: true });
  assert.deepEqual(tapUpdateView(tapping({ status: "ready", newVersion: "2" })), { state: "ready", version: "2", busy: false });
  assert.deepEqual(tapUpdateView(tapping({ status: "downloading", newVersion: "2" })), { state: "downloading", version: "2", busy: true });
  assert.deepEqual(tapUpdateView(tapping({ status: "failed", newVersion: "2" })), { state: "failed", version: "2", busy: false });
});

test("a new version is pointed out until its hint is closed", (t) => {
  const stored = new Map<string, string>();
  const real = Object.getOwnPropertyDescriptor(globalThis, "localStorage");
  Object.defineProperty(globalThis, "localStorage", {
    configurable: true,
    value: { getItem: (k: string) => stored.get(k) ?? null, setItem: (k: string, v: string) => stored.set(k, v) },
  });
  t.after(() => (real ? Object.defineProperty(globalThis, "localStorage", real) : delete (globalThis as { localStorage?: unknown }).localStorage));
  const newer = tapping({ status: "ready", newVersion: "2" });
  assert.equal(updateToHint(null), null);
  assert.equal(updateToHint(tapping()), null);
  assert.equal(updateToHint(tapping({ status: "off", newVersion: "2" })), null);
  // An older app installs it itself.
  assert.equal(updateToHint(info({ status: "ready", newVersion: "2" })), null);
  assert.equal(updateToHint(newer), "2");
  dismissUpdateHint("2");
  assert.equal(updateToHint(newer), null);
  assert.equal(updateToHint(tapping({ status: "ready", newVersion: "3" })), "3");
});
