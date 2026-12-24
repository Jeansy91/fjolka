// Playlists and the suggestions for them.

import { request, get, qs } from "./http";
import type { RadioReason } from "./discovery";
import type { Track } from "./library";
import type { PlaylistImport } from "./playlistImport";

/** A playlist without its songs. */
export interface Playlist {
  id: number;
  name: string;
  comment: string;
  public: boolean;
  /** The switch for suggestions in this playlist. */
  blend: boolean;
  owner: string;
  own: boolean;
  songCount: number;
  durationMs: number;
  /** Up to four albums for the cover collage. */
  albums: { id: number; hasCover: boolean; coverRev: number }[];
  createdAt: string;
  updatedAt: string;
  /** Set for the owner of a playlist taken over from another service. */
  import?: PlaylistImport;
}

export interface PlaylistDetail extends Playlist {
  tracks: Track[];
}

/** A song that fits a playlist but isn't in it. */
export interface Suggestion {
  track: Track;
  reason: RadioReason;
}

/** A song that is already in the playlist, possibly from another album. */
export interface PlaylistDuplicate {
  /** The id that was asked to be added. */
  trackId: number;
  /** The entry of the playlist it matches. */
  existing: Track;
}

/** An entry of a playlist: its place (0-based, as read) and song. */
export interface PlaylistEntry {
  position: number;
  trackId: number;
}

/** A song that the playlist has more than once, also from other albums. */
export interface DuplicateGroup {
  /** The position suggested to keep. */
  keep: number;
  entries: { position: number; track: Track }[];
}

export default {
  playlists: (signal?: AbortSignal) => get<{ items: Playlist[] }>("/api/playlists", signal).then((r) => r.items),
  /** Public playlists of the other people on this server. */
  sharedPlaylists: (signal?: AbortSignal) => get<{ items: Playlist[] }>("/api/playlists/shared", signal).then((r) => r.items),
  /** Own playlists first, then public ones of others whose name matches. */
  searchPlaylists: (q: string, limit: number, signal?: AbortSignal) =>
    get<{ items: Playlist[]; total: number }>(`/api/playlists/search${qs({ q, limit })}`, signal),
  playlist: (id: number, signal?: AbortSignal) => get<PlaylistDetail>(`/api/playlists/${id}`, signal),
  createPlaylist: (name: string, trackIds?: number[]) => request<Playlist>("POST", "/api/playlists", { name, trackIds }),
  updatePlaylist: (id: number, changes: { name?: string; comment?: string; public?: boolean; blend?: boolean }) =>
    request<Playlist>("PATCH", `/api/playlists/${id}`, changes),
  deletePlaylist: (id: number) => request<void>("DELETE", `/api/playlists/${id}`),
  /**
   * Adds songs at the end, or in front of the song at `position` (0-based). With `checkDuplicates`
   * nothing is added if one is already there; the error then has the code `duplicates`.
   */
  addToPlaylist: (id: number, trackIds: number[], position?: number, checkDuplicates?: boolean) =>
    request<Playlist>("POST", `/api/playlists/${id}/tracks`, { trackIds, position, checkDuplicates }),
  /** Removes the entry at `position`; `trackId` guards against a list that changed meanwhile. */
  removeFromPlaylist: (id: number, position: number, trackId: number) =>
    request<void>("DELETE", `/api/playlists/${id}/tracks/${position}${qs({ trackId })}`),
  playlistDuplicates: (id: number, signal?: AbortSignal) =>
    get<{ items: DuplicateGroup[] }>(`/api/playlists/${id}/duplicates`, signal).then((r) => r.items),
  /** Removes all the entries or none; 409 if the list changed meanwhile. */
  removeEntries: (id: number, entries: PlaylistEntry[]) => request<Playlist>("POST", `/api/playlists/${id}/tracks/remove`, { entries }),
  playlistSuggestions: (id: number, count: number, exclude: number[], signal?: AbortSignal) =>
    get<{ items: Suggestion[] }>(`/api/playlists/${id}/suggestions${qs({ count, exclude: exclude.join(",") || undefined })}`, signal).then(
      (r) => r.items,
    ),
};
