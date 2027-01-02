import { test } from "node:test";
import assert from "node:assert/strict";
import type { CastDevice } from "./api/index.ts";
import { joinFound, mergeCastDevices } from "./castDevices.ts";
import type { FoundDevice } from "./player/nativeBridge.ts";

const known = (id: string, over: Partial<CastDevice> = {}): CastDevice => ({ id, name: `Server ${id}`, model: "Ultra", kind: "video", manual: false, inUse: false, host: "192.168.1.10", ...over });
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

test("a device stored without a model shows the found one's, and is to be added again", () => {
  for (const id of ["a", "manual-1"]) {
    const server = [known(id, { manual: true, model: "" })];
    const list = mergeCastDevices(server, [found("a")], true);
    assert.deepEqual(list, [{ ...server[0], model: "Nest", kind: "audio", addAt: "192.168.1.10" }]);
    assert.deepEqual(server, [known(id, { manual: true, model: "" })]);
  }
});

test("only an admin adds it again, and only if it was added by hand with an address", () => {
  for (const [over, admin] of [[{ manual: true, host: undefined }, false], [{ manual: true, host: "kitchen.local" }, true], [{ manual: false }, true]] as const) {
    const server = [known("a", { ...over, model: "" })];
    assert.deepEqual(mergeCastDevices(server, [found("a")], admin), [{ ...server[0], model: "Nest", kind: "audio" }]);
  }
});

test("the server's model stays", () => {
  for (const id of ["a", "manual-1"]) {
    assert.deepEqual(mergeCastDevices([known(id, { manual: true })], [found("a")], true), [known(id, { manual: true })]);
  }
});

test("the last search's devices stay until the running one is over", () => {
  assert.deepEqual(joinFound([found("a", "192.168.1.30")], [found("a"), found("b")]), [found("a", "192.168.1.30"), found("b")]);
});

test("a found device that Music Assistant has as a player is not listed again", () => {
  const ma = known("ma-1", { via: "music-assistant", name: "Kitchen", host: "192.168.1.40" });
  // Same address, or the same name.
  assert.deepEqual(mergeCastDevices([ma], [found("a", "192.168.1.40")], true), [ma]);
  assert.deepEqual(mergeCastDevices([ma], [{ ...found("a", "192.168.1.50"), name: "Kitchen" }], true), [ma]);
  const noHost = { ...ma, host: undefined };
  assert.deepEqual(mergeCastDevices([noHost], [{ ...found("a"), name: "Kitchen" }], true), [noHost]);
  assert.equal(mergeCastDevices([ma], [found("b", "192.168.1.50")], true).length, 2);
});

test("the Chromecast entry still matches when Music Assistant's player shares its address", () => {
  const ma = known("ma-1", { via: "music-assistant", model: "" });
  const server = [ma, known("manual-1", { manual: true, model: "" })];
  const list = mergeCastDevices(server, [found("a")], true);
  assert.deepEqual(list, [ma, { ...server[1], model: "Nest", kind: "audio", addAt: "192.168.1.10" }]);
});
