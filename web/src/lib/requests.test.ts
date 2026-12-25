import { test } from "node:test";
import assert from "node:assert/strict";
import "./testing/hooks.ts";
import { FakeStorage, setGlobal } from "./testing/browser.ts";
import { Failure, FakeServer } from "./testing/server.ts";

test("whether downloads are set up is learned from the server and remembered", async () => {
  const server = new FakeServer();
  setGlobal("fetch", server.fetch);
  setGlobal("localStorage", new FakeStorage());
  setGlobal("document", { documentElement: { dataset: {} } });
  const load = async (page: number) => ((await import(`./requests.svelte.ts?page=${page}`)) as typeof import("./requests.svelte.ts")).requests;
  const answer = (downloadsConfigured: boolean) => server.on("GET /api/acquisition/info", () => ({ downloadsConfigured }));

  let requests = await load(1);
  assert.equal(requests.configured, null);
  assert.equal(requests.usable, false);

  answer(true);
  await requests.loadInfo();
  assert.equal(requests.configured, true);
  assert.equal(requests.usable, true);

  requests = await load(2);
  assert.equal(requests.usable, true);

  server.on("GET /api/acquisition/info", () => new Failure(500));
  await requests.loadInfo();
  assert.equal(requests.configured, true);

  answer(false);
  await requests.loadInfo();
  assert.equal(requests.configured, false);
  assert.equal(requests.usable, false);
  assert.equal((await load(3)).configured, false);
});
