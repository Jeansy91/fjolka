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
