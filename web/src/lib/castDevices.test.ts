import { test } from "node:test";
import assert from "node:assert/strict";
import type { CastDevice } from "./api/index.ts";
import { joinFound, mergeCastDevices } from "./castDevices.ts";
import type { FoundDevice } from "./player/nativeBridge.ts";

const known = (id: string, over: Partial<CastDevice> = {}): CastDevice => ({ id, name: `Server ${id}`, model: "", kind: "video", manual: false, inUse: false, host: "192.168.1.10", ...over });
const found = (id: string, host = "192.168.1.10"): FoundDevice => ({ id, name: `Phone ${id}`, model: "Nest", kind: "audio", host });

test("a device both found is listed once, as the server has it", () => {
  assert.deepEqual(mergeCastDevices([known("a")], [found("a")], true), [known("a")]);
  assert.deepEqual(mergeCastDevices([known("manual-1", { manual: true })], [found("a")], true), [known("manual-1", { manual: true })]);
});

test("what only the app found is for admins, with the address to add", () => {
  const list = mergeCastDevices([known("a")], [found("b", "192.168.1.20")], true);
  assert.deepEqual(list[1], { id: "b", name: "Phone b", model: "Nest", kind: "audio", manual: false, inUse: false, addAt: "192.168.1.20" });
  assert.deepEqual(mergeCastDevices([known("a", { host: undefined })], [found("a"), found("b", "192.168.1.20")], false), [known("a", { host: undefined })]);
});

test("a device added by hand that has a new address is to be added again", () => {
  const server = [known("a", { manual: true })];
  const [d] = mergeCastDevices(server, [found("a", "192.168.1.30")], true);
  assert.deepEqual(d, { ...server[0], addAt: "192.168.1.30" });
  assert.equal(mergeCastDevices(server, [found("a", "192.168.1.30")], false)[0].addAt, undefined);
});

test("not if it was added by name, or the server found it itself", () => {
  for (const over of [{ manual: true, host: "kitchen.local" }, { manual: false }]) {
    const list = mergeCastDevices([known("a", over)], [found("a", "192.168.1.30")], true);
    assert.deepEqual(list, [known("a", over)]);
  }
});

test("a match by ID goes before one by address", () => {
  // "a" moved away and "b" now has its old address.
  const list = mergeCastDevices([known("a", { manual: true })], [found("b"), found("a", "192.168.1.30")], true);
  assert.deepEqual(list.map((d) => [d.id, d.addAt]), [["a", "192.168.1.30"], ["b", "192.168.1.10"]]);
});

test("the last search's devices stay until the running one is over", () => {
  assert.deepEqual(joinFound([found("a", "192.168.1.30")], [found("a"), found("b")]), [found("a", "192.168.1.30"), found("b")]);
});
