// Playlists taken over from other services.

import { request, get, qs } from "./http";

/** A service playlists can be taken over from. */
export interface ImportProvider {
  id: string;
  name: string;
  example: string;
  /** The CSV upload. */
  file: boolean;
  /** The service can list the person's own favorites and playlists: through a connected account, a profile link or an uploaded export. */
  library: "" | "account" | "profile" | "archive";
  /** Playlists can be searched at the service; "account": the person has to connect their account first. */
  search: "ready" | "account" | "";
}

/** A playlist found at a service. */
export interface ExternalPlaylist {
  provider: string;
  providerName: string;
  ref: string;
  name: string;
  /** "" when unknown. */
  owner: string;
  imageUrl: string;
  url: string;
  /** 0 when unknown. */
  trackCount: number;
  /** Above 0 when this person has taken it over already. */
  playlistId: number;
}

/** One list in a person's library at a service. */
export interface LibrarySource {
  /** What `importPlaylist` takes as `ref`. */
  ref: string;
  kind: "favorites" | "playlist" | "library";
  name: string;
  imageUrl: string;
  url: string;
  trackCount: number;
  /** The service gives the whole list out. */
  importable: boolean;
  /** From an uploaded export: importing again adds the new songs. */
  updatable: boolean;
  imported: boolean;
  importId: number;
  /** 0 when the import only likes songs. */
  playlistId: number;
}

export interface Library {
  provider: string;
  mode: "account" | "profile" | "archive";
  connected: boolean;
  account: string;
  imageUrl: string;
  sources: LibrarySource[];
  skipped: string[];
  skippedCount: number;
  truncated: boolean;
  uploadedAt: string | null;
}

export interface ImportPreview {
  provider: string;
  providerName: string;
  name: string;
  description: string;
  imageUrl: string;
  url: string;
  trackCount: number;
  /** The service shows only the first part of a long playlist. */
  truncated: boolean;
}

export type ImportTrackStatus = "pending" | "matched" | "missing" | "queued" | "not_found" | "removed";

/** A playlist taken over from another service and what became of its songs. */
export interface PlaylistImport {
  id: number;
  /** 0 when the import only likes songs. */
  playlistId: number;
  likeSongs: boolean;
  favorites: boolean;
  /** Songs liked so far. */
  liked: number;
  /** The source can be read again. */
  refreshable: boolean;
  ref: string;
  provider: string;
  providerName: string;
  sourceUrl: string;
  sourceName: string;
  imageUrl: string;
  sync: boolean;
  fetchMissing: boolean;
  truncated: boolean;
  createdAt: string;
  lastSyncedAt: string | null;
  lastError: string;
  total: number;
  counts: { resolving: number; pending: number; matched: number; missing: number; queued: number; notFound: number; removed: number };
  /** Songs are still being looked up or synced. */
  working: boolean;
  /** This person may have missing albums loaded; whether that happens is `fetchMissing`. */
  canFetch: boolean;
  queuedAlbums: number;
  missingAlbums: number;
}

export interface ImportTrack {
  position: number;
  title: string;
  artists: string[];
  album: string;
  isrc: string;
  durationMs: number;
  explicit: boolean;
  status: ImportTrackStatus;
  songId: number | null;
  inserted: boolean;
  releaseGroup?: { mbid: string; title: string; artist: string; type: string } | null;
}

export type ImportGapState = "matching" | "missing" | "requested" | "wanted" | "searching" | "downloading" | "importing" | "failed" | "not_found";

/** A song of the source list that is not in the playlist (yet), with where it will go. */
export interface ImportGap {
  position: number;
  title: string;
  artists: string[];
  album: string;
  durationMs: number;
  explicit: boolean;
  status: ImportTrackStatus;
  state: ImportGapState;
  /** 0 to 1; only while downloading. */
  progress?: number;
  releaseGroup?: { mbid: string; title: string; artist: string; type: string } | null;
  /** Library song of the nearest earlier / later source row that is in the playlist; the gap sits right after / before it. */
  afterSong: number | null;
  beforeSong: number | null;
}

export type GapGroupStatus = "none" | "library" | "wanted" | "requested";

/** A song of the library that may be the source song (manual search at a gap). */
export interface GapLibrarySong {
  songId: number;
  title: string;
  artist: string;
  album: string;
  albumId: number;
  durationMs: number;
  hasCover: boolean;
  coverRev: number;
}

/** An album (release group) a MusicBrainz recording appears on. */
export interface GapGroup {
  mbid: string;
  title: string;
  artist: string;
  primaryType: string;
  secondaryTypes: string[];
  year: number | null;
  explicit: boolean;
  clean: boolean;
  status: GapGroupStatus;
  albumId: number | null;
  /** The row is assigned to this album now. */
  current: boolean;
}

