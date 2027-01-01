import { test } from "node:test";
import assert from "node:assert/strict";
import { ARTIST_GAP, permutation, persons, shuffleTracks, spaceExtras, spread, type Shufflable } from "./shuffle.ts";

// A small seeded generator (mulberry32), so failures can be repeated.
function seeded(seed: number) {
  return () => {
    seed = (seed + 0x6d2b79f5) | 0;
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/** One entry per artist: how many songs it has. */
function songs(counts: number[]): Shufflable[] {
  let id = 0;
  return counts.flatMap((n, a) => Array.from({ length: n }, (_, i) => ({ id: ++id, artist: { id: a + 1 }, album: { id: (a + 1) * 100 + (i % 3) } })));
}

const adjacent = (list: Shufflable[]) => list.filter((t, i) => i > 0 && t.artist.id === list[i - 1].artist.id).length;
const ids = (list: Shufflable[]) => list.map((t) => t.id).sort((a, b) => a - b);

test("every song exactly once", () => {
  for (let seed = 1; seed <= 200; seed++) {
    const random = seeded(seed);
    const list = songs(Array.from({ length: 1 + Math.floor(random() * 8) }, () => 1 + Math.floor(random() * 9)));
    assert.deepEqual(ids(shuffleTracks(list, { random })), ids(list));
  }
  assert.deepEqual(shuffleTracks([]), []);
});

test("no artist twice in a row when the numbers allow it", () => {
  for (let seed = 1; seed <= 2000; seed++) {
    const random = seeded(seed);
    const counts = Array.from({ length: 1 + Math.floor(random() * 6) }, () => 1 + Math.floor(random() * 7));
    const n = counts.reduce((a, b) => a + b, 0);
    if (Math.max(...counts) > Math.ceil(n / 2)) continue;
    const out = shuffleTracks(songs(counts), { random });
    assert.equal(adjacent(out), 0, `seed ${seed}: ${out.map((t) => t.artist.id)}`);
  }
  // Exactly half, rounded up.
  for (let seed = 1; seed <= 100; seed++) assert.equal(adjacent(shuffleTracks(songs([6, 2, 2, 1]), { random: seeded(seed) })), 0);
});

test("a dominating artist is broken up by the others", () => {
  for (let seed = 1; seed <= 200; seed++) {
    const out = shuffleTracks(songs([12, 1, 1, 1]), { random: seeded(seed) });
    const order = out.map((t) => (t.artist.id === 1 ? "a" : "b")).join("");
    // The others never waste each other; only at the very start or end do they part nothing.
    assert.ok(!order.includes("bb"), `seed ${seed}: ${order}`);
  }
});

test("a song listed twice doesn't follow itself", () => {
  const list = songs([8]);
  for (let seed = 1; seed <= 200; seed++) {
    const out = shuffleTracks([...list, ...list], { random: seeded(seed) });
    assert.equal(out.filter((t, i) => i > 0 && t.id === out[i - 1].id).length, 0, `seed ${seed}`);
    assert.deepEqual(ids(out), ids([...list, ...list]));
  }
});

test("lately heard songs come later", () => {
  const list = songs([1, 1, 1, 1, 1, 1, 1, 1, 4, 4]);
  const recent = new Map([1, 2, 9, 10, 13].map((id, i) => [id, 1000 + i]));
  let heard = 0;
  let rest = 0;
  for (let seed = 1; seed <= 500; seed++) {
    shuffleTracks(list, { recent, random: seeded(seed) }).forEach((t, i) => (recent.has(t.id) ? (heard += i) : (rest += i)));
  }
  // On average at least three places further back.
  assert.ok(heard / recent.size > rest / (list.length - recent.size) + 500 * 3, `${heard} ${rest}`);
});

test("doesn't start with the artist of the song before", () => {
  const list = songs([3, 3, 3]);
  for (let seed = 1; seed <= 200; seed++) assert.notEqual(shuffleTracks(list, { after: [list[0]], random: seeded(seed) })[0].artist.id, 1);
});

test("differs between runs", () => {
  const list = songs([4, 4, 4, 4]);
  assert.ok(new Set(Array.from({ length: 20 }, () => shuffleTracks(list).map((t) => t.id).join())).size > 15);
});

test("10,000 songs are quick", () => {
  for (const counts of [Array.from({ length: 500 }, () => 20), [9000, ...Array.from({ length: 1000 }, () => 1)], Array.from({ length: 10000 }, () => 1)]) {
    const list = songs(counts);
    shuffleTracks(list); // warm up
    const t = performance.now();
    shuffleTracks(list);
    const ms = performance.now() - t;
    assert.ok(ms < 100, `${ms} ms`);
  }
});

/** The closest two songs of each artist (by id) come to each other. */
function distances(list: Pick<Shufflable, "artist">[]) {
  const seen = new Map<number, number>();
  const min = new Map<number, number>();
  list.forEach((t, i) => {
    const a = t.artist.id;
    const j = seen.get(a);
    if (j !== undefined) min.set(a, Math.min(i - j, min.get(a) ?? Infinity));
    seen.set(a, i);
  });
  return min;
}

const closest = (list: Pick<Shufflable, "artist">[]) => Math.min(...distances(list).values());

test("20 artists with 5 songs each stay the full gap apart", () => {
  const list = songs(Array.from({ length: 20 }, () => 5));
  for (let seed = 1; seed <= 2000; seed++) assert.ok(closest(shuffleTracks(list, { random: seeded(seed) })) >= ARTIST_GAP, `seed ${seed}`);
});

test("few artists stay as far apart as they can", () => {
  const list = songs([5, 5, 5, 5, 5]);
  for (let seed = 1; seed <= 2000; seed++) assert.ok(closest(shuffleTracks(list, { random: seeded(seed) })) >= 4, `seed ${seed}`);
});

test("a dominating artist doesn't lower the others' gap", () => {
  const list = songs([20, ...Array.from({ length: 12 }, () => 2), ...Array.from({ length: 16 }, () => 1)]);
  for (let seed = 1; seed <= 2000; seed++) {
    const min = distances(shuffleTracks(list, { random: seeded(seed) }));
    assert.ok(min.get(1)! >= 2, `seed ${seed}: ${min.get(1)}`);
    for (const [artist, d] of min) if (artist !== 1) assert.ok(d >= ARTIST_GAP, `seed ${seed}: artist ${artist} at ${d}`);
  }
});

test("the songs before the list count for the gap", () => {
  const list = songs(Array.from({ length: 20 }, () => 2));
  // Seven songs of seven artists, the latest last.
  const before = [1, 2, 3, 4, 5, 6, 7].map((id) => ({ artist: { id } }));
  for (let seed = 1; seed <= 500; seed++) {
    const all = [...before, ...shuffleTracks(list, { after: before, random: seeded(seed) })];
    assert.ok(closest(all) >= ARTIST_GAP, `seed ${seed}: ${all.map((t) => t.artist.id)}`);
  }
});

test("spaceExtras only trades the extras' places", () => {
  const item = (artist: number, extra = false) => ({ artist: { id: artist }, extra });
  const list = [item(1), item(2, true), item(2), item(3), item(4, true)];
  const out = spaceExtras(list, (t) => t.extra, persons);
  assert.deepEqual(out, [list[0], list[4], list[2], list[3], list[1]]);
  // Artist 2 played just before: the other extra goes first.
  assert.equal(spaceExtras([item(2, true), item(4, true)], () => true, persons, [item(2)])[0].artist.id, 4);
});

/** A song of a joint credit: the credit's own artist id and its single artists. */
const joint = (id: number, credit: number, ...creditIds: number[]): Shufflable => ({ id, artist: { id: credit }, album: { id: 1000 + id }, creditIds });

/** The closest two songs of each person come to each other. */
function personDistances(list: Pick<Shufflable, "artist" | "creditIds">[]) {
  const seen = new Map<number, number>();
  const min = new Map<number, number>();
  list.forEach((t, i) => {
    for (const p of persons(t)) {
      const j = seen.get(p);
      if (j !== undefined) min.set(p, Math.min(i - j, min.get(p) ?? Infinity));
      seen.set(p, i);
    }
  });
  return min;
}

test("persons of a song", () => {
  assert.deepEqual(persons({ artist: { id: 4 } }), [4]);
  assert.deepEqual(persons({ artist: { id: 4 }, creditIds: [1, -2, 4] }), [4, 1, -2]);
});

test("joint credits keep their persons the gap apart", () => {
  // Artist 1 solo and on three joint credits, among many others.
  const list = [
    ...songs([3, ...Array.from({ length: 40 }, () => 2)]),
    joint(201, 101, 1, 2),
    joint(202, 102, 1, -3),
    joint(203, 103, 1, -4, -5),
  ];
  for (let seed = 1; seed <= 2000; seed++) {
    const out = shuffleTracks(list, { random: seeded(seed) });
    assert.deepEqual(ids(out), ids(list));
    const min = Math.min(...personDistances(out).values());
    assert.ok(min >= ARTIST_GAP, `seed ${seed}: ${min}`);
  }
});

test("a guest shared between artists keeps the gap", () => {
  // Person -1 is a guest of three artists who each have more songs of their own.
  const list = [...songs([6, 6, 6, ...Array.from({ length: 30 }, () => 2)]), joint(201, 101, 1, -1), joint(202, 102, 2, -1), joint(203, 103, 3, -1)];
  for (let seed = 1; seed <= 2000; seed++) {
    const out = shuffleTracks(list, { random: seeded(seed) });
    assert.deepEqual(ids(out), ids(list));
    const min = Math.min(...personDistances(out).values());
    assert.ok(min >= ARTIST_GAP, `seed ${seed}: ${min}`);
  }
});

test("a person on most of the list still leaves every song exactly once", () => {
  const list = [...songs([10, 1, 1]), ...Array.from({ length: 30 }, (_, i) => joint(201 + i, 101 + (i % 5), 1, 2 + (i % 3), -1))];
  for (let seed = 1; seed <= 500; seed++) assert.deepEqual(ids(shuffleTracks(list, { after: [list.at(-1)!], random: seeded(seed) })), ids(list));
});

test("joint credits before the list count for the gap", () => {
  const list = [...songs([2, 2, ...Array.from({ length: 20 }, () => 1)]), joint(201, 101, -1, -2)];
  // Artists 1 and 2 and both guests were just heard, on joint credits.
  const before = [joint(301, 110, 1, -1), joint(302, 111, 2, -2)];
  for (let seed = 1; seed <= 500; seed++) {
    const all = [...before, ...shuffleTracks(list, { after: before, random: seeded(seed) })];
    const min = Math.min(...personDistances(all).values());
    assert.ok(min >= ARTIST_GAP, `seed ${seed}: ${min}`);
  }
});

// Taken from the order before joint credits were known.
const GOLDEN = [13, 1, 12, 6, 3, 9, 11, 5, 8, 4, 10, 2, 7];

test("without creditIds the order is what it was", () => {
  const list = songs([5, 3, 2, 1, 1, 1]);
  const order = (l: Shufflable[]) => shuffleTracks(l, { after: [list[0]], random: seeded(7) }).map((t) => t.id);
  assert.deepEqual(order(list), GOLDEN);
  assert.deepEqual(order(list.map((t) => ({ ...t, creditIds: [] }))), GOLDEN);
});

test("10,000 songs with joint credits are quick", () => {
  const random = seeded(1);
  const list = Array.from({ length: 10000 }, (_, i) =>
    joint(i + 1, 1 + Math.floor(random() * 2000), 5000 + Math.floor(random() * 300), 6000 + Math.floor(random() * 300)),
  );
  shuffleTracks(list); // warm up
  const t = performance.now();
  shuffleTracks(list);
  const ms = performance.now() - t;
  assert.ok(ms < 500, `${ms} ms`);
});

test("spaceExtras keeps persons apart", () => {
  const item = (id: number, extra: boolean, artist: number, ...creditIds: number[]) => ({ artist: { id: artist }, creditIds, extra, id });
  const list = [item(1, false, 10, 1, 2), item(2, true, 1), item(3, false, 5), item(4, true, 6)];
  assert.deepEqual(spaceExtras(list, (t) => t.extra, persons).map((t) => t.id), [1, 4, 3, 2]);
  assert.equal(spaceExtras([item(1, true, 11, 7, 1), item(2, true, 4)], () => true, persons, [item(3, false, 12, 1, 8)])[0].id, 2);
});

test("spread lays extras evenly between songs", () => {
  assert.deepEqual(spread([1, 2, 3, 4], [10, 20]), [1, 2, 10, 3, 4, 20]);
  assert.deepEqual(spread([], [10, 20]), [10, 20]);
  assert.deepEqual(spread([1], []), [1]);
});

test("permutation leads back to the original order", () => {
  const original = ["a", "b", "a", "c"];
  const order = ["c", "a", "b", "a"];
  const p = permutation(original, order);
  assert.deepEqual(p.map((i) => order[i]), original);
  assert.equal(new Set(p).size, 4);
});
