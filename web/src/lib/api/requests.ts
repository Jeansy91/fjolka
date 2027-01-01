// Requests and acquisition: search, wishes, monitored artists, wanted albums, releases.

import { request, get, qs, type PagedList } from "./http";
import type { WantedDownload } from "./downloads";

/** The numbers behind the badges and tabs of the wishes page. */
export interface AcqCounts {
  /** Requests waiting for a decision (admins). */
  pending: number;
  /** Downloads whose import waits for an admin (admins). */
  blocked: number;
  wanted: number;
  downloads: number;
  /** Downloads that are still on their way. */
  active: number;
  monitored: number;
  releases: number;
  arrivals: number;
  /** Wanted albums that failed (admins). */
  failed: number;
}

/** `loading` and `searching` are of wanted albums, `past` (the last 7 days) of downloads. */
export type ListFilter = "" | "active" | "failed" | "done" | "loading" | "searching" | "past";

/** What a MusicBrainz release group means for the library. */
export type AcqStatus = "none" | "library" | "wanted" | "requested";

export interface AcqAlbum {
  mbid: string;
  title: string;
  artist: string;
  artistMbid: string | null;
  /** The library artist with `artistMbid`, when there is one. */
  artistLibraryId?: number | null;
  primaryType: string;
  secondaryTypes: string[];
  firstReleaseDate: string;
  year: number | null;
  status: AcqStatus;
  /** The library album, when `status` is `library`. */
  library?: { id: number; hasCover: boolean; coverRev: number };
  /** Only in Deezer answers, where `mbid` is empty unless the album is known locally. */
  deezerId?: string;
  coverUrl?: string;
}

export interface AcqArtistHit {
  mbid: string;
  name: string;
  disambiguation: string;
  type: string;
  /** Set when the artist has albums in the library. */
  libraryId: number | null;
  monitored: boolean;
  /** A request to monitor the artist waits for approval. */
  requested: boolean;
  /** Only in Deezer answers, where `mbid` is empty unless the artist is known locally. */
  deezerId?: string;
  imageUrl?: string;
}

/** A recording found at MusicBrainz. */
export interface AcqSongHit {
  mbid: string;
  title: string;
  artist: string;
  artistMbid: string | null;
  lengthMs: number;
  score: number;
  /** The album the song is best known from; null when MusicBrainz lists no release. */
  album: AcqAlbum | null;
  /** Set when a track of the library is this recording. */
  libraryTrackId: number | null;
  /** Only in Deezer answers, where `mbid` is empty. */
  deezerId?: string;
}

export interface AcqSearch {
  artists: AcqArtistHit[];
  albums: AcqAlbum[];
  /** Only filled when the search asked for songs. */
  songs: AcqSongHit[];
}

export interface AcqArtist {
  mbid: string;
  name: string;
  disambiguation: string;
  type: string;
  libraryId: number | null;
  monitored: boolean;
  monitorNew: boolean;
  /** The older albums are wanted too. */
  monitorPast: boolean;
  requested: boolean;
}

export interface AcqGroups {
  albums: AcqAlbum[];
  eps: AcqAlbum[];
  singles: AcqAlbum[];
  others: AcqAlbum[];
}

export interface Discography {
  artist: AcqArtist;
  groups: AcqGroups;
  fetchedAt: string;
  /** The data is older than a week because MusicBrainz didn't answer. */
  stale: boolean;
  online: boolean;
  /** Release groups left out because they are in the library (missing-albums view only). */
  owned: number;
}

export type MissingAlbums = ({ available: true } & Discography) | { available: false; reason: "no_mbid" };

export type RequestStatus = "pending" | "approved" | "rejected" | "cancelled";

export interface Person {
  id: number;
  name: string;
}

export interface AcqRequest {
  id: number;
  kind: "album" | "artist";
  releaseGroupMbid: string | null;
  artistMbid: string | null;
  title: string;
  artist: string;
  /** An artist request that includes the older albums. */
  past: boolean;
  status: RequestStatus;
  user: Person;
  decidedBy: Person | null;
  decidedAt: string | null;
  note: string;
  createdAt: string;
}

export interface RequestsInfo {
  /** False when MusicBrainz lookups are switched off on the server. */
  online: boolean;
  approval: "always" | "never";
  /** Requests per member and week; 0 = unlimited. */
  weeklyQuota: number;
  used: number;
  /** Requests left this week; -1 = unlimited. */
  remaining: number;
  resetsAt: string | null;
  /** Requests waiting for approval; only counted for admins. */
  pending: number;
  /** Prowlarr and a download client are set up, so wanted albums are searched and downloaded. */
  downloadsConfigured: boolean;
  /** No request limits and downloads set up: new music can be loaded for the mixes (see User.discoveryFetch). */
  autoFetch: boolean;
}

