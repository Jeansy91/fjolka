import { test } from "node:test";
import assert from "node:assert/strict";
import { forgetShown, MAX_SHOWN, rememberShown, wasShown } from "./shownImages.ts";

test("remembers what was shown, until it is forgotten", () => {
  assert.equal(wasShown("/a?v=1"), false);
  rememberShown("/a?v=1");
  assert.equal(wasShown("/a?v=1"), true);
  assert.equal(wasShown("/a?v=2"), false);
  forgetShown("/a?v=1");
  assert.equal(wasShown("/a?v=1"), false);
});

test("drops the oldest above the limit, one shown again counts as new", () => {
  for (let i = 0; i < MAX_SHOWN; i++) rememberShown(`/${i}`);
  rememberShown("/0");
  rememberShown("/new");
  assert.equal(wasShown("/1"), false);
  for (const url of ["/0", "/2", "/new"]) assert.equal(wasShown(url), true, url);
});
