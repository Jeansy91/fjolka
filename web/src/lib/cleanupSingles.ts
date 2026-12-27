// Singles and EPs of the library cleanup, as the page shows them.

import type { CleanupAutoKind, CleanupCategory, CleanupSingleSong } from "./api/cleanup.ts";

/** In the order of the categories. */
export const autoKinds: CleanupAutoKind[] = ["singles", "eps"];

/** The category as one that can remove by itself, or null. */
export const autoKind = (c: CleanupCategory): CleanupAutoKind | null => autoKinds.find((k) => k === c) ?? null;

/** The album all songs of a single or EP are on, or null when they are spread over several. */
export function commonAlbum(songs: CleanupSingleSong[]): { album: string; albumId: number } | null {
  const [first] = songs;
  if (!first || songs.some((s) => s.albumId !== first.albumId || s.album !== first.album)) return null;
  return { album: first.album, albumId: first.albumId };
}
