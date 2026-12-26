import { test } from "node:test";
import assert from "node:assert/strict";
import { updateView } from "./appUpdate.ts";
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

test("what the settings show for each state", () => {
  assert.equal(updateView(info({ status: "off" })), null);
  assert.deepEqual(updateView(info()), { state: "current", button: "check", busy: false });
  assert.deepEqual(updateView(info({ status: "checking" })), { state: "checking", button: "check", busy: true });
  assert.deepEqual(updateView(info({ status: "downloading" })), { state: "downloading", button: "check", busy: true });
  assert.deepEqual(updateView(info({ status: "failed" })), { state: "failed", button: "check", busy: false });
  assert.deepEqual(updateView(info({ status: "ready" })), { state: "waiting", button: "install", busy: false });
  assert.deepEqual(updateView(info({ status: "ready", autoUpdate: false })), { state: "ready", button: "install", busy: false });
  assert.deepEqual(updateView(info({ status: "ready", allowed: false })), { state: "ready", button: "check", busy: false });
});
