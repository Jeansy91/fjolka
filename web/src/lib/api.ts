// Typed client for the Fjolka JSON API.

export interface Ref {
  id: number;
  name: string;
}

export interface Artist {
  id: number;
  name: string;
  albumCount: number;
  coverAlbumId: number | null;
}

export interface Album {
  id: number;
  title: string;
  artist: Ref;
  year: number | null;
  genre: string | null;
  trackCount: number;
  durationMs: number;
  hasCover: boolean;
}

export interface Track {
  id: number;
  title: string;
  artist: Ref;
  album: Ref;
  discNo: number | null;
  trackNo: number | null;
  durationMs: number;
  format: string;
  bitrate: number | null;
  hasCover: boolean;
}

export interface Page<T> {
  items: T[];
  next?: string;
}

export interface ArtistDetail extends Artist {
  albums: Album[];
}

export interface AlbumDetail extends Album {
  tracks: Track[];
}

export interface SearchResult {
  artists: Artist[];
  albums: Album[];
  tracks: Track[];
}

export interface Stats {
  artists: number;
  albums: number;
  tracks: number;
  durationMs: number;
  sizeBytes: number;
}

export interface ScanStatus {
  running: boolean;
  seen: number;
  added: number;
  updated: number;
  removed: number;
  failed: number;
  error?: string;
  finishedAt?: string;
}

export class ApiError extends Error {
  constructor(public status: number, message: string) {
    super(message);
  }
}

async function get<T>(path: string, signal?: AbortSignal): Promise<T> {
  const res = await fetch(path, { signal, headers: { Accept: "application/json" } });
  if (!res.ok) throw new ApiError(res.status, `${res.status} ${path}`);
  return res.json() as Promise<T>;
}

function qs(params: Record<string, string | number | undefined>): string {
  const p = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) if (v !== undefined && v !== "") p.set(k, String(v));
  const s = p.toString();
  return s ? `?${s}` : "";
}

export type AlbumSort = "title" | "recent";

export const api = {
  stats: (signal?: AbortSignal) => get<Stats>("/api/stats", signal),
  artists: (cursor?: string, limit = 60, signal?: AbortSignal) =>
    get<Page<Artist>>(`/api/artists${qs({ cursor, limit })}`, signal),
  artist: (id: number, signal?: AbortSignal) => get<ArtistDetail>(`/api/artists/${id}`, signal),
  albums: (sort: AlbumSort, cursor?: string, limit = 60, signal?: AbortSignal) =>
    get<Page<Album>>(`/api/albums${qs({ sort, cursor, limit })}`, signal),
  randomAlbums: (limit: number, signal?: AbortSignal) =>
    get<{ items: Album[] }>(`/api/albums/random${qs({ limit })}`, signal).then((r) => r.items),
  album: (id: number, signal?: AbortSignal) => get<AlbumDetail>(`/api/albums/${id}`, signal),
  search: (q: string, limit = 10, signal?: AbortSignal) =>
    get<SearchResult>(`/api/search${qs({ q, limit })}`, signal),
  scanStatus: () => get<ScanStatus>("/api/scan"),
  startScan: () => fetch("/api/scan", { method: "POST" }),
};

export const coverUrl = (albumId: number) => `/api/albums/${albumId}/cover`;
export const streamUrl = (trackId: number) => `/api/tracks/${trackId}/stream`;
