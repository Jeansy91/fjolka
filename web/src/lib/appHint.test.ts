import { beforeEach, test } from "node:test";
import assert from "node:assert/strict";
import "./testing/hooks.ts";
import { dismissHint, hintDismissed, isAndroid, wantsHint } from "./appHint.ts";
import { FakeStorage, setGlobal } from "./testing/browser.ts";

const phone = { userAgent: "Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 Chrome/130.0.0.0 Mobile Safari/537.36" };
const desktop = { userAgent: "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/130.0.0.0 Safari/537.36" };
const release = async () => ({ versionName: "1" });

beforeEach(() => setGlobal("localStorage", new FakeStorage()));

test("Android is told by the client hints or else by the user agent", () => {
  assert.equal(isAndroid(phone), true);
  assert.equal(isAndroid({ ...desktop, userAgentData: { platform: "Android" } }), true);
  assert.equal(isAndroid(desktop), false);
  assert.equal(isAndroid({ userAgent: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)" }), false);
});

test("an Android browser gets the hint when the server has an app", async () => {
  assert.equal(await wantsHint(phone, false, release), true);
});

test("elsewhere and in the app the server isn't even asked", async () => {
  let asked = 0;
  const ask = async () => ++asked;
  assert.equal(await wantsHint(desktop, false, ask), false);
  assert.equal(await wantsHint(phone, true, ask), false);
  assert.equal(asked, 0);
});

test("no hint from a server without an app", async () => {
  const { api } = await import("./api/index.ts");
  setGlobal("fetch", async () => new Response(JSON.stringify({ error: "not found" }), { status: 404 }));
  assert.equal(await api.androidApp(), null);
  assert.equal(await wantsHint(phone, false, () => api.androidApp()), false);
  assert.equal(await wantsHint(phone, false, () => Promise.reject(new Error("offline"))), false);
});

test("a closed hint stays closed", async () => {
  assert.equal(hintDismissed(), false);
  dismissHint();
  assert.equal(hintDismissed(), true);
  assert.equal(await wantsHint(phone, false, release), false);
});
