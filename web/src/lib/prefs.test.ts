import { test } from "node:test";
import assert from "node:assert/strict";
import "./testing/hooks.ts";
import { FakeStorage, setGlobal } from "./testing/browser.ts";

test("lossless tags are on by default, and switching them off survives a reload", async () => {
  setGlobal("localStorage", new FakeStorage());
  setGlobal("document", { documentElement: { dataset: {} } });
  const load = async (page: number) => ((await import(`./prefs.svelte.ts?page=${page}`)) as typeof import("./prefs.svelte.ts")).prefs;

  let prefs = await load(1);
  assert.equal(prefs.tagged({ lossless: true }), true);
  assert.equal(prefs.tagged({ lossless: false }), false);
  prefs.setLosslessTags(false);
  assert.equal(prefs.tagged({ lossless: true }), false);

  prefs = await load(2);
  assert.equal(prefs.losslessTags, false);
  prefs.setLosslessTags(true);
  assert.equal((await load(3)).losslessTags, true);
});
