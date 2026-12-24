// Songs a playlist has more than once: the server's answer when they are added again, and finding and
// removing those already there.
import { ApiError } from "./api/http";
import type { DuplicateGroup, PlaylistDuplicate, PlaylistEntry } from "./api/playlists";
import type { Placed } from "./playlists";

/** The songs that are already there, or null if the request failed for another reason. */
export function duplicatesOf(e: unknown): PlaylistDuplicate[] | null {
  if (!(e instanceof ApiError) || e.code !== "duplicates") return null;
  const list = e.data?.duplicates;
  return Array.isArray(list) && list.length ? (list as PlaylistDuplicate[]) : null;
}

/** The positions ticked for removal at first: everything but the entry to keep. */
export function initialSelection(groups: DuplicateGroup[]): number[] {
  return groups.flatMap((g) => g.entries.filter((e) => e.position !== g.keep).map((e) => e.position));
}

/** The ticked entries of all groups, in playlist order. */
export function selectedEntries(groups: DuplicateGroup[], selected: ReadonlySet<number>): PlaylistEntry[] {
  return groups
    .flatMap((g) => g.entries)
    .filter((e) => selected.has(e.position))
    .map((e) => ({ position: e.position, trackId: e.track.id }))
    .sort((a, b) => a.position - b.position);
}

/** Every entry is ticked, so the song leaves the playlist. */
export function removesSong(group: DuplicateGroup, selected: ReadonlySet<number>): boolean {
  return group.entries.every((e) => selected.has(e.position));
}

/** Suggestions stay between the same songs after the entries at `positions` are gone. */
export function placedAfterRemoval(placed: Placed[], positions: number[]): Placed[] {
  return placed.map((p) => ({ ...p, after: p.after - positions.filter((i) => i < p.after).length }));
}
