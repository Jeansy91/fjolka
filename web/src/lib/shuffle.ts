// Shuffle that feels random to a listener: a plain random order often plays
// one artist again soon, so artists (and within them albums) are spread
// evenly over the list, an artist's songs are kept ARTIST_GAP places apart
// where the list allows it, and songs heard lately come later. Pure, no imports.

/** Songs of one artist are at least this many places apart where possible. */
export const ARTIST_GAP = 8;

export interface Shufflable {
  id: number;
  artist: { id: number };
  album: { id: number };
}

export interface ShuffleOptions {
  /** Track id -> when it was last heard (ms). */
  recent?: ReadonlyMap<number, number>;
  /** The songs that play before the list, oldest first: they count for the artists' distance. */
  after?: readonly Pick<Shufflable, "artist">[];
  random?: () => number;
}

interface Placed<T> {
  item: T;
  pos: number;
}

/** A new order of the songs; every entry of the input appears exactly once. */
export function shuffleTracks<T extends Shufflable>(tracks: readonly T[], options: ShuffleOptions = {}): T[] {
  const random = options.random ?? Math.random;
  const rank = recency(tracks, options.recent);

  const groups: Placed<T>[][] = [];
  for (const songs of groupBy(tracks, (t) => t.artist.id)) {
    const n = songs.length;
    if (n === 1) {
      const r = rank.get(songs[0].id);
      // A lately heard song goes to the back half, the latest ones furthest.
      const pos = r === undefined ? random() : 0.5 + 0.25 * (r + random());
      groups.push([{ item: songs[0], pos }]);
      continue;
    }
    // The artist's own order: albums spread, lately heard songs towards the end.
    const byAlbum = spreadOut(
      groupBy(songs, (t) => t.album.id).map((album) => sortByKey(album, (t) => random() + (rank.get(t.id) ?? 0))),
      random,
    );
    const own = sortByKey(
      byAlbum.map((item, i) => ({ item, at: (i + random()) / n })),
      (e) => e.at + (rank.get(e.item.id) ?? 0),
    ).map((e) => e.item);
    groups.push(place(own, random));
  }
  return partRepeats(separate(groups, options.after?.slice(1 - ARTIST_GAP).map((t) => t.artist.id) ?? []));
}

// A song that is in the list twice (same track id) shouldn't follow itself:
// swap the second one with another song of the artist, which keeps the artists'
// pattern.
function partRepeats<T extends Shufflable>(list: T[]): T[] {
  const fits = (i: number, t: T) => list[i - 1]?.id !== t.id && list[i + 1]?.id !== t.id;
  for (let i = 1; i < list.length; i++) {
    const repeat = list[i];
    if (repeat.id !== list[i - 1].id) continue;
    for (let step = 1; step < list.length; step++) {
      const j = (i + step) % list.length;
      const other = list[j];
      if (other.artist.id !== repeat.artist.id || other.id === repeat.id || !fits(i, other) || !fits(j, repeat)) continue;
      list[i] = other;
      list[j] = repeat;
      break;
    }
  }
  return list;
}

/**
 * Lays `extras` evenly between `songs`, e.g. suggestions between the songs of
 * a playlist; the last one comes after the last song.
 */
export function spread<T>(songs: readonly T[], extras: readonly T[]): T[] {
  const out: T[] = [];
  let next = 0;
  for (let i = 0; i < extras.length; i++) {
    const upTo = Math.round(((i + 1) * songs.length) / extras.length);
    while (next < upTo) out.push(songs[next++]);
    out.push(extras[i]);
  }
  while (next < songs.length) out.push(songs[next++]);
  return out;
}

/**
 * Changes which extra stands in which of the extras' places of `list`, so that
 * an artist doesn't come again within ARTIST_GAP places; the songs and the
 * places of the extras stay. Where nothing fits, the farthest one is taken.
 * `before` are the songs that play before the list, oldest first.
 */
