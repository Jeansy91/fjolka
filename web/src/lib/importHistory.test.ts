import { test } from "node:test";
import assert from "node:assert/strict";
import { dayKey, groupByDay, nextOpen, REVIEW_CHUNK, sendReview, setReviewed, settleReview, worstIssue } from "./importHistory.ts";

const items = (...reviewed: boolean[]) => reviewed.map((r, i) => ({ albumId: i + 1, rev: 1, reviewed: r }));
const local = (day: number, hour: number) => new Date(2026, 2, day, hour).toISOString();

test("groups by local day and names today and yesterday", () => {
  const list = [local(10, 9), local(10, 0), local(9, 23), local(1, 12)].map((importedAt) => ({ importedAt }));
  const groups = groupByDay(list, new Date(2026, 2, 10, 12));
  assert.deepEqual(groups.map((g) => [g.when, g.items.length]), [["today", 2], ["yesterday", 1], ["earlier", 1]]);
  assert.equal(groups[2].key, dayKey(local(1, 12)));
});

test("yesterday works across a month boundary", () => {
  const groups = groupByDay([{ importedAt: new Date(2026, 1, 28, 12).toISOString() }], new Date(2026, 2, 1, 8));
  assert.equal(groups[0].when, "yesterday");
});

test("finds the next open item", () => {
  const list = items(true, false, true, false);
  assert.equal(nextOpen(list), 1);
  assert.equal(nextOpen(list, 1), 3);
  assert.equal(nextOpen(list, 3), -1);
  assert.equal(nextOpen(items(true, true)), -1);
});

test("ticking moves the counts only for items that change", () => {
  const list = items(true, false, false);
  const counts = { open: 10, done: 1 };
  assert.deepEqual(setReviewed(list, counts, [1, 2], true), [2]);
  assert.deepEqual(counts, { open: 9, done: 2 });
  setReviewed(list, counts, [1, 2], false);
  assert.deepEqual(counts, { open: 11, done: 0 });
});

test("an album missing from applied stays open", async () => {
  const list = items(false, false);
  const counts = { open: 2, done: 0 };
  const changed = setReviewed(list, counts, [1, 2], true);
  const result = await sendReview(list, true, async () => ({ applied: [1] }));
  settleReview(list, counts, changed, true, result);
  assert.deepEqual(result.missed, [2]);
  assert.deepEqual(list.map((i) => i.reviewed), [true, false]);
  assert.deepEqual(counts, { open: 1, done: 1 });
});

test("sends chunks and takes back what a failed request contained", async () => {
  const list = items(...Array<boolean>(REVIEW_CHUNK + 2).fill(false));
  const counts = { open: list.length, done: 0 };
  const changed = setReviewed(list, counts, list.map((i) => i.albumId), true);
  const sizes: number[] = [];
  const result = await sendReview(list, true, async (part) => {
    sizes.push(part.length);
    if (sizes.length > 1) throw new Error("offline");
    return { applied: part.map((p) => p.albumId) };
  });
  settleReview(list, counts, changed, true, result);
  assert.deepEqual(sizes, [REVIEW_CHUNK, 2]);
  assert.equal(result.failed, true);
  assert.deepEqual(counts, { open: 2, done: REVIEW_CHUNK });
});

test("a failed undo keeps the ticks", async () => {
  const list = items(true);
  const counts = { open: 0, done: 1 };
  const changed = setReviewed(list, counts, [1], false);
  settleReview(list, counts, changed, false, await sendReview(list, false, async () => Promise.reject(new Error("offline"))));
  assert.equal(list[0].reviewed, true);
  assert.deepEqual(counts, { open: 0, done: 1 });
});

test("the worst issue is the first problem", () => {
  const hint = { code: "blocky", severity: "hint" } as const;
  const problem = { code: "border", severity: "problem" } as const;
  assert.equal(worstIssue([hint, problem]), problem);
  assert.equal(worstIssue([hint]), hint);
  assert.equal(worstIssue([]), undefined);
});
