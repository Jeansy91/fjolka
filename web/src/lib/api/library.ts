// The music library: artists, albums, tracks, search, likes and plays.

import { request, get, qs, type Page } from "./http";

export interface Ref {
  id: number;
  name: string;
}

export interface Artist {
  id: number;
  name: string;
  albumCount: number;
  coverAlbumId: number | null;
  /** Revision of that album's cover; part of the cover URL. */
  coverRev: number;
  /** MusicBrainz artist ID, from the tags or matched online. */
  mbid: string | null;
  /** True when there is a photo of the artist; `imageRev` is part of its URL. */
  hasImage: boolean;
  imageRev: number;
}

/** A text in the languages with a biography; a missing one is null. */
export interface Localized {
  de: string | null;
  en: string | null;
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
  /** Changes whenever the cover image changes; keeps caches from showing an old one. */
  coverRev: number;
  /** True when the cover is a retouched image (logo removed); the original can be restored. */
  coverRetouched: boolean;
  /** MusicBrainz release ID and release group ID. */
  mbid: string | null;
  releaseGroupMbid: string | null;
  /** True when every track is lossless. */
  lossless: boolean;
}

export interface Track {
  id: number;
  title: string;
  artist: Ref;
  /** The single artists of a joint credit (negative: no page in the library); left out for ordinary artists. */
  creditIds?: number[];
  album: Ref;
  discNo: number | null;
  trackNo: number | null;
  durationMs: number;
  format: string;
  bitrate: number | null;
  hasCover: boolean;
  coverRev: number;
  liked: boolean;
  /** Rated down: left out of mixes and radios. Never together with `liked`. */
  disliked: boolean;
  /** True when the file is stored in a lossless format. */
  lossless: boolean;
}

export interface LyricsLine {
  start: number;
  text: string;
}

export interface Lyrics {
  source: "" | "file" | "tags" | "lrclib";
  lines?: LyricsLine[];
  text?: string;
  instrumental?: boolean;
}

export interface HistoryItem {
  track: Track;
  startedAt: string;
  skipped: boolean;
  /** What the play was started from, e.g. "playlist:3"; "" when unknown. */
  context: string;
}

export interface PlayReport {
  trackId: number;
  startedAt: string;
  playedMs: number;
  durationMs: number;
  skipped: boolean;
  context: string;
}

export interface ArtistDetail extends Artist {
  /** Names the artist had before, e.g. "Eskimo Callboy" for Electric Callboy. */
  formerNames: string[];
  /** The name today; only set when the library just has albums under an old name. */
  currentName: string | null;
  /** Other spellings in the library that belong to this artist. */
  otherNames: string[];
  /** Wikipedia summary and the articles it is from (attribution). */
  bio: Localized;
  wikipediaUrl: Localized;
  /** Biography from the artist.nfo in the artist folder; shown instead of Wikipedia. */
  nfoBio: string | null;
  website: string | null;
  /** Where the photo is from and the page that credits it. */
  imageSource: "fanart" | "wikipedia" | "local" | null;
  imageCreditUrl: string | null;
  albums: Album[];
  trackCount: number;
  durationMs: number;
  firstYear: number | null;
  lastYear: number | null;
  genres: string[];
  topTracks: Track[];
  topScope: "you" | "everyone";
  appearsOn: Album[];
  /** Artists that sound alike, those in the library first. */
  similar: SimilarArtist[];
}

export type SimilaritySource = "listenbrainz" | "lastfm" | "local";

/** An artist that sounds like another one; `id` and the picture fields are only set when it is in the library. */
export interface SimilarArtist {
  id?: number;
  name: string;
  mbid?: string;
  inLibrary: boolean;
  coverAlbumId?: number;
  coverRev: number;
  hasImage: boolean;
  imageRev: number;
  sources: SimilaritySource[];
}

export interface AlbumDetail extends Album {
  tracks: Track[];
  moreByArtist: Album[];
}

export interface SearchResult {
  artists: Artist[];
  albums: Album[];
  tracks: Track[];
  /** The number of matches of the one kind asked for with `type`. */
  total?: number;
}

export interface LikesSummary {
  total: number;
  /** Liked songs that are in none of your playlists. */
  withoutPlaylist: number;
}

export interface Stats {
  artists: number;
  albums: number;
  tracks: number;
  durationMs: number;
  sizeBytes: number;
}

export type AlbumSort = "title" | "recent";

export default {
  stats: (signal?: AbortSignal) => get<Stats>("/api/stats", signal),
  artists: (cursor?: string, limit = 60, signal?: AbortSignal) =>
    get<Page<Artist>>(`/api/artists${qs({ cursor, limit })}`, signal),
  artist: (id: number, signal?: AbortSignal) => get<ArtistDetail>(`/api/artists/${id}`, signal),
  artistTracks: (id: number) => get<{ items: Track[] }>(`/api/artists/${id}/tracks`).then((r) => r.items),
  albums: (sort: AlbumSort, cursor?: string, limit = 60, signal?: AbortSignal) =>
    get<Page<Album>>(`/api/albums${qs({ sort, cursor, limit })}`, signal),
  randomAlbums: (limit: number, signal?: AbortSignal) =>
    get<{ items: Album[] }>(`/api/albums/random${qs({ limit })}`, signal).then((r) => r.items),
  album: (id: number, signal?: AbortSignal) => get<AlbumDetail>(`/api/albums/${id}`, signal),
  search: (q: string, limit = 10, signal?: AbortSignal) =>
    get<SearchResult>(`/api/search${qs({ q, limit })}`, signal),
  /** One kind of the search ("artists", "albums", "tracks"), `offset` matches skipped. */
  searchPage: (q: string, type: "artists" | "albums" | "tracks", limit: number, offset: number, signal?: AbortSignal) =>
    get<SearchResult>(`/api/search${qs({ q, type, limit, offset: offset || undefined })}`, signal),
  /** `unlisted` keeps the songs that are in none of your playlists. */
  likes: (cursor?: string, limit = 100, signal?: AbortSignal, unlisted = false) =>
    get<Page<Track>>(`/api/likes${qs({ cursor, limit, playlist: unlisted ? "none" : undefined })}`, signal),
  likesSummary: (signal?: AbortSignal) => get<LikesSummary>("/api/likes/summary", signal),
  setLike: (trackId: number, liked: boolean) => request<void>(liked ? "PUT" : "DELETE", `/api/likes/${trackId}`),
  dislikes: (cursor?: string, limit = 100, signal?: AbortSignal) =>
    get<Page<Track>>(`/api/dislikes${qs({ cursor, limit })}`, signal),
  setDislike: (trackId: number, disliked: boolean) => request<void>(disliked ? "PUT" : "DELETE", `/api/dislikes/${trackId}`),
  history: (cursor?: string, limit = 60, signal?: AbortSignal) =>
    get<Page<HistoryItem>>(`/api/plays${qs({ cursor, limit })}`, signal),
  recentlyPlayedAlbums: (limit: number, signal?: AbortSignal) =>
    get<{ items: Album[] }>(`/api/plays/albums${qs({ limit })}`, signal).then((r) => r.items),
  recordPlay: (p: PlayReport) => request<void>("POST", "/api/plays", p),
  /** The songs of these IDs (at most 5000); unknown ones are left out. */
  lookupTracks: (ids: number[]) => request<{ items: Track[] }>("POST", "/api/tracks/lookup", { ids }).then((r) => r.items),
  lyrics: (trackId: number) => get<Lyrics>(`/api/tracks/${trackId}/lyrics`),
};
