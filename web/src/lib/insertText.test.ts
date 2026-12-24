// Run with `npm test` (node --test).
import assert from "node:assert/strict";
import { test } from "node:test";
import { insertText } from "./insertText.ts";

const template = "{artist}/{title}.{ext}";

test("inserts at the cursor in the middle", () => {
  assert.deepEqual(insertText(template, "{year}", { start: 9, end: 9 }), { text: "{artist}/{year}{title}.{ext}", caret: 15 });
});

test("replaces the selection", () => {
  assert.deepEqual(insertText(template, "{album}", { start: 9, end: 16 }), { text: "{artist}/{album}.{ext}", caret: 16 });
});

test("inserts at the start", () => {
  assert.deepEqual(insertText(template, "{year}", { start: 0, end: 0 }), { text: "{year}{artist}/{title}.{ext}", caret: 6 });
});

test("inserts at the very end, after the extension", () => {
  const end = template.length;
  assert.deepEqual(insertText(template, "{year}", { start: end, end }), { text: "{artist}/{title}.{ext}{year}", caret: 28 });
});

test("without a cursor inserts before the extension", () => {
  assert.deepEqual(insertText(template, "{year}"), { text: "{artist}/{title}{year}.{ext}", caret: 22 });
});

test("without a cursor or extension appends", () => {
  assert.deepEqual(insertText("{artist}/", "{title}"), { text: "{artist}/{title}", caret: 16 });
});
