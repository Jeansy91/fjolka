import { test } from "node:test";
import assert from "node:assert/strict";
import { baseTitle, mergeSearch, type MergedSearch } from "./searchMerge.ts";
import type { AcqAlbum, AcqArtistHit, AcqSearch, AcqSongHit } from "./api/requests.ts";

const artist = (name: string, o: Partial<AcqArtistHit> = {}): AcqArtistHit => ({
  mbid: "",
  name,
  disambiguation: "",
  type: "",
  libraryId: null,
  monitored: false,
  requested: false,
  ...o,
});
const album = (title: string, o: Partial<AcqAlbum> = {}): AcqAlbum => ({
  mbid: "",
  title,
  artist: "Björk",
  artistMbid: null,
  primaryType: "Album",
  secondaryTypes: [],
  firstReleaseDate: "",
  year: null,
  status: "none",
  ...o,
});
const song = (title: string, o: Partial<AcqSongHit> = {}): AcqSongHit => ({
  mbid: "",
  title,
  artist: "Björk",
  artistMbid: null,
  lengthMs: 0,
  score: 0,
  album: null,
  libraryTrackId: null,
  ...o,
});
const answer = (o: Partial<AcqSearch>): AcqSearch => ({ artists: [], albums: [], songs: [], ...o });
const empty = (): MergedSearch => ({ artists: [], albums: [], songs: [] });
const merged = (...answers: Partial<AcqSearch>[]) => {
  const s = empty();
  for (const a of answers) mergeSearch(s, answer(a));
  return s;
};

test("drops bracket notes from titles", () => {
  assert.equal(baseTitle("Début (Remastered) [Deluxe (2CD)]"), "debut");
  assert.equal(baseTitle("( )"), "( )");
});

test("MusicBrainz fills Deezer hits in place and keeps their key, order and cover", () => {
  const s = merged(
    {
      albums: [
        album("Post", { deezerId: "1", coverUrl: "p.jpg" }),
        album("Debut (Remastered)", { deezerId: "2", coverUrl: "d.jpg" }),
      ],
    },
    {
      albums: [
        album("Vespertine", { mbid: "v" }),
        album("Debut", { mbid: "d", year: 1993, firstReleaseDate: "1993-07-05", status: "wanted" }),
      ],
    },
  );
  assert.deepEqual(
    s.albums.map((a) => [a.key, a.title, a.mbid]),
    [
      ["dz-1", "Post", ""],
      ["dz-2", "Debut (Remastered)", "d"],
      ["v", "Vespertine", "v"],
    ],
  );
  const d = s.albums[1];
  assert.equal(d.year, 1993);
  assert.equal(d.status, "wanted");
  assert.equal(d.coverUrl, "d.jpg");
});

test("Deezer fills MusicBrainz hits that came first", () => {
  const s = merged({ albums: [album("Debut", { mbid: "d" })] }, { albums: [album("Debut", { deezerId: "2", coverUrl: "d.jpg" })] });
  assert.equal(s.albums.length, 1);
  assert.equal(s.albums[0].key, "d");
  assert.equal(s.albums[0].coverUrl, "d.jpg");
});

test("one MusicBrainz hit is used once, preferring the same type", () => {
  const s = merged(
    { albums: [album("Army of Me", { deezerId: "1" }), album("Army of Me", { deezerId: "2", primaryType: "Single" })] },
    { albums: [album("Army of Me", { mbid: "s", primaryType: "Single" })] },
  );
  assert.deepEqual(
    s.albums.map((a) => a.mbid),
    ["", "s"],
  );
});

test("two MusicBrainz artists of the same name stay two", () => {
  const two = { artists: [artist("Nirvana", { mbid: "a" }), artist("Nirvana", { mbid: "b" })] };
  const dz = { artists: [artist("nirvana", { deezerId: "9", imageUrl: "n.jpg" })] };
  for (const s of [merged(dz, two), merged(two, dz)]) {
    assert.equal(s.artists.length, 2);
    assert.deepEqual(
      s.artists.map((a) => a.mbid),
      ["a", "b"],
    );
    assert.equal(s.artists[0].imageUrl, "n.jpg");
  }
});

test("asking again changes nothing in the order and takes new statuses", () => {
  const dz = { albums: [album("Post", { deezerId: "1" }), album("Debut", { deezerId: "2" })] };
  const mb = { albums: [album("Homogenic", { mbid: "h" }), album("Debut", { mbid: "d" })] };
  const s = merged(dz, mb);
  const keys = s.albums.map((a) => a.key);
  mergeSearch(s, answer({ albums: [album("Debut", { mbid: "d", status: "requested" }), album("Homogenic", { mbid: "h" })] }));
  mergeSearch(s, answer(dz));
  assert.deepEqual(
    s.albums.map((a) => a.key),
    keys,
  );
  assert.equal(s.albums[1].status, "requested");
});

test("a Deezer answer without an id does not take back a wish made after resolving", () => {
  const dz = { albums: [album("Post", { deezerId: "1" })] };
  const s = merged(dz);
  s.albums[0].mbid = "p";
  s.albums[0].status = "wanted";
  mergeSearch(s, answer(dz));
  assert.equal(s.albums[0].status, "wanted");
});

test("what one source finds in the library stays so", () => {
  const s = merged({ albums: [album("Post", { deezerId: "1", status: "library" })] }, { albums: [album("Post", { mbid: "p" })] });
  assert.equal(s.albums[0].status, "library");
});

test("songs are filled in, keeping the Deezer album and its cover", () => {
  const s = merged(
    { songs: [song("Joga", { deezerId: "5", album: album("Homogenic", { deezerId: "3", coverUrl: "h.jpg" }) })] },
    { songs: [song("Jóga", { mbid: "j", lengthMs: 1000, album: album("Homogenic", { mbid: "h", year: 1997 }) })] },
  );
  assert.equal(s.songs.length, 1);
  assert.equal(s.songs[0].key, "dz-5");
  assert.equal(s.songs[0].mbid, "j");
  assert.equal(s.songs[0].lengthMs, 1000);
  assert.deepEqual([s.songs[0].album?.mbid, s.songs[0].album?.coverUrl, s.songs[0].album?.year], ["h", "h.jpg", 1997]);
});
