// The message files are split by area (web/messages/<locale>/<area>.json) and listed in
// project.inlang/settings.json. The inlang plugin silently skips a listed file that is
// missing and silently lets a later file override a key, so both are checked here.

import { test } from "node:test";
import assert from "node:assert/strict";
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { join, resolve } from "node:path";

const web = resolve(import.meta.dirname, "../..");
const settings = JSON.parse(readFileSync(join(web, "project.inlang/settings.json"), "utf8"));
const locales: string[] = settings.locales;
const patterns: string[] = settings["plugin.inlang.messageFormat"].pathPattern;
const fileOf = (pattern: string, locale: string) => resolve(web, pattern.replace("{locale}", locale));

/** The message keys of one file, repeated ones included (JSON.parse would hide them). */
function keys(file: string): string[] {
  const text = readFileSync(file, "utf8");
  // Top-level keys: the files are indented by two spaces.
  const found = [...text.matchAll(/^ {2}("(?:[^"\\]|\\.)*")\s*:/gm)].map((m) => JSON.parse(m[1]) as string);
  assert.deepEqual([...new Set(found)].sort(), Object.keys(JSON.parse(text)).sort(), `${file}: expected one key per line, indented by two spaces`);
  return found.filter((k) => k !== "$schema");
}

test("every message file is listed in the settings and exists for every locale", () => {
  const listed = patterns.flatMap((p) => locales.map((l) => fileOf(p, l)));
  const present = readdirSync(join(web, "messages"), { recursive: true, encoding: "utf8" })
    .filter((f) => f.endsWith(".json"))
    .map((f) => join(web, "messages", f));
  assert.deepEqual(present.filter((f) => !listed.includes(f)), [], "files not covered by pathPattern");
  assert.deepEqual(listed.filter((f) => !existsSync(f)), [], "files listed in pathPattern but missing");
});

test("no message key appears twice", () => {
  for (const locale of locales) {
    const seen = new Map<string, string>();
    for (const pattern of patterns) {
      for (const key of keys(fileOf(pattern, locale))) {
        assert.equal(seen.get(key), undefined, `${locale}: "${key}" is in ${seen.get(key)} and in ${pattern}`);
        seen.set(key, pattern);
      }
    }
  }
});

test("all locales have the same keys in each file", () => {
  for (const pattern of patterns) {
    const base = keys(fileOf(pattern, settings.baseLocale)).sort();
    for (const locale of locales) {
      assert.deepEqual(keys(fileOf(pattern, locale)).sort(), base, `${pattern}: ${locale} differs from ${settings.baseLocale}`);
    }
  }
});
