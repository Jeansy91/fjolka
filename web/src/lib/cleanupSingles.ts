// Singles of the library cleanup, as the page shows them.

import type { CleanupSingleSong } from "./api/cleanup.ts";

/** The album all songs of a single are on, or null when they are spread over several. */
export function commonAlbum(songs: CleanupSingleSong[]): { album: string; albumId: number } | null {
  const [first] = songs;
  if (!first || songs.some((s) => s.albumId !== first.albumId || s.album !== first.album)) return null;
  return { album: first.album, albumId: first.albumId };
}
