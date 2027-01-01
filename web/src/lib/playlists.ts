// Playlists with suggestions: how often a suggestion appears and how the
// suggestions are laid out between the songs.
import { api, type ImportGap, type Playlist, type RadioReason, type Suggestion, type Track } from "./api";
import { player } from "./player.svelte";
import { session } from "./session.svelte";
import { permutation, persons, shuffleTracks, spaceExtras } from "./shuffle";

/** One suggestion after this many playlist songs, by the person's setting (0 off, 1 few, 2 some, 3 many). */
const EVERY = [0, 5, 3, 2] as const;
/** The server returns at most this many suggestions. */
export const MAX_SUGGESTIONS = 100;

export function blendEvery(level: number): number {
  return EVERY[Math.min(Math.max(Math.round(level), 0), 3)];
}

/** How many suggestions a playlist of `songs` songs shows: one per `every` songs, the last one after the final songs. */
export function suggestionCount(songs: number, every: number): number {
  if (!every || songs <= 0) return 0;
  return Math.min(Math.ceil(songs / every), MAX_SUGGESTIONS);
}

/** A suggestion placed after `after` songs of the playlist. */
export interface Placed {
  suggestion: Suggestion;
  after: number;
}

/** Puts suggestions in order at their slots: after every `every` songs. */
export function place(suggestions: Suggestion[], songs: number, every: number): Placed[] {
  return suggestions.slice(0, suggestionCount(songs, every)).map((suggestion, i) => ({ suggestion, after: Math.min((i + 1) * every, songs) }));
}

/** An entry of the blended list: a song of the playlist, a suggestion, or a gap (a song of the import source that is not here yet; not playable). */
export type Entry =
  | { kind: "song"; track: Track; index: number }
  | { kind: "suggestion"; track: Track; reason: RadioReason; after: number }
  | { kind: "gap"; gap: ImportGap };

/** An entry that can be played. */
export type Playable = Exclude<Entry, { kind: "gap" }>;

/** The songs with the placed suggestions between them. Suggestions at the same spot keep their order. */
export function interleave(songs: Track[], placed: Placed[]): Entry[] {
  const sorted = [...placed].sort((a, b) => a.after - b.after);
  const out: Entry[] = [];
  let next = 0;
  for (let i = 0; i <= songs.length; i++) {
    while (next < sorted.length && sorted[next].after <= i) {
      const p = sorted[next++];
      out.push({ kind: "suggestion", track: p.suggestion.track, reason: p.suggestion.reason, after: p.after });
    }
    if (i < songs.length) out.push({ kind: "song", track: songs[i], index: i });
  }
  return out;
}

/**
 * Puts the gaps of an import among the entries: each right after the song it follows in the source (or right
 * before the one it precedes, or at the end). Gaps at the same spot keep the order of the source. The search for
 * a song starts at the previous gap's spot, so a song that is in the playlist twice is found in order.
 */
export function insertGaps(entries: Entry[], gaps: ImportGap[]): Entry[] {
  if (gaps.length === 0) return entries;
  const at = new Map<number, number[]>();
  entries.forEach((e, i) => {
    if (e.kind !== "song") return;
    const list = at.get(e.track.id);
    if (list) list.push(i);
    else at.set(e.track.id, [i]);
  });
  const find = (song: number | null, from: number): number => {
    const list = song === null ? undefined : at.get(song);
    if (!list) return -1;
    return list.find((i) => i >= from) ?? list[0];
  };
  const slots: { slot: number; gap: ImportGap }[] = [];
  let prev = 0;
  for (const gap of [...gaps].sort((a, b) => a.position - b.position)) {
    let slot: number;
    const after = find(gap.afterSong, Math.max(prev - 1, 0));
    if (after >= 0) slot = after + 1;
    else {
      const before = find(gap.beforeSong, prev);
      slot = before >= 0 ? before : entries.length;
    }
    slots.push({ slot, gap });
    prev = slot;
  }
  slots.sort((a, b) => a.slot - b.slot); // stable: the source order stays within a spot
  const out: Entry[] = [];
  let next = 0;
  for (let i = 0; i <= entries.length; i++) {
    while (next < slots.length && slots[next].slot <= i) out.push({ kind: "gap", gap: slots[next++].gap });
    if (i < entries.length) out.push(entries[i]);
  }
  return out;
}

/** Plays entries as the queue of a playlist; suggestions are marked in the queue, gaps are skipped. */
export function playEntries(entries: Entry[], start: number, playlistId: number, original?: number[]) {
  const playable = entries.filter((e): e is Playable => e.kind !== "gap");
  // The index among the playable entries: gaps before the start don't count.
  const at = entries.slice(0, start).filter((e) => e.kind !== "gap").length;
  player.playTracks(
    playable.map((e) => e.track),
    at,
    `playlist:${playlistId}`,
    playable.map((e) => (e.kind === "suggestion" ? e.reason : undefined)),
    { original },
  );
}

/**
 * Plays a playlist from the start: its songs (in random order if asked) with the
 * suggestions between them. Shuffled, the player keeps the playlist's own order
 * so shuffle can be switched off again.
 */
export function playBlended(songs: Track[], suggestions: Suggestion[], every: number, shuffle: boolean, playlistId: number) {
  const placed = place(suggestions, songs.length, every);
  const own = interleave(songs, placed);
  if (!shuffle) return playEntries(own, 0, playlistId);
  const track = (e: Entry) => (e as Playable).track;
  const blended = interleave(shuffleTracks(songs, { recent: player.recent }), placed);
  // Any suggestion may take any suggestion's place, so artists stay apart.
  const mixed = spaceExtras(blended, (e) => e.kind === "suggestion", (e) => persons(track(e))).map((e, i) => {
    const there = blended[i];
    return e.kind === "suggestion" && there.kind === "suggestion" ? { ...e, after: there.after } : e;
  });
  playEntries(mixed, 0, playlistId, permutation(own.map(track), mixed.map(track)));
}

/** Whether suggestions are wanted for a playlist: the person's setting and the playlist's switch. */
export function blendEnabled(playlist: Pick<Playlist, "blend">): boolean {
  return playlist.blend && blendEvery(session.user?.playlistBlend ?? 0) > 0;
}

/** Loads a playlist and plays it, with suggestions if they are on. Used where only the card is at hand. */
export async function playPlaylist(playlist: Playlist, shuffle: boolean) {
  const detail = await api.playlist(playlist.id);
  if (detail.tracks.length === 0) return;
  const every = blendEnabled(detail) ? blendEvery(session.user?.playlistBlend ?? 0) : 0;
  let suggestions: Suggestion[] = [];
  if (every) {
    try {
      suggestions = await api.playlistSuggestions(detail.id, suggestionCount(detail.tracks.length, every), []);
    } catch {
      /* the songs play without them */
    }
  }
  playBlended(detail.tracks, suggestions, every, shuffle, detail.id);
}
