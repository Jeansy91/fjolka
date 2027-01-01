// The queue and its order: which songs are in it, which one is current, what
// was played, what was put in with "play next", and the order to go back to
// while shuffled. It knows nothing about audio, the network or storage.
import type { RadioReason, Track } from "../api";
import type { ProgressState, QueueState } from "../playbackState";
import { persons, shuffleTracks, spaceExtras, spread } from "../shuffle";

/** What a stored state says about the queue besides its songs; positions are indices. */
export type StoredOrder = Pick<QueueState, "reasons" | "suggestions" | "shuffled" | "original" | "next"> & Pick<ProgressState, "played">;

export class PlayQueue {
  tracks = $state<Track[]>([]);
  /** Stable ids for queue entries, parallel to `tracks`; the same song can be queued twice. */
  keys = $state<number[]>([]);
  private nextKey = 1;
  index = $state(-1);

  /** The queue is in random order and can be put back (see toggleShuffle). */
  shuffled = $state(false);
  // While shuffled: the queue keys in their original order.
  private order: number[] = [];
  // Queue keys in the order they were played, and those put in with "play next".
  private played: number[] = [];
  private upNextKeys = new Set<number>();

  // Why each radio song is in the queue, by queue key.
  private reasons = $state<Record<number, RadioReason>>({});
  // Songs of a playlist queue that are suggestions and not part of the playlist, by queue key.
  private suggested = $state<Record<number, RadioReason>>({});

  get current(): Track | undefined {
    return this.tracks[this.index];
  }

  /** Why a queued song is in the radio. */
  reasonAt(index: number): RadioReason | undefined {
    return this.reasons[this.keys[index]];
  }

  /** Why a queued song is a suggestion between the songs of a playlist; undefined for all other songs. */
  suggestionAt(index: number): RadioReason | undefined {
    return this.suggested[this.keys[index]];
  }

  /** Replace the queue. The current song is chosen afterwards with `select`. */
  start(tracks: Track[]) {
    // A copy: the queue is edited in place and must not change the caller's list.
    this.tracks = [...tracks];
    this.keys = tracks.map(() => this.nextKey++);
    this.reasons = {};
    this.suggested = {};
    this.resetOrder();
  }

  /** Marks entries (parallel to the queue) that are suggestions in a playlist. */
  markSuggestions(suggestions: (RadioReason | undefined)[]) {
    this.keys.forEach((k, i) => suggestions[i] && (this.suggested[k] = suggestions[i]));
  }

  /** Says why the songs (parallel to the queue) are in the radio. */
  setReasons(reasons: RadioReason[]) {
    this.keys.forEach((k, i) => (this.reasons[k] = reasons[i]));
  }

  /** While shuffled, the queue keys in the order to go back to; null otherwise. */
  get original(): number[] | null {
    return this.shuffled ? [...this.order] : null;
  }

  /** Take over another owner's shuffle: `original` is all keys in its order, null when not shuffled. */
  followOrder(original: number[] | null) {
    this.shuffled = original !== null;
    this.order = original ? [...original] : [];
  }

  /** The queue is shuffled: `original` are its indices in the order to go back to. */
  setOriginal(original: number[]) {
    this.shuffled = true;
    this.order = original.map((i) => this.keys[i]);
  }

  /** Forget the old order and marks, before another owner's queue is adopted. */
  resetMarks() {
    this.reasons = {};
    this.suggested = {};
    this.resetOrder();
  }

  private resetOrder() {
    this.shuffled = false;
    this.order = [];
    this.played = [];
    this.upNextKeys.clear();
  }

  /** Make a queue entry the current song. */
  select(index: number): Track {
    const key = this.keys[index];
    this.index = index;
    this.played = this.played.filter((k) => k !== key);
    this.played.push(key);
    return this.tracks[index];
  }

