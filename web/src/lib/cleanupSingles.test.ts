import { test } from "node:test";
import assert from "node:assert/strict";
import { commonAlbum } from "./cleanupSingles.ts";

const song = (title: string, album: string, albumId: number) => ({ title, album, albumId });

test("one album for all songs", () => {
  assert.deepEqual(commonAlbum([song("a", "X", 1), song("b", "X", 1)]), { album: "X", albumId: 1 });
  assert.deepEqual(commonAlbum([song("a", "X", 0)]), { album: "X", albumId: 0 });
});

test("songs on several albums", () => {
  assert.equal(commonAlbum([song("a", "X", 1), song("b", "Y", 2)]), null);
  // The same name is not the same album.
  assert.equal(commonAlbum([song("a", "X", 1), song("b", "X", 2)]), null);
  // Without ids the names decide.
  assert.equal(commonAlbum([song("a", "X", 0), song("b", "Y", 0)]), null);
  assert.equal(commonAlbum([]), null);
});
