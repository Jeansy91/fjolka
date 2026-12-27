import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { themeIconName, themeIconNames, themeIconPath } from "./themeIcons.ts";

test("a missing or unknown name falls back to the music icon", () => {
  for (const name of [undefined, null, "", "nope", "toString", "__proto__"]) {
    assert.equal(themeIconName(name), "music", String(name));
    assert.equal(themeIconPath(name), themeIconPath("music"), String(name));
  }
  assert.equal(themeIconName("hat-glasses"), "hat-glasses");
});

test("the web app and the server know the same icons", () => {
  const go = readFileSync(resolve(import.meta.dirname, "../../../internal/discovery/themes_icons.go"), "utf8");
  const literal = go.match(/var ThemeIcons = \[\]string\{([^}]*)\}/);
  assert.ok(literal, "ThemeIcons not found");
  const names = [...literal[1].replace(/\/\/.*$/gm, "").matchAll(/"([^"]*)"/g)].map((m) => m[1]);
  assert.deepEqual([...themeIconNames], names);
});