  /** Insert songs right after the current one. */
  insertNext(tracks: Track[]) {
    const at = this.index + 1;
    const keys = tracks.map(() => this.nextKey++);
    if (this.shuffled) this.order.splice(this.order.indexOf(this.keys[this.index]) + 1, 0, ...keys);
    for (const k of keys) this.upNextKeys.add(k);
    this.tracks.splice(at, 0, ...tracks);
    this.keys.splice(at, 0, ...keys);
  }

  /** Append songs to the end. */
  append(tracks: Track[]) {
    const keys = tracks.map(() => this.nextKey++);
    if (this.shuffled) this.order.push(...keys);
    this.tracks.push(...tracks);
    this.keys.push(...keys);
  }

  /** Append a radio's next songs; a radio has no original order. */
  appendRadio(items: { track: Track; reason: RadioReason }[]) {
    const tracks = items.map((i) => i.track);
    const keys = tracks.map(() => this.nextKey++);
    this.tracks.push(...tracks);
    this.keys.push(...keys);
    keys.forEach((k, i) => (this.reasons[k] = items[i].reason));
  }

  /** Remove an upcoming song. False if there is none at `index`. */
  remove(index: number): boolean {
    if (index <= this.index || index >= this.tracks.length) return false;
    this.tracks.splice(index, 1);
    this.forget(this.keys.splice(index, 1));
    return true;
  }

  /**
   * Take out every entry whose song `gone` names, the current one included.
   * If that was one of them, `index` is then where the next remaining song is
   * (the length of the queue if none follows) and has to be chosen with `select`.
   */
  removeWhere(gone: (track: Track) => boolean): { removed: boolean; current: boolean } {
    const out = this.tracks.map(gone);
    if (!out.includes(true)) return { removed: false, current: false };
    const current = !!out[this.index];
    const index = this.index < 0 ? this.index : out.slice(0, this.index).filter((o) => !o).length;
    const keys = this.keys.filter((_, i) => out[i]);
    this.tracks = this.tracks.filter((_, i) => !out[i]);
    this.keys = this.keys.filter((_, i) => !out[i]);
    this.forget(keys);
    this.index = index;
    return { removed: true, current };
  }

  /** Drop everything after the current song. */
  clearUpcoming() {
    this.tracks.splice(this.index + 1);
    this.forget(this.keys.splice(this.index + 1));
  }

  private forget(keys: number[]) {
    const gone = new Set(keys);
    this.order = this.order.filter((k) => !gone.has(k));
    this.played = this.played.filter((k) => !gone.has(k));
    for (const k of keys) this.upNextKeys.delete(k);
  }

  /** Move an upcoming song to another upcoming position. False if that isn't one. */
  move(from: number, to: number): boolean {
    const n = this.tracks.length;
    if (from <= this.index || to <= this.index || from >= n || to >= n || from === to) return false;
    const [t] = this.tracks.splice(from, 1);
    const [k] = this.keys.splice(from, 1);
    this.tracks.splice(to, 0, t);
    this.keys.splice(to, 0, k);
    return true;
  }

  /**
   * Switch random order on or off; the current song stays current. `recent`
   * says what was heard lately (track id -> when).
   */
  toggleShuffle(recent: ReadonlyMap<number, number>) {
    const key = this.keys[this.index];
    const byKey = new Map(this.keys.map((k, i) => [k, this.tracks[i]]));
    let keys: number[];
    if (this.shuffled) {
      keys = this.order.filter((k) => byKey.has(k));
      this.order = [];
    } else {
      this.order = [...this.keys];
      // What was heard stays before the current song, "play next" right after it, everything else is mixed.
      const before = this.played.filter((k) => k !== key && byKey.has(k));
      const taken = new Set([...before, key]);
      const next = this.keys.filter((k) => !taken.has(k) && this.upNextKeys.has(k));
      for (const k of next) taken.add(k);
      const rest = this.keys
        .filter((k) => !taken.has(k))
        .map((k) => {
          const t = byKey.get(k)!;
          return { key: k, id: t.id, artist: t.artist, creditIds: t.creditIds, album: t.album };
        });
      // The artists just heard or coming keep their distance from the mix.
      const head = [...before, key, ...next];
      const ahead = head.map((k) => byKey.get(k)!);
      const mix = (list: typeof rest) => shuffleTracks(list, { recent, after: ahead });
      // Suggestions stay spread between the songs.
      const blended = spread(mix(rest.filter((t) => !this.suggested[t.key])), mix(rest.filter((t) => this.suggested[t.key])));
      const spaced = spaceExtras(blended, (t) => !!this.suggested[t.key], persons, ahead);
      keys = [...head, ...spaced.map((t) => t.key)];
    }
    this.tracks = keys.map((k) => byKey.get(k)!);
    this.keys = keys;
    this.index = keys.indexOf(key);
    this.shuffled = !this.shuffled;
  }

