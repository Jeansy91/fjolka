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

let pages = 0;

/** A fresh load of the preferences with this stored mode, on a system that is dark or not. */
async function open(stored: string | null, systemDark: boolean) {
  const local = new FakeStorage();
  if (stored !== null) local.map.set("fjolka.mode", stored);
  const system = Object.assign(new EventTarget(), { matches: systemDark });
  const root = { lang: "", dataset: {} as Record<string, string> };
  setGlobal("localStorage", local);
  setGlobal("matchMedia", () => system);
  setGlobal("document", { documentElement: root });
  const { prefs } = (await import(new URL(`./prefs.svelte.ts?mode=${++pages}`, import.meta.url).href)) as typeof import("./prefs.svelte.ts");
  const switchSystem = (dark: boolean) => {
    system.matches = dark;
    system.dispatchEvent(new Event("change"));
  };
  return { prefs, local, root, switchSystem };
}

test("without a stored choice the system is followed, and nothing is stored", async () => {
  for (const dark of [true, false]) {
    const { prefs, local, root, switchSystem } = await open(null, dark);
    assert.equal(prefs.modeChoice, "system");
    assert.equal(prefs.mode, dark ? "dark" : "light");
    switchSystem(!dark);
    assert.equal(prefs.mode, dark ? "light" : "dark");
    assert.equal(root.dataset.mode, dark ? "light" : "dark");
    assert.equal(local.getItem("fjolka.mode"), null);
  }
});

test("an invalid stored value counts as system", async () => {
  const { prefs } = await open("sepia", true);
  assert.equal(prefs.modeChoice, "system");
  assert.equal(prefs.mode, "dark");
});

test("a stored system choice shows the system's mode", async () => {
  for (const dark of [true, false]) {
    const { prefs } = await open("system", dark);
    assert.equal(prefs.modeChoice, "system");
    assert.equal(prefs.mode, dark ? "dark" : "light");
  }
});

test("with the system choice a change of the system is followed at once", async () => {
  const { prefs, local, root, switchSystem } = await open("light", false);
  prefs.setMode("system");
  assert.equal(local.getItem("fjolka.mode"), "system");
  switchSystem(true);
  assert.equal(prefs.mode, "dark");
  assert.equal(root.dataset.mode, "dark");
  switchSystem(false);
  assert.equal(prefs.mode, "light");
  assert.equal(root.dataset.mode, "light");
});

test("an explicit choice ignores the system", async () => {
  const { prefs, root, switchSystem } = await open("system", false);
  prefs.setMode("dark");
  switchSystem(true);
  switchSystem(false);
  assert.equal(prefs.mode, "dark");
  assert.equal(root.dataset.mode, "dark");
});

test("the toggle leaves system with the opposite of what is shown", async () => {
  const { prefs, local, root, switchSystem } = await open("system", true);
  prefs.toggleMode();
  assert.equal(prefs.modeChoice, "light");
  assert.equal(local.getItem("fjolka.mode"), "light");
  assert.equal(root.dataset.mode, "light");
  switchSystem(true);
  assert.equal(prefs.mode, "light");
});

test("without matchMedia the system choice shows light", async () => {
  setGlobal("localStorage", new FakeStorage());
  setGlobal("matchMedia", undefined);
  setGlobal("document", { documentElement: { dataset: {} } });
  const { prefs } = (await import(new URL(`./prefs.svelte.ts?mode=${++pages}`, import.meta.url).href)) as typeof import("./prefs.svelte.ts");
  prefs.setMode("system");
  assert.equal(prefs.mode, "light");
});
