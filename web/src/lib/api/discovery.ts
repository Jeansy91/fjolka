// Discovery: radio, mixes, themes, radar and the weekly list.

import { getLocale } from "../paraglide/runtime.js";
import { request, get, qs } from "./http";
import type { Artist, Album, Track } from "./library";
import type { AcqAlbum } from "./requests";

export interface DiscoveryStatus {
  online: boolean;
  /** True when a Last.fm API key is configured. */
  lastfm: boolean;
  running: boolean;
  startedAt?: string;
  finishedAt?: string;
  current?: string;
  processed: number;
  queued: number;
  failed: number;
  error?: string;
  counts: { artistsTotal: number; artistsChecked: number; artistEdges: number; trackEdges: number; popularTracks: number };
}

export interface DiscoverySettings {
  lastfm: boolean;
  online: boolean;
}

export type RadioKind = "track" | "artist";

/** Why a track is in a radio; which fields are set depends on `code`. */
export interface RadioReason {
  code:
    | "seed"
    | "similar_track"
    | "similar_artist"
    | "same_artist"
    | "co_listened"
    | "liked"
    | "often_played"
    | "new_to_you"
    | "deep_cut"
    | "fetched"
    | "genre"
    | "library";
  artistId?: number;
  artistName?: string;
  trackId?: number;
  trackTitle?: string;
  genre?: string;
}

export interface RadioBatch {
  seed: { kind: RadioKind; id: number; title?: string; name?: string; artistId: number; artistName: string };
  /** Play context to report with plays, e.g. "radio:artist:12". */
  context: string;
  items: { track: Track; reason: RadioReason }[];
}

export interface RadioStation {
  kind: "artist";
  artist: Artist;
  reason: { code: "top_artist" | "liked_song" | "new_for_you"; playCount?: number; trackTitle?: string; artistId?: number; artistName?: string };
}

export interface RadioStations {
  top: RadioStation[];
  liked: RadioStation[];
  likedMore: boolean;
  fresh: RadioStation[];
}

export interface Mix {
  id: number;
  kind: "daily" | "discovery";
  position: number;
  artists: { id: number; name: string }[];
  genre: string | null;
  /** Up to four albums for the 2x2 cover collage. */
  albums: { id: number; hasCover: boolean; coverRev: number }[];
  trackCount: number;
  durationMs: number;
  /** Accent colour of the card, 0..5 for daily mixes, 6 for the discovery mix. */
  palette: number;
  rangeUsed: number;
}

export interface MixDetail extends Mix {
  tracks: { track: Track; reason: RadioReason }[];
}

/** A theme playlist: "custom" ones the person named, "genre" ones are made for them ("For you"). */
export interface Theme {
  id: number;
  kind: "custom" | "genre";
  name: string;
  /** Name of the icon it shows (lib/themeIcons.ts). Answers stored before there were icons have none. */
  icon?: string;
  /** The fitting icon the server picks. */
  iconAuto?: string;
  /** The person chose `icon` themselves. */
  iconChosen?: boolean;
  query: string;
  /** Genres it matched, readable, max about 6. */
  terms: string[];
  albums: Mix["albums"];
  trackCount: number;
  durationMs: number;
  /** Accent colour 0..5. */
  palette: number;
  rangeUsed: number;
  refreshedAt: string;
}

export interface ThemeDetail extends Theme {
  tracks: { track: Track; reason: RadioReason }[];
}

export interface ThemePreview {
  query: string;
  name: string;
  /** The fitting icon. */
  icon?: string;
  themeKey: string | null;
  terms: { label: string; tracks: number }[];
  trackCount: number;
  artistCount: number;
}

export interface ThemeSuggestion {
  key: string;
  name: string;
  icon?: string;
}

export interface FreshAlbum {
  album: Album;
  /** Why it fits; null for random albums. */
  reason: RadioReason | null;
}

export interface RediscoveredAlbum {
  album: Album;
  plays: number;
  lastPlayedAt: string | null;
  likedSongs: number;
}

