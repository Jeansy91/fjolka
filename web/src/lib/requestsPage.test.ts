// Tabs, groups and addresses of the wishes page.
import { test } from "node:test";
import assert from "node:assert/strict";
import { groupLists, groupTab, movedRequests, requestsPage, splitLimit, tabColumns, type RequestsGroup } from "./requestsPage.ts";

test("every group has a page in its tab", () => {
  assert.deepEqual(requestsPage(undefined), { tab: "albums", group: null });
  assert.deepEqual(requestsPage("artists"), { tab: "artists", group: null });
  assert.deepEqual(requestsPage("history"), { tab: "history", group: null });
  assert.deepEqual(requestsPage("upcoming"), { tab: "albums", group: "upcoming" });
  assert.deepEqual(requestsPage("monitored"), { tab: "artists", group: "monitored" });
  assert.deepEqual(requestsPage("downloads"), { tab: "history", group: "downloads" });
  assert.equal(requestsPage("nothing"), null);
  assert.equal(requestsPage("toString"), null);
  for (const admin of [true, false]) {
    for (const tab of ["albums", "artists", "history"] as const) {
      for (const group of tabColumns(tab, admin).flat()) assert.equal(groupTab[group], tab, group);
    }
  }
  assert.ok(Object.keys(groupTab).every((g) => requestsPage(g)?.group === (g as RequestsGroup)));
});

test("old links lead to the new pages", () => {
  assert.equal(movedRequests("/requests/wanted"), "/requests/searching");
  assert.equal(movedRequests("/requests/releases"), "/requests/new");
  assert.equal(movedRequests("/requests/wishes"), "/requests");
  assert.equal(movedRequests("/requests?tab=wanted&q=abc"), "/requests/searching?q=abc");
  assert.equal(movedRequests("/requests?tab=releases"), "/requests/new");
  assert.equal(movedRequests("/requests?tab=downloads"), "/requests/downloads");
  assert.equal(movedRequests("/requests?tab=monitored"), "/requests/monitored");
  assert.equal(movedRequests("/requests?tab=wishes"), "/requests");
  for (const path of ["/requests", "/requests?q=a", "/requests/downloads", "/requests/waiting?import=3", "/requests/artist/x", "/library/wanted"]) {
    assert.equal(movedRequests(path), path);
  }
});

test("the overview limit is shared in order", () => {
  assert.deepEqual(splitLimit([2, 1, 9], 5), [2, 1, 2]);
  assert.deepEqual(splitLimit([7, 3, 1], 5), [5, 0, 0]);
  assert.deepEqual(splitLimit([0, 0, 3], 5), [0, 0, 3]);
  assert.deepEqual(splitLimit([1, 1, 1], 5), [1, 1, 1]);
});

test("only admins have imports and failures among what waits", () => {
  assert.deepEqual(groupLists("waiting", true), ["pending", "imports", "failed"]);
  assert.deepEqual(groupLists("waiting", false), ["pending"]);
  assert.deepEqual(groupLists("new", false), ["recent"]);
});