export function spaceExtras<T>(
  list: readonly T[],
  isExtra: (item: T) => boolean,
  artistOf: (item: T) => number,
  before: readonly Pick<Shufflable, "artist">[] = [],
): T[] {
  const history = before.slice(1 - ARTIST_GAP).map((t) => t.artist.id);
  // The artists by place; the extras' places are empty until they are filled.
  const artists: (number | undefined)[] = [...history, ...list.map((t) => (isExtra(t) ? undefined : artistOf(t)))];
  const pool = list.filter(isExtra);
  return list.map((item, i) => {
    if (!isExtra(item)) return item;
    const at = history.length + i;
    const near = new Map<number, number>();
    for (let d = ARTIST_GAP - 1; d > 0; d--) {
      for (const artist of [artists[at - d], artists[at + d]]) if (artist !== undefined) near.set(artist, d);
    }
    let best = 0;
    let distance = 0;
    for (let j = 0; j < pool.length && distance < ARTIST_GAP; j++) {
      const d = near.get(artistOf(pool[j])) ?? ARTIST_GAP;
      if (d > distance) [best, distance] = [j, d];
    }
    const [extra] = pool.splice(best, 1);
    artists[at] = artistOf(extra);
    return extra;
  });
}

/** For each item of `original`, its index in `order` (the same items in another order). */
export function permutation<T>(original: readonly T[], order: readonly T[]): number[] {
  const at = new Map<T, number[]>();
  for (let i = order.length - 1; i >= 0; i--) {
    const list = at.get(order[i]);
    if (list) list.push(i);
    else at.set(order[i], [i]);
  }
  return original.map((item) => at.get(item)!.pop()!);
}

// 0..1 by how lately a song of the list was heard (1 = the latest).
function recency(tracks: readonly Shufflable[], recent?: ReadonlyMap<number, number>): Map<number, number> {
  const rank = new Map<number, number>();
  if (!recent?.size) return rank;
  const heard = [...new Set(tracks.map((t) => t.id))].filter((id) => recent.has(id));
  heard.sort((a, b) => recent.get(a)! - recent.get(b)!);
  heard.forEach((id, i) => rank.set(id, (i + 1) / heard.length));
  return rank;
}

function groupBy<T>(list: readonly T[], key: (item: T) => number): T[][] {
  const groups = new Map<number, T[]>();
  for (const item of list) {
    const group = groups.get(key(item));
    if (group) group.push(item);
    else groups.set(key(item), [item]);
  }
  return [...groups.values()];
}

function sortByKey<T>(list: readonly T[], key: (item: T) => number): T[] {
  return list
    .map((item) => ({ item, k: key(item) }))
    .sort((a, b) => a.k - b.k)
    .map((e) => e.item);
}

// The n songs of a group get positions (i + offset + jitter) / n in 0..1.
function place<T>(songs: readonly T[], random: () => number): Placed<T>[] {
  const offset = random() * 0.8;
  return songs.map((item, i) => ({ item, pos: (i + offset + random() * 0.2) / songs.length }));
}

function spreadOut<T>(groups: T[][], random: () => number): T[] {
  return groups
    .flatMap((g) => place(g, random))
    .sort((a, b) => a.pos - b.pos)
    .map((p) => p.item);
}

