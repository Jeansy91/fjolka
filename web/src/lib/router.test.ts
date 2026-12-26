// The addresses of the pages.
import { test } from "node:test";
import assert from "node:assert/strict";
import "./testing/hooks.ts";
import { setGlobal } from "./testing/browser.ts";

test("the downloads are a section of the settings", async () => {
  const at = (path: string) => setGlobal("location", new URL(path, "http://fjolka.test/"));
  const to = (_: unknown, __: string, path: string) => at(path);
  at("/library/downloads");
  setGlobal("document", new EventTarget());
  setGlobal("addEventListener", () => {});
  setGlobal("history", { pushState: to, replaceState: to });
  setGlobal("scrollTo", () => {});
  const { router } = (await import(new URL("./router.svelte.ts", import.meta.url).href)) as typeof import("./router.svelte.ts");
  // An old link: the address is replaced.
  assert.deepEqual(router.route, { name: "settings", section: "downloads" });
  assert.equal(location.pathname, "/settings/downloads");
  router.go("/library/nothing");
  assert.deepEqual(router.route, { name: "library", tab: "albums", sort: "title", unlisted: false });
  router.go("/library/downloads/?a=1#b");
  assert.deepEqual(router.route, { name: "settings", section: "downloads" });
  // The admin section of the same name doesn't take it over.
  router.go("/settings/downloads");
  assert.deepEqual(router.route, { name: "settings", section: "downloads" });
  router.go("/settings/people");
  assert.deepEqual(router.route, { name: "admin", section: "people" });
  router.go("/library/liked?playlist=none");
  assert.deepEqual(router.route, { name: "library", tab: "liked", sort: "title", unlisted: true });
});
