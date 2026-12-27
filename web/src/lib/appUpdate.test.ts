import { test } from "node:test";
import assert from "node:assert/strict";
import { browserUpdate, dismissUpdateHint, updateToHint, updateView } from "./appUpdate.ts";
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

const browser = (over: Partial<NativeAppInfo> = {}) => info({ updates: "browser", autoUpdate: false, allowed: false, ...over });

test("an app that leaves installing to the phone says so", () => {
  const said = parse({ type: "app", version: "1", updates: "browser", status: "ready", newVersion: "2", more: 1 });
  assert.deepEqual(said, browser({ status: "ready", newVersion: "2" }));
  assert.equal("updates" in (parse(info()) as NativeAppInfo), false);
  assert.equal("updates" in (parse({ ...info(), updates: "someday" }) as NativeAppInfo), false);
});

test("what the settings show for an app without its own updater", () => {
  assert.equal(browserUpdate(browser({ status: "off" })), null);
  assert.deepEqual(browserUpdate(browser()), { state: "current" });
  assert.deepEqual(browserUpdate(browser({ status: "checking" })), { state: "checking", version: undefined });
  assert.deepEqual(browserUpdate(browser({ status: "ready", newVersion: "2" })), { state: "available", version: "2" });
  assert.deepEqual(browserUpdate(browser({ status: "failed" })), { state: "failed" });
  assert.deepEqual(browserUpdate(browser({ status: "failed", newVersion: "2" })), { state: "downloadFailed", version: "2" });
});

test("a new version is pointed out until its hint is closed", (t) => {
  const stored = new Map<string, string>();
  const real = Object.getOwnPropertyDescriptor(globalThis, "localStorage");
  Object.defineProperty(globalThis, "localStorage", {
    configurable: true,
    value: { getItem: (k: string) => stored.get(k) ?? null, setItem: (k: string, v: string) => stored.set(k, v) },
  });
  t.after(() => (real ? Object.defineProperty(globalThis, "localStorage", real) : delete (globalThis as { localStorage?: unknown }).localStorage));
  const newer = browser({ status: "ready", newVersion: "2" });
  assert.equal(updateToHint(null), null);
  assert.equal(updateToHint(browser()), null);
  // An older app installs it itself.
  assert.equal(updateToHint(info({ status: "ready", newVersion: "2" })), null);
  assert.equal(updateToHint(newer), "2");
  dismissUpdateHint("2");
  assert.equal(updateToHint(newer), null);
  assert.equal(updateToHint(browser({ status: "ready", newVersion: "3" })), "3");
});
