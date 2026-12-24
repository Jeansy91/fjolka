// The addresses of the pages.
import { test } from "node:test";
import assert from "node:assert/strict";
import "./testing/hooks.ts";
import { setGlobal } from "./testing/browser.ts";

test("the downloads are a tab of the library", async () => {
  const at = (path: string) => setGlobal("location", new URL(path, "http://fjolka.test/"));
  at("/library/downloads");
  setGlobal("document", new EventTarget());
  setGlobal("addEventListener", () => {});
  setGlobal("history", { pushState: (_: unknown, __: string, path: string) => at(path) });
  setGlobal("scrollTo", () => {});
  const { router } = (await import(new URL("./router.svelte.ts", import.meta.url).href)) as typeof import("./router.svelte.ts");
  assert.deepEqual(router.route, { name: "library", tab: "downloads", sort: "title", unlisted: false });
  router.go("/library/nothing");
  assert.deepEqual(router.route, { name: "library", tab: "albums", sort: "title", unlisted: false });
  router.go("/library/liked?playlist=none");
  assert.deepEqual(router.route, { name: "library", tab: "liked", sort: "title", unlisted: true });
});