  /**
   * Take over another owner's queue (the server's session) with its keys.
   * The current song is chosen afterwards with `select`. Returns the keys as
   * a plain array that later edits leave alone.
   */
  adopt(tracks: Track[], theirs?: number[]): number[] {
    const keys = tracks.map((_, i) => theirs?.[i] ?? this.nextKey++);
    this.nextKey = keys.reduce((next, k) => Math.max(next, k + 1), this.nextKey);
    this.tracks = tracks;
    this.keys = keys;
    const there = new Set(keys);
    this.order = this.order.filter((k) => there.has(k));
    this.played = this.played.filter((k) => there.has(k));
    // An incomplete original order can't be gone back to.
    if (this.shuffled && this.order.length !== keys.length) {
      this.shuffled = false;
      this.order = [];
    }
    return keys;
  }

  /**
   * Bring back a stored queue. `tracks` are the songs that still exist, `at`
   * gives the new index of a stored one.
   */
  restore(tracks: Track[], stored: StoredOrder, at: (index: number) => number | undefined) {
    this.tracks = tracks;
    this.keys = tracks.map(() => this.nextKey++);
    this.resetOrder();
    this.apply(stored, at);
  }

  /** Lays a stored order and marks over the queue as it is. */
  apply(stored: StoredOrder, at: (index: number) => number | undefined = (i) => i) {
    const keysOf = (indices: number[]) => indices.flatMap((i) => (at(i) === undefined ? [] : this.keys[at(i)!]));
    const byKey = (by: Record<number, RadioReason>) => {
      const out: Record<number, RadioReason> = {};
      for (const [i, reason] of Object.entries(by)) if (at(Number(i)) !== undefined) out[this.keys[at(Number(i))!]] = reason;
      return out;
    };
    this.reasons = byKey(stored.reasons);
    this.suggested = byKey(stored.suggestions);
    this.shuffled = stored.shuffled;
    this.order = keysOf(stored.original);
    this.played = keysOf(stored.played);
    this.upNextKeys = new Set(keysOf(stored.next));
  }

  /** The queue as it is stored; `playedIndices` belongs to the progress. */
  serialise(): Pick<QueueState, "trackIds" | "reasons" | "suggestions" | "shuffled" | "original" | "next"> {
    const indices = this.indicesOf();
    const byIndex = (by: Record<number, RadioReason>) => {
      const out: Record<number, RadioReason> = {};
      this.keys.forEach((k, i) => by[k] && (out[i] = by[k]));
      return out;
    };
    return {
      trackIds: this.tracks.map((t) => t.id),
      reasons: byIndex(this.reasons),
      suggestions: byIndex(this.suggested),
      shuffled: this.shuffled,
      original: indices(this.order),
      next: indices(this.upNextKeys),
    };
  }

  playedIndices(): number[] {
    return this.indicesOf()(this.played);
  }

  private indicesOf() {
    const index = new Map(this.keys.map((k, i) => [k, i]));
    return (keys: Iterable<number>): number[] => [...keys].flatMap((k) => index.get(k) ?? []);
  }

  /** Empty the queue. */
  clear() {
    this.tracks = [];
    this.keys = [];
    this.suggested = {};
    this.resetOrder();
    this.index = -1;
  }
}
