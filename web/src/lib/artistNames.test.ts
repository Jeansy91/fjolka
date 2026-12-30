import { test } from "node:test";
import assert from "node:assert/strict";
import { artistNames } from "./artistNames.ts";

test("missing fields are empty, as from the offline server of the Android app", () => {
  assert.deepEqual(artistNames({}), { current: "", former: [], other: [] });
  assert.deepEqual(artistNames({ currentName: null, formerNames: [], otherNames: [] }), { current: "", former: [], other: [] });
});

test("the names of the server are passed on", () => {
  assert.deepEqual(artistNames({ currentName: "Electric Callboy", formerNames: ["Eskimo Callboy"], otherNames: ["Esquimau Callboy"] }), {
    current: "Electric Callboy",
    former: ["Eskimo Callboy"],
    other: ["Esquimau Callboy"],
  });
});