export interface GapRecording {
  mbid: string;
  title: string;
  artist: string;
  lengthMs: number;
  groups: GapGroup[];
}

export interface GapCandidates {
  query: string;
  current: { mbid: string; title: string; artist: string; type: string; year: number | null; status: GapGroupStatus } | null;
  library: GapLibrarySong[];
  musicbrainz: GapRecording[];
}

export default {
  importProviders: (signal?: AbortSignal) =>
    get<{ items: ImportProvider[]; canFetch: boolean; online: boolean }>("/api/playlist-import/providers", signal),
  /** Errors: ApiError code `provider_unreachable`, `rate_limited`, `account_required` or `offline`. */
  searchExternalPlaylists: (provider: string, q: string, signal?: AbortSignal) =>
    get<{ items: ExternalPlaylist[] }>(`/api/playlist-import/search/${provider}${qs({ q })}`, signal).then((r) => r.items),
  importPreview: (url: string, signal?: AbortSignal) => request<ImportPreview>("POST", "/api/playlist-import/preview", { url }, signal),
  /** Takes a playlist over from a link, from a service and reference (`spotify`, a playlist id or `me:liked`), or from a CSV file when `file` is set. */
  importLibrary: (provider: string, signal?: AbortSignal) => get<Library>(`/api/playlist-import/library/${provider}`, signal),
  /** Remembers the public profile of the person at a service (Deezer) by its link and lists it. */
  setImportProfile: (provider: string, link: string) => request<Library>("PUT", `/api/playlist-import/library/${provider}`, { link }),
  forgetImportLibrary: (provider: string) => request<void>("DELETE", `/api/playlist-import/library/${provider}`),
  /** Uploads an export (YouTube Music: Google Takeout ZIP or CSV files). */
  uploadLibrary: (provider: string, file: File) => {
    const form = new FormData();
    form.set("file", file);
    return request<Library>("POST", `/api/playlist-import/library/${provider}/upload`, form);
  },
  importList: (signal?: AbortSignal) => get<{ items: PlaylistImport[] }>("/api/playlist-import", signal).then((r) => r.items),
  importPlaylist: (o: {
    url?: string;
    provider?: string;
    ref?: string;
    file?: File;
    name?: string;
    sync?: boolean;
    fetchMissing?: boolean;
    likeSongs?: boolean;
    alsoPlaylist?: boolean;
    favorites?: boolean;
  }) => {
    if (!o.file) return request<{ import: PlaylistImport; playlistId: number }>("POST", "/api/playlist-import", o);
    const form = new FormData();
    form.set("file", o.file);
    form.set("name", o.name ?? "");
    form.set("sync", String(!!o.sync));
    form.set("fetchMissing", String(o.fetchMissing ?? true));
    return request<{ import: PlaylistImport; playlistId: number }>("POST", "/api/playlist-import", form);
  },
  playlistImport: (id: number, o: { status?: string; limit?: number; offset?: number } = {}, signal?: AbortSignal) =>
    get<{ import: PlaylistImport; tracks: { items: ImportTrack[]; total: number } }>(`/api/playlist-import/${id}${qs(o)}`, signal),
  updateImport: (id: number, changes: { sync?: boolean; fetchMissing?: boolean }) =>
    request<PlaylistImport>("PATCH", `/api/playlist-import/${id}`, changes),
  playlistImportGaps: (id: number, signal?: AbortSignal) =>
    get<{ items: ImportGap[]; total: number }>(`/api/playlist-import/gaps/${id}`, signal),
  /** Manual search at a gap. Errors: ApiError code `offline`, `musicbrainz_busy` or `lookup_failed`. */
  gapCandidates: (id: number, position: number, q: string, signal?: AbortSignal) =>
    get<GapCandidates>(`/api/playlist-import/gaps/${id}/${position}/candidates${qs({ q: q || undefined })}`, signal),
  /** Assigns a gap to a song of the library, or to a recording and one of its albums. */
  chooseGap: (id: number, position: number, choice: { songId: number } | { recordingMbid: string; releaseGroupMbid: string }) =>
    request<void>("PUT", `/api/playlist-import/gaps/${id}/${position}`, choice),
  syncImport: (id: number) => request<PlaylistImport>("POST", `/api/playlist-import/${id}/sync`),
  /** Looks for the songs that are not there once more (202). */
  searchImportAgain: (id: number) => request<PlaylistImport>("POST", `/api/playlist-import/${id}/search`),
  /** Forgets the source; the playlist stays. */
  forgetImport: (id: number) => request<void>("DELETE", `/api/playlist-import/${id}`),
};