export interface RequestSettings {
  approval: "always" | "never";
  weeklyQuota: number;
}

/** A person's own request rules; null = the server default applies. */
export interface RequestOverride {
  approval: "always" | "never" | null;
  /** 0 = unlimited. */
  weeklyQuota: number | null;
}

export interface MonitoredArtist {
  mbid: string;
  name: string;
  monitorNew: boolean;
  monitorPast: boolean;
  /** The older albums are not on the wanted list yet. */
  pastPending: boolean;
  libraryId: number | null;
  addedBy: Person | null;
  addedAt: string;
  lastCheckedAt: string | null;
}

export interface WantedAlbum {
  mbid: string;
  title: string;
  artist: string;
  artistMbid: string | null;
  primaryType: string;
  year: number | null;
  status: "wanted" | "searching" | "downloading" | "imported" | "failed";
  /** Why an album waits or failed; see `WantedDetail`. */
  detail: WantedDetail;
  /** Fruitless searches so far. */
  attempts: number;
  nextSearchAt: string | null;
  /** Chosen quality profile; null = the default one. */
  profileId: number | null;
  requestedBy: Person | null;
  addedAt: string;
  /** request, new_release, catalog (older albums of a monitored artist), discovery (loaded for the person's mixes), playlist, upgrade or upgrade_manual. */
  source: "request" | "new_release" | "catalog" | "discovery" | "playlist" | "upgrade" | "upgrade_manual";
  /** True while a better copy of an album in the library is searched. */
  upgrade: boolean;
  download: WantedDownload | null;
}

export type WantedDetail =
  | ""
  | "no_results"
  | "only_rejected"
  | "only_incomplete"
  | "search_error"
  | "send_failed"
  | "not_configured"
  | "download_failed"
  | "trying_next"
  | "upgrade_none"
  | "cancelled"
  | "waits_for_album";

/** New or upcoming release of a monitored artist. */
export interface ReleaseEvent extends AcqAlbum {
  detectedAt: string;
  upcoming: boolean;
  autoWanted: boolean;
}

export interface Arrival {
  mbid: string;
  title: string;
  artist: string;
  importedAt: string;
  primaryType: string;
  library: { id: number; hasCover: boolean; coverRev: number };
  /** request, new_release, catalog (older albums of a monitored artist), discovery (loaded for the person's mixes) or playlist. */
  source: "request" | "new_release" | "catalog" | "discovery" | "playlist";
}

export interface ReleaseSettings {
  checkHours: number;
  autoEps: boolean;
  /** EPs whose songs are all on albums are not loaded automatically. */
  skipCoveredEps: boolean;
  upgradeLibrary: boolean;
  /** How many wished albums are searched at the same time (1 to 10). */
  parallelSearches: number;
}

/** An EP that was not loaded because its songs are all on albums. */
export interface SkippedEp {
  mbid: string;
  title: string;
  artist: string;
  /** `id` is 0 when the album is no longer in the library. */
  albums: { id: number; title: string }[];
  skippedAt: string;
}

export interface UpgradeState {
  format: string;
  formatLabel: string;
  cutoff: string;
  possible: boolean;
  /** The album is a clean edition and an explicit one is preferred. */
  clean: boolean;
  searching: boolean;
}

