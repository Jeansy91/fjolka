// The server's answer when songs to be added are already in a playlist.
import { ApiError } from "./api/http";
import type { PlaylistDuplicate } from "./api/playlists";

/** The songs that are already there, or null if the request failed for another reason. */
export function duplicatesOf(e: unknown): PlaylistDuplicate[] | null {
  if (!(e instanceof ApiError) || e.code !== "duplicates") return null;
  const list = e.data?.duplicates;
  return Array.isArray(list) && list.length ? (list as PlaylistDuplicate[]) : null;
}
