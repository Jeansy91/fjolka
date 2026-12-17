// Playlists with suggestions: how often a suggestion appears and how the
// suggestions are laid out between the songs.
import { api, type Playlist, type RadioReason, type Suggestion, type Track } from "./api";
import { player } from "./player.svelte";
import { session } from "./session.svelte";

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

/** An entry of the blended list: a song of the playlist or a suggestion. */
export type Entry = { kind: "song"; track: Track; index: number } | { kind: "suggestion"; track: Track; reason: RadioReason; after: number };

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

/** A random order of the songs (Fisher-Yates). */
export function shuffled<T>(list: T[]): T[] {
  const t = [...list];
  for (let i = t.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [t[i], t[j]] = [t[j], t[i]];
  }
  return t;
}

/** Plays entries as the queue of a playlist; suggestions are marked in the queue. */
export function playEntries(entries: Entry[], start: number, playlistId: number) {
  player.playTracks(
    entries.map((e) => e.track),
    start,
    `playlist:${playlistId}`,
    entries.map((e) => (e.kind === "suggestion" ? e.reason : undefined)),
  );
}

/** The queue of a playlist: its songs (in random order if asked) with the suggestions between them. */
export function blendedEntries(songs: Track[], suggestions: Suggestion[], every: number, shuffle: boolean): Entry[] {
  const order = shuffle ? shuffled(songs) : songs;
  return interleave(order, place(suggestions, order.length, every));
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
  playEntries(blendedEntries(detail.tracks, suggestions, every, shuffle), 0, detail.id);
}