export default {
  requestsInfo: (signal?: AbortSignal) => get<RequestsInfo>("/api/acquisition/info", signal),
  /**
   * With `type` only that kind is searched, albums and songs by title only;
   * `broad` matches them like the search without `type` (by artist too).
   * Without `source` MusicBrainz is asked.
   */
  acqSearch: (
    q: string,
    limit = 8,
    opts: { songs?: boolean; type?: "artists" | "albums" | "tracks"; broad?: boolean; source?: "deezer"; signal?: AbortSignal } = {},
  ) =>
    get<AcqSearch>(
      `/api/acquisition/search${qs({ q, limit, songs: opts.songs ? 1 : undefined, type: opts.type, broad: opts.broad ? 1 : undefined, source: opts.source })}`,
      opts.signal,
    ),
  /** The MusicBrainz entry of a Deezer hit; 404 when there is no confident match. */
  resolveArtist: (artist: string) =>
    get<{ artist: AcqArtistHit }>(`/api/acquisition/resolve${qs({ kind: "artist", artist })}`).then((r) => r.artist),
  resolveAlbum: (artist: string, title: string) =>
    get<{ album: AcqAlbum }>(`/api/acquisition/resolve${qs({ kind: "album", artist, title })}`).then((r) => r.album),
  acqArtist: (mbid: string, signal?: AbortSignal) => get<Discography>(`/api/acquisition/artists/${mbid}`, signal),
  missingAlbums: (artistId: number, signal?: AbortSignal) => get<MissingAlbums>(`/api/artists/${artistId}/missing`, signal),
  /** `all` lists everybody's requests (admin). */
  requests: (o: { scope?: "all"; status?: RequestStatus; limit?: number; cursor?: string } = {}, signal?: AbortSignal) =>
    get<PagedList<AcqRequest>>(`/api/requests${qs(o)}`, signal),
  acqCounts: (signal?: AbortSignal) => get<AcqCounts>("/api/acquisition/counts", signal),
  createRequest: (kind: "album" | "artist", mbid: string, past = false) => request<AcqRequest>("POST", "/api/requests", { kind, mbid, past: past || undefined }),
  /** Withdraws a pending wish or removes a decided one (members: their own; admins: anybody's). */
  removeRequest: (id: number) => request<void>("DELETE", `/api/requests/${id}`),
  /** Removes all finished wishes of the signed-in person. */
  removeDoneRequests: () => request<{ removed: number }>("DELETE", "/api/requests?done=1"),
  approveRequest: (id: number) => request<AcqRequest>("POST", `/api/requests/${id}/approve`),
  rejectRequest: (id: number, note: string) => request<AcqRequest>("POST", `/api/requests/${id}/reject`, { note }),
  monitored: (limit?: number, cursor?: string, signal?: AbortSignal) => get<PagedList<MonitoredArtist>>(`/api/monitored${qs({ limit, cursor })}`, signal),
  setMonitorNew: (mbid: string, monitorNew: boolean) => request<void>("PATCH", `/api/monitored/${mbid}`, { monitorNew }),
  setMonitorPast: (mbid: string, monitorPast: boolean) => request<void>("PATCH", `/api/monitored/${mbid}`, { monitorPast }),
  removeMonitored: (mbid: string) => request<void>("DELETE", `/api/monitored/${mbid}`),
  wanted: (o: { filter?: ListFilter; mbids?: string[]; limit?: number; cursor?: string } = {}, signal?: AbortSignal) =>
    get<PagedList<WantedAlbum>>(`/api/wanted${qs({ filter: o.filter, mbids: o.mbids?.join(","), limit: o.limit, cursor: o.cursor })}`, signal),
  removeWanted: (mbid: string) => request<void>("DELETE", `/api/wanted/${mbid}`),
  releases: (kind: "upcoming" | "recent", limit?: number, cursor?: string, signal?: AbortSignal) =>
    get<PagedList<ReleaseEvent>>(`/api/releases${qs({ kind, limit, cursor })}`, signal),
  arrivals: (limit?: number, cursor?: string, signal?: AbortSignal) => get<PagedList<Arrival>>(`/api/arrivals${qs({ limit, cursor })}`, signal),
  releaseSettings: () => get<ReleaseSettings>("/api/settings/releases"),
  setReleaseSettings: (s: Partial<ReleaseSettings>) => request<ReleaseSettings>("PUT", "/api/settings/releases", s),
  skippedEps: (signal?: AbortSignal) => get<{ items: SkippedEp[] }>("/api/acquisition/skipped-eps", signal),
  /** Wants the EP again; it is not skipped a second time. */
  loadSkippedEp: (mbid: string) => request<void>("POST", `/api/acquisition/skipped-eps/${mbid}/load`),
  albumUpgrade: (id: number, signal?: AbortSignal) => get<UpgradeState>(`/api/albums/${id}/upgrade`, signal),
  requestUpgrade: (id: number) => request<void>("POST", `/api/albums/${id}/upgrade`),
  requestSettings: () => get<RequestSettings>("/api/settings/requests"),
  setRequestSettings: (s: Partial<RequestSettings>) => request<RequestSettings>("PUT", "/api/settings/requests", s),
  requestOverrides: () =>
    get<{ items: (RequestOverride & { id: number })[] }>("/api/settings/requests/users").then((r) => r.items),
  setRequestOverride: (id: number, o: RequestOverride) =>
    request<RequestOverride>("PUT", `/api/settings/requests/users/${id}`, o),
};