export interface RadarItem extends AcqAlbum {
  reason: "listen" | "library" | "monitored";
  upcoming: boolean;
}

export interface WeeklyItem extends AcqAlbum {
  /** The artist of the library it is similar to. */
  via: string;
}

export interface WeeklyList {
  items: WeeklyItem[];
  week: string;
  /** This week's list is still being made. */
  pending: boolean;
}

export default {
  discoveryStatus: () => get<DiscoveryStatus>("/api/discovery/status"),
  startDiscovery: () => request<void>("POST", "/api/discovery/sync"),
  discoverySettings: () => get<DiscoverySettings>("/api/settings/discovery"),
  /** Stores the Last.fm API key; an empty string removes it. */
  setLastfmKey: (lastfmKey: string) => request<DiscoverySettings>("PUT", "/api/settings/discovery", { lastfmKey }),
  radio: (seed: { kind: RadioKind; id: number }, o: { range: number; exclude?: number[]; limit?: number; after?: number }, signal?: AbortSignal) =>
    get<RadioBatch>(
      `/api/radio${qs({ seed: `${seed.kind}:${seed.id}`, range: o.range, exclude: o.exclude?.join(","), limit: o.limit, after: o.after })}`,
      signal,
    ),
  radioStations: (signal?: AbortSignal) => get<RadioStations>("/api/radio/stations", signal),
  radioLikedStations: (offset: number, limit: number, signal?: AbortSignal) =>
    get<{ items: RadioStation[]; more: boolean }>(`/api/radio/stations/liked${qs({ offset, limit })}`, signal),
  mixes: (signal?: AbortSignal) => get<{ items: Mix[] }>("/api/mixes", signal).then((r) => r.items),
  mix: (id: number, signal?: AbortSignal) => get<MixDetail>(`/api/mixes/${id}`, signal),
  themes: (signal?: AbortSignal) =>
    get<{ forYou: Theme[]; mine: Theme[]; suggestions: ThemeSuggestion[] }>(`/api/themes${qs({ lang: getLocale() })}`, signal),
  themePreview: (q: string, signal?: AbortSignal) =>
    get<ThemePreview>(`/api/themes/preview${qs({ q, lang: getLocale() })}`, signal),
  createTheme: (query: string, name?: string, icon?: string) =>
    request<ThemeDetail>("POST", `/api/themes${qs({ lang: getLocale() })}`, { query, name, icon }),
  theme: (id: number, signal?: AbortSignal) => get<ThemeDetail>(`/api/themes/${id}${qs({ lang: getLocale() })}`, signal),
  refreshTheme: (id: number) => request<ThemeDetail>("POST", `/api/themes/${id}/refresh${qs({ lang: getLocale() })}`),
  /** An empty `icon` goes back to the fitting one. */
  updateTheme: (id: number, changes: { name?: string; icon?: string }) =>
    request<Theme>("PATCH", `/api/themes/${id}${qs({ lang: getLocale() })}`, changes),
  deleteTheme: (id: number) => request<void>("DELETE", `/api/themes/${id}`),
  keepTheme: (id: number) => request<Theme>("POST", `/api/themes/${id}/keep${qs({ lang: getLocale() })}`),
  themeToPlaylist: (id: number, name?: string) =>
    request<{ playlistId: number }>("POST", `/api/themes/${id}/playlist${qs({ lang: getLocale() })}`, { name }),
  freshAlbums: (limit: number, signal?: AbortSignal) =>
    get<{ items: FreshAlbum[] }>(`/api/discover/fresh${qs({ limit })}`, signal).then((r) => r.items),
  rediscoverAlbums: (limit: number, signal?: AbortSignal) =>
    get<{ items: RediscoveredAlbum[] }>(`/api/discover/rediscover${qs({ limit })}`, signal).then((r) => r.items),
  radar: (signal?: AbortSignal) => get<{ items: RadarItem[]; online: boolean }>("/api/discover/radar", signal),
  weekly: (signal?: AbortSignal) => get<WeeklyList>("/api/discover/weekly", signal),
};