// Merges the artists' songs by position, keeping each artist's songs its gap
// apart wherever the numbers allow it: ARTIST_GAP places, less for an artist
// with too many songs for that (which leaves the others' gaps alone). An artist
// whose songs only just fit into what is left goes as soon as it may, and one
// with half of what is left (rounded up) has to go now.
function separate<T extends Shufflable>(groups: Placed<T>[][], before: number[]): T[] {
  const artistOf = groups.map((g) => g[0].item.artist.id);
  const next = groups.map(() => 0);
  const left = groups.map((g) => g.length);
  // Artists by the number of songs they have left.
  const byCount: Set<number>[] = [];
  left.forEach((c, a) => (byCount[c] ??= new Set()).add(a));
  let max = byCount.length - 1;
  let total = left.reduce((sum, c) => sum + c, 0);

  const gap = left.map((c) => Math.max(2, Math.min(ARTIST_GAP, Math.floor(total / c))));
  // Where the artist played last; the songs before the list have negative places.
  const last = artistOf.map((id) => {
    const i = before.lastIndexOf(id);
    return i < 0 ? -Infinity : i - before.length;
  });
  // The places an artist's remaining songs take up at its gap. Once that is all
  // that is left (or more) it is urgent; only a few artists can be at a time.
  const need = (a: number) => (left[a] - 1) * gap[a] + 1;
  const urgent = new Set<number>();
  const due: number[][] = [];
  const schedule = (a: number) => {
    if (!left[a]) return;
    if (need(a) >= total) urgent.add(a);
    else (due[need(a)] ??= []).push(a);
  };
  left.forEach((_, a) => schedule(a));

  // A heap of the artists by the position of their next song. Entries of songs already taken are dropped when met.
  const heap: { a: number; i: number; pos: number }[] = [];
  const push = (a: number) => {
    const i = next[a];
    if (i >= groups[a].length) return;
    const e = { a, i, pos: groups[a][i].pos };
    let c = heap.length;
    heap.push(e);
    while (c > 0) {
      const p = (c - 1) >> 1;
      if (heap[p].pos <= e.pos) break;
      heap[c] = heap[p];
      c = p;
    }
    heap[c] = e;
  };
  const pop = (): number | undefined => {
    while (heap.length) {
      const top = heap[0];
      const last = heap.pop()!;
      if (heap.length) {
        let p = 0;
        for (;;) {
          let c = 2 * p + 1;
          if (c >= heap.length) break;
          if (c + 1 < heap.length && heap[c + 1].pos < heap[c].pos) c++;
          if (heap[c].pos >= last.pos) break;
          heap[p] = heap[c];
          p = c;
        }
        heap[p] = last;
      }
      if (top.i === next[top.a]) return top.a;
    }
    return undefined;
  };
  groups.forEach((_, a) => push(a));

  const out: T[] = [];
  let prev = before.at(-1);
  while (total > 0) {
    while (!byCount[max]?.size) max--;
    for (const a of due[total] ?? []) if (need(a) === total) urgent.add(a);
    const big: number = byCount[max].values().next().value!;
    const at = out.length;
    const allowed = (a: number) => at - last[a] >= gap[a];
    // With more songs of one artist than the others can separate, it may follow itself.
    const dominated = 2 * max > total + 1;
    let pick: number | undefined;
    // ... but no other song is wasted next to another one.
    if (2 * max > total && artistOf[big] !== prev && (!dominated || at > 0)) {
      pick = big;
    } else {
      const pos = (a: number) => groups[a][next[a]].pos;
      for (const a of urgent) {
        if (!allowed(a)) continue;
        if (pick === undefined || need(a) > need(pick) || (need(a) === need(pick) && pos(a) < pos(pick))) pick = a;
      }
      if (pick === undefined) {
        // The next by position among those far enough back.
        const blocked: number[] = [];
        for (let a = pop(); a !== undefined; a = pop()) {
          if (allowed(a) || (dominated && at > 0 && a === big)) {
            pick = a;
            break;
          }
          blocked.push(a);
        }
        // None: the one closest to its gap, not the same again if that can be helped.
        if (pick === undefined) {
          const short = (a: number) => (artistOf[a] === prev ? ARTIST_GAP : 0) + gap[a] - (at - last[a]);
          pick = blocked.reduce((best, a) => (short(a) < short(best) || (short(a) === short(best) && need(a) > need(best)) ? a : best));
        }
        for (const a of blocked) if (a !== pick) push(a);
      }
    }
    const a: number = pick;
    out.push(groups[a][next[a]].item);
    prev = artistOf[a];
    last[a] = at;
    byCount[left[a]].delete(a);
    urgent.delete(a);
    next[a]++;
    left[a]--;
    total--;
    if (left[a] > 0) (byCount[left[a]] ??= new Set()).add(a);
    schedule(a);
    // Offer the artist's next song; an older entry of a forced pick is stale now.
    push(a);
  }
  return out;
}
