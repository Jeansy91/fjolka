// Typed client for the Fjolka JSON API.

import { getLocale } from "./paraglide/runtime.js";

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
  coverRev: number;
  liked: boolean;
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
}

export interface PlayReport {
  trackId: number;
  startedAt: string;
  playedMs: number;
  durationMs: number;
  skipped: boolean;
  context: string;
}

export interface Page<T> {
  items: T[];
  next?: string;
}

/** A page of a list of the wishes page; `total` counts the whole (filtered) list. */
export interface PagedList<T> extends Page<T> {
  total: number;
}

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
}

/** One of the person's browsers, as the server knows it. */
export interface Device {
  id: string;
  name: string;
  kind: "phone" | "tablet" | "desktop";
  online: boolean;
  playing: boolean;
  /** Already moved on to the moment of the answer. */
  positionMs: number;
  queueLength: number;
  updatedAt: string;
  tab: string;
  track: Track | null;
}

export type DeviceAction = "play" | "pause" | "next" | "previous" | "seek" | "take";

export interface DeviceCommand {
  action: DeviceAction;
  positionMs?: number;
  from?: string;
}

/** What a device last stored; `queue` and `progress` are what it sent (see playbackState.ts). */
export interface DevicePlayback {
  queue?: unknown;
  progress?: unknown;
  positionMs: number;
  playing: boolean;
  device: Device;
}

export type ListFilter = "" | "active" | "failed" | "done";

/** artist.nfo and artist images in the artist folders of the music library (admin). */
export interface ArtistFilesStatus {
  /** Whether missing files are created. */
  write: boolean;
  /** Language of the biographies in new artist.nfo files; "" until an admin chose one. */
  language: "" | "de" | "en";
  running: boolean;
  startedAt?: string;
  finishedAt?: string;
  processed: number;
  total: number;
  error?: string;
  /** False when the music folder cannot be written to. */
  writable: boolean;
  counts: { folders: number; artists: number; nfo: number; images: number; backdrops: number; broken: number };
  /** What the last run read and created. */
  last: { nfoRead: number; nfoWritten: number; imagesRead: number; imagesWritten: number; writeFailed: number };
}

export interface ArtistDetail extends Artist {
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

export interface MatchCounts {
  total: number;
  matched: number;
  unmatched: number;
  pending: number;
}

export interface MetadataStatus {
  online: boolean;
  running: boolean;
  startedAt?: string;
  finishedAt?: string;
  phase?: "albums" | "artists";
  current?: string;
  processed: number;
  queued: number;
  matchedNow: number;
  unmatchedNow: number;
  failed: number;
  error?: string;
  albums: MatchCounts;
  artists: MatchCounts;
  artwork?: ArtworkStatus;
  artistInfo?: ArtistInfoStatus;
}

export interface ArtistInfoStatus {
  online: boolean;
  running: boolean;
  startedAt?: string;
  finishedAt?: string;
  current?: string;
  processed: number;
  queued: number;
  biosNow: number;
  imagesNow: number;
  failed: number;
  error?: string;
  artists: { eligible: number; withBio: number; withImage: number; pending: number };
}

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
  themeKey: string | null;
  terms: { label: string; tracks: number }[];
  trackCount: number;
  artistCount: number;
}

export interface ThemeSuggestion {
  key: string;
  name: string;
}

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

/** A service playlists can be taken over from. */
export interface ImportProvider {
  id: string;
  name: string;
  example: string;
  /** The CSV upload. */
  file: boolean;
  /** The service can list the person's own favorites and playlists: through a connected account, a profile link or an uploaded export. */
  library: "" | "account" | "profile" | "archive";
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

/** A person's Spotify app and connection. */
export interface SpotifyConnection {
  /** A Client ID is saved. */
  configured: boolean;
  clientId: string;
  connected: boolean;
  displayName: string;
  /** The address Spotify sends the person to after they agreed. */
  redirectUri: string;
  defaultRedirectUri: string;
  customRedirect: string;
}

export interface SpotifyPlaylist {
  id: string;
  /** What `importPlaylist` takes as `ref`. */
  ref: string;
  name: string;
  imageUrl: string;
  trackCount: number;
  /** Own or shared: the whole list can be imported. */
  owned: boolean;
  url: string;
  imported: boolean;
  playlistId: number;
}

export interface SpotifyLists {
  liked: { ref: string; trackCount: number; imported: boolean; playlistId: number };
  items: SpotifyPlaylist[];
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
  /** Missing albums are loaded automatically for this person. */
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

export interface PlaylistDetail extends Playlist {
  tracks: Track[];
}

/** A song that fits a playlist but isn't in it. */
export interface Suggestion {
  track: Track;
  reason: RadioReason;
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

export type CoverPreference = "local" | "fill" | "clean";

export interface ArtworkStatus {
  online: boolean;
  fanart: boolean;
  preference: CoverPreference;
  running: boolean;
  startedAt?: string;
  finishedAt?: string;
  current?: string;
  processed: number;
  queued: number;
  chosenNow: number;
  cleanNow: number;
  failed: number;
  error?: string;
  albums: { eligible: number; online: number; clean: number; manual: number; pending: number };
  /** The pass that downscales stored covers to the maximum size. */
  shrink: { running: boolean; finishedAt?: string; total: number; processed: number; shrunk: number; albums: number; savedBytes: number; error?: string };
}

/** Allowed maximum cover sizes in px; 0 means no limit. */
export const COVER_MAX_SIZES = [0, 500, 600, 800, 1000, 1200, 1400];

export interface ArtworkSettings {
  preference: CoverPreference;
  /** Longest edge in px downloaded covers are scaled down to; 0 = no limit. */
  maxSize: number;
  /** True when a fanart.tv API key is configured. */
  fanart: boolean;
  online: boolean;
}

export type CoverSource = "upload" | "local" | "caa" | "apple" | "fanart";

export interface CoverCandidate {
  id: string;
  source: CoverSource;
  previewUrl: string;
  width?: number;
  height?: number;
  /** What the stored file will measure when the maximum cover size scales it down. */
  savedWidth?: number;
  savedHeight?: number;
  releaseMbid?: string;
  country?: string;
  date?: string;
  disambiguation?: string;
  status?: string;
  comment?: string;
  /** true = clean edition, false = explicit, null = unknown. */
  clean: boolean | null;
  current: boolean;
}

/** Why a source can't be asked: online lookups are off, no MusicBrainz release group, no fanart.tv key, or the source is switched off. */
export type CoverReason = "offline" | "no_release_group" | "no_key" | "disabled";

export interface CoverCandidates {
  mode: "auto" | "manual";
  online: boolean;
  /** A fanart.tv key is set. */
  fanart: boolean;
  /** The Apple Music source is switched on. */
  apple: boolean;
  /** Set when the list was asked for one source. */
  source: CoverSource | "";
  /** False when the source can't be asked; `reason` says why. */
  available: boolean;
  reason: CoverReason | "";
  /** Without a source: the sources that failed (`code` is `musicbrainz_busy` or `lookup_failed`). */
  failed: { source: CoverSource; code: string; detail?: string }[];
  candidates: CoverCandidate[];
}

/** A rectangle in pixels of the full-size cover. */
export interface RetouchBox {
  x: number;
  y: number;
  w: number;
  h: number;
  /** Detector confidence 0..1; 0 for boxes drawn by hand. */
  score?: number;
}

export type RetouchState = "unchecked" | "none" | "found" | "ready" | "accepted" | "rejected" | "failed";

/** The retouch state of one album, or an entry of the review list. */
export interface RetouchProposal {
  albumId: number;
  title: string;
  artist: string;
  status: RetouchState;
  box?: RetouchBox;
  /** The album's current cover revision. */
  rev: number;
  retouched: boolean;
  error?: string;
  /** The retouched preview; absent until rendered. */
  imageUrl?: string;
}

export interface RetouchStatus {
  enabled: boolean;
  available: boolean;
  running: boolean;
  progress: {
    startedAt?: string;
    finishedAt?: string;
    current?: string;
    processed: number;
    queued: number;
    proposed: number;
    failed: number;
    error?: string;
  };
  counts: { none: number; found: number; ready: number; accepted: number; rejected: number; failed: number; pending: number };
}

export type CoverIssueCode =
  | "low_resolution"
  | "upscaled"
  | "jpeg_quality"
  | "blocky"
  | "not_square"
  | "border"
  | "skewed"
  | "uneven_edges"
  | "parental_advisory";

export interface CoverIssue {
  code: CoverIssueCode;
  severity: "problem" | "hint";
  value?: number;
  sides?: ("top" | "right" | "bottom" | "left")[];
}

export type CoverCheckState = "ok" | "flagged" | "ignored" | "failed";

export interface CoverFlag {
  albumId: number;
  title: string;
  artist: string;
  artistId: number;
  rev: number;
  hasRelease: boolean;
  retouched: boolean;
  status: CoverCheckState;
  severity: "problem" | "hint" | null;
  width: number;
  height: number;
  format: "jpeg" | "png" | "webp" | "";
  source: "local" | "embedded" | "online" | "upload" | "retouch";
  /** Base name of the music folder file the cover comes from (source "local" or "embedded"). */
  file?: string;
  issues: CoverIssue[];
  error?: string;
  checkedAt: string;
}

export interface CoverCheckStatus {
  running: boolean;
  progress: {
    running: boolean;
    startedAt?: string;
    finishedAt?: string;
    current?: string;
    processed: number;
    queued: number;
    flagged: number;
    failed: number;
    error?: string;
  };
  counts: { flagged: number; problems: number; hints: number; ignored: number; ok: number; failed: number; pending: number };
  issues: Partial<Record<CoverIssueCode, number>>;
  settings: { minSize: number };
  paDetection: boolean;
}

export interface CoverCheckQuery {
  status: "flagged" | "ignored" | "failed";
  severity?: "problem" | "hint";
  issue?: string;
}

export type Role = "admin" | "user";

export interface User {
  id: number;
  username: string;
  displayName: string;
  role: Role;
  createdAt: string;
  lastLoginAt: string | null;
  /** How far radios and mixes go from your taste, 0 (favourites) to 4 (uncharted). */
  discoveryRange: number;
  /** Suggestions mixed into playlists: 0 off, 1 few, 2 some, 3 many. */
  playlistBlend: number;
  /** Load new music for the mixes automatically; only has an effect where RequestsInfo.autoFetch is true. */
  discoveryFetch: boolean;
  /** Revision of the profile picture, part of its URL; 0 when there is none. */
  avatarRev: number;
}

/** Where the profile picture of someone with `avatarRev > 0` is. */
export const avatarUrl = (u: { id: number; avatarRev: number }) => `/api/users/${u.id}/avatar?v=${u.avatarRev}`;

export interface AuthStatus {
  setupRequired: boolean;
  user: User | null;
  transcode: boolean;
}

/** An app password for the Subsonic API; the secret is only known at creation. */
export interface AppPassword {
  id: number;
  name: string;
  createdAt: string;
  lastUsedAt: string | null;
}

/** What a MusicBrainz release group means for the library. */
export type AcqStatus = "none" | "library" | "wanted" | "requested";

export interface AcqAlbum {
  mbid: string;
  title: string;
  artist: string;
  artistMbid: string | null;
  primaryType: string;
  secondaryTypes: string[];
  firstReleaseDate: string;
  year: number | null;
  status: AcqStatus;
  /** The library album, when `status` is `library`. */
  library?: { id: number; hasCover: boolean; coverRev: number };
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
  | "search_error"
  | "send_failed"
  | "not_configured"
  | "download_failed"
  | "trying_next"
  | "upgrade_none"
  | "cancelled";

export type DownloadStatus = "queued" | "downloading" | "completed" | "importing" | "import_blocked" | "set_aside" | "failed" | "imported";

/** The current download of a wanted album, as everybody sees it. */
export interface WantedDownload {
  id: number;
  status: DownloadStatus;
  /** 0 to 1 */
  progress: number;
  /** Bytes per second */
  speed: number;
  /** Seconds, -1 = unknown */
  eta: number;
  format: string;
  formatLabel: string;
}

/** An entry of the download activity. Release, indexer, client and error are only sent to admins. */
export interface Download {
  id: number;
  mbid: string;
  album: string;
  artist: string;
  /** The library album of the release group (imported downloads only). */
  albumId?: number;
  title?: string;
  indexer?: string;
  protocol: "torrent" | "usenet";
  format: string;
  formatLabel: string;
  score?: number;
  size: number;
  client?: string;
  status: DownloadStatus;
  progress: number;
  speed: number;
  eta: number;
  error?: string;
  manual: boolean;
  createdAt: string;
  updatedAt: string;
  completedAt: string | null;
  path?: string;
  /** What the import did besides placing files (admins, imported downloads). */
  summary?: ImportSummary;
}

export interface ImportSummary {
  /** Set when the files replaced those of an album in the library. */
  upgrade?: { from?: string; to?: string; replaced: number };
  files: number;
  tagsCleaned: number;
  cover?: ImportCover;
  lyrics?: { written: number; have: number; missing: number; skipped?: number };
}

export type ImportCover = "folder" | "embedded" | "both";

export type ImportMode = "move" | "copy" | "hardlink";

export interface ImportSettings {
  modeTorrent: ImportMode;
  modeUsenet: ImportMode;
  template: string;
  removeFromClient: boolean;
  cover: ImportCover;
  /** Tags removed from imported files (and by the library cleanup); a trailing * matches a start. */
  tagRemove: string[];
  /** Also remove every tag that isn't known to be wanted. */
  tagRemoveUnknown: boolean;
  replacements: Replacements;
}

export interface Replacements {
  /** Off: only "/" is replaced (Linux requires it). */
  windows: boolean;
  table: { from: string; to: string }[];
}

/** `ok`, `not_found`, `not_writable` or `not_set`. */
export interface ImportInfo extends ImportSettings {
  library: { path: string; status: "ok" | "not_found" | "not_writable" | "not_set" };
  downloads: { paths: string[]; status: "ok" | "not_found" | "not_set" };
  placeholders: string[];
  defaultTemplate: string;
  defaultTagRemove: string[];
  defaultReplacements: Replacements;
  protectedTags: string[];
}

export type CleanupCategory = "rename" | "fill" | "tags" | "containers" | "lyrics" | "cover" | "orphans" | "folders";
export const cleanupCategories: CleanupCategory[] = ["rename", "fill", "tags", "containers", "lyrics", "cover", "orphans", "folders"];

export interface CleanupCounts {
  pending: number;
  applied: number;
  ignored: number;
  failed: number;
  skipped: number;
}

export interface CleanupScan {
  id: number;
  status: "scanning" | "paused" | "ready" | "failed";
  phase: "names" | "years" | "tracks" | "folders" | "done";
  checkCover: boolean;
  total: number;
  done: number;
  skipped: number;
  foldersSeen: number;
  error?: string;
  startedAt: string;
  finishedAt?: string;
}

export interface CleanupRun {
  id: number;
  kind: "apply" | "undo";
  category: string;
  status: "running" | "done" | "undone" | "failed";
  total: number;
  done: number;
  failed: number;
  summary: { applied?: number; skipped?: number; failed?: number; movedFiles?: number; undo?: { restored: number; failed: number } };
  startedAt: string;
  finishedAt?: string;
  undoable: boolean;
}

export interface CleanupStatus {
  library: "ok" | "not_set" | "not_found" | "not_writable";
  path: string;
  running: "" | "scan" | "apply" | "undo" | "trash";
  scan?: CleanupScan;
  counts: Record<CleanupCategory, CleanupCounts>;
  run?: CleanupRun;
  trash: { files: number; bytes: number };
}

export interface CleanupItem {
  id: number;
  category: CleanupCategory;
  path: string;
  /** Depends on the category: rename {from, to, conflict}, tags {removed: [{key, value, count}]}, containers {problems}, ... */
  detail: Record<string, any>;
  status: "pending" | "applied" | "ignored" | "failed" | "skipped";
  error?: string;
}

export interface TemplatePreview {
  ok: boolean;
  error?: string;
  single?: string;
  multi?: string;
  many?: string;
  special?: string;
  reissue?: string;
}

export interface ImportReason {
  code: string;
  detail?: string;
  n?: number;
}

/** A track of a release next to the file matched to it; either side can be missing. */
export interface ImportRow {
  disc?: number;
  track?: number;
  title?: string;
  lengthMs?: number;
  file?: string;
  fileTitle?: string;
  fileMs?: number;
  score?: number;
}

export interface ImportCandidate {
  mbid: string;
  title: string;
  artist: string;
  date?: string;
  country?: string;
  format?: string;
  disambiguation?: string;
  status?: string;
  tracks: number;
  discs: number;
  /** 0 to 1 */
  confidence: number;
  missing: number;
  extra: number;
  best?: boolean;
  rows: ImportRow[];
}

export interface ImportItem extends Download {
  report: { reasons: ImportReason[]; files: number; candidates?: ImportCandidate[] };
}

/** Music in the downloads folder that isn't in the library (admins). */
export type LeftoverView = "fits" | "better" | "duplicate" | "unsure" | "unknown" | "in_use" | "ignored" | "queued" | "imported" | "trash";
export type LeftoverState = "ok" | "no_downloads_dir" | "downloads_not_found" | "downloads_not_writable" | "library_not_writable" | "library_not_found" | "offline";

export interface LeftoverScan {
  status: "running" | "paused" | "done" | "failed";
  phase: "files" | "match";
  done: number;
  total: number;
  /** Folders left out because files in them are still changing. */
  busy: number;
  error?: string;
  startedAt: string;
  finishedAt: string | null;
}

export interface LeftoverStatus {
  dirs: string[];
  state: LeftoverState;
  scan: LeftoverScan | null;
  clientsDown: string[];
  counts: Record<Exclude<LeftoverView, "trash">, { n: number; bytes: number }>;
  trash: { items: number; bytes: number };
}

export interface LeftoverItem {
  id: number;
  /** Folder below the root; empty for loose files. */
  dir: string;
  root: string;
  artist: string;
  album: string;
  year: number | string | null;
  /** Number of audio files. */
  files: number;
  size: number;
  durationMs: number;
  format: string;
  formatLabel: string;
  status: "new" | "open" | "queued" | "importing" | "imported" | "trashed" | "ignored";
  verdict: "fits" | "better" | "duplicate" | "unsure" | "unknown" | "in_use" | "";
  match: null | {
    release: string;
    releaseGroup: string;
    artist: string;
    album: string;
    date?: string;
    confidence: number;
    tracks: number;
    missing: number;
    extra: number;
  };
  library: null | { albumId: number; tracks: number; format: string; formatLabel: string };
  reasons: ImportReason[] | null;
  error?: string;
  errorDetail?: string;
  updatedAt: string;
}

export interface LeftoverDetail extends LeftoverItem {
  report: ImportItem["report"] | null;
  fileNames: string[] | null;
}

export interface LeftoverRelease {
  mbid: string;
  title: string;
  artist: string;
  date?: string;
  country?: string;
  format?: string;
  tracks?: number;
  disambiguation?: string;
}

export interface ProwlarrConfig {
  url: string;
  apiKeySet: boolean;
  enabled: boolean;
}

export type ClientKind = "qbittorrent" | "sabnzbd";

export interface DownloadClient {
  id: number;
  kind: ClientKind;
  name: string;
  url: string;
  username: string;
  secretSet: boolean;
  category: string;
  savePath: string;
  /** The download folder as the client sees it, and as Fjolka sees it; both empty = no mapping. */
  remotePath: string;
  localPath: string;
  enabled: boolean;
  priority: number;
  active: number;
}

/** What the form sends. A missing or empty `secret` keeps the saved one. */
export interface ClientInput {
  kind: ClientKind;
  name: string;
  url: string;
  username: string;
  secret: string;
  clearSecret?: boolean;
  category: string;
  savePath: string;
  remotePath: string;
  localPath: string;
  enabled: boolean;
  priority: number;
}

export interface ConnectionTest {
  ok: boolean;
  code?: "unauthorized" | "unreachable" | "not_found" | "invalid" | "outside_downloads" | "secret_required";
  message?: string;
  version?: string;
  indexers: number;
  enabled: number;
  notes?: string[];
}

export interface FormatInfo {
  code: string;
  label: string;
  lossless: boolean;
}

export interface QualityProfile {
  id: number;
  name: string;
  formats: string[];
  cutoff: string;
  minSeeders: number;
  preferredWords: string[];
  ignoredWords: string[];
  default: boolean;
  /** Search again for albums in the library that are below the cutoff. */
  upgrade: boolean;
  /** Releases marked clean/edited/censored rank last; clean albums of the library can be upgraded to explicit ones. */
  preferExplicit: boolean;
  inUse: number;
}

export type ProfileInput = Pick<QualityProfile, "name" | "formats" | "cutoff" | "minSeeders" | "preferredWords" | "ignoredWords" | "upgrade" | "preferExplicit">;

/** New or upcoming release of a monitored artist. */
export interface ReleaseEvent extends AcqAlbum {
  detectedAt: string;
  upcoming: boolean;
  autoWanted: boolean;
}

export interface ReleaseList {
  upcoming: ReleaseEvent[];
  recent: ReleaseEvent[];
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
  upgradeLibrary: boolean;
  /** How many wished albums are searched at the same time (1 to 10). */
  parallelSearches: number;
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

export interface Rejection {
  code: string;
  detail?: string;
}

export interface ReleaseCandidate {
  guid: string;
  indexerId: number;
  indexer: string;
  title: string;
  protocol: "torrent" | "usenet";
  size: number;
  seeders: number | null;
  leechers: number | null;
  publishedAt: string | null;
  format: string;
  formatLabel: string;
  score: number;
  /** "clean" or "explicit" when the title says so, else "". */
  edition: "" | "clean" | "explicit";
  accepted: boolean;
  rejections: Rejection[];
}

export interface ReleaseSearch {
  queries: string[];
  profile: QualityProfile;
  results: ReleaseCandidate[];
}

/** A Chromecast the server found on its network, or one added by address. */
export interface CastDevice {
  id: string;
  name: string;
  model: string;
  kind: "video" | "audio" | "group";
  manual: boolean;
  inUse: boolean;
  /** Admins only. */
  host?: string;
}

/** Playback the server runs on a Chromecast; it goes on without the browser. */
export interface CastSession {
  deviceId: string;
  deviceName: string;
  status: "connecting" | "playing" | "paused" | "buffering" | "ended" | "error";
  error?: string;
  index: number;
  /** Seconds. */
  position: number;
  duration: number;
  /** 0 to 1. */
  volume: number;
  muted: boolean;
  queueVersion: number;
  context: string;
  updatedAt: string;
  /** The play report of the current song. */
  startedAt?: string;
  listenedMs?: number;
  /** Only when the queue was asked for. */
  tracks?: Track[];
  keys?: number[];
}

export interface CastQueue {
  trackIds: number[];
  keys: number[];
  index: number;
}

export interface CastPlayRequest extends CastQueue {
  deviceId: string;
  position: number;
  play: boolean;
  quality: string;
  context: string;
  /** Handing over a play: the server goes on counting it. */
  startedAt?: string;
  listenedMs?: number;
}

/** Where a session was when this client took it back; the server recorded nothing for that play. */
export interface CastLast {
  trackId: number;
  index: number;
  position: number;
  startedAt: string;
  listenedMs: number;
  playing: boolean;
}

export type CastAction = "play" | "pause" | "next" | "previous" | "jump" | "seek" | "volume" | "stop";

export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
    /** Machine-readable reason, e.g. `already_in_library`; only some endpoints send one. */
    public code?: string,
    /** The rest of the error body, e.g. the quota. */
    public data?: Record<string, unknown>,
  ) {
    super(message);
  }
}

// Called when the server says the session is gone, so the app can show the login.
let onUnauthorized: () => void = () => {};
export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn;
}

async function request<T>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  // Uploads go as they are: a form sets its Content-Type with the boundary, a file (Blob) has its type.
  const raw = body instanceof FormData || body instanceof Blob;
  const res = await fetch(path, {
    method,
    signal,
    headers: { Accept: "application/json", ...(body !== undefined && !raw ? { "Content-Type": "application/json" } : {}) },
    body: body === undefined || raw ? (body as FormData | Blob | undefined) : JSON.stringify(body),
  });
  if (!res.ok) {
    let message = `${res.status} ${path}`;
    let data: Record<string, unknown> | undefined;
    try {
      data = await res.json();
      message = (data?.error as string | undefined) ?? message;
    } catch {
      /* not JSON */
    }
    if (res.status === 401 && !path.startsWith("/api/auth/")) onUnauthorized();
    throw new ApiError(res.status, message, data?.code as string | undefined, data);
  }
  if (res.status === 204 || res.headers.get("Content-Length") === "0") return undefined as T;
  const text = await res.text();
  return (text ? JSON.parse(text) : undefined) as T;
}

const get = <T>(path: string, signal?: AbortSignal) => request<T>("GET", path, undefined, signal);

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
  scanStatus: () => get<ScanStatus>("/api/scan"),
  startScan: () => request<void>("POST", "/api/scan"),
  metadataStatus: () => get<MetadataStatus>("/api/metadata/status"),
  artworkSettings: () => get<ArtworkSettings>("/api/settings/artwork"),
  setArtworkPreference: (preference: CoverPreference) =>
    request<ArtworkSettings>("PUT", "/api/settings/artwork", { preference }),
  setArtworkMaxSize: (maxSize: number) => request<ArtworkSettings>("PUT", "/api/settings/artwork", { maxSize }),
  shrinkArtwork: () => request<void>("POST", "/api/artwork/shrink"),
  startArtwork: () => request<void>("POST", "/api/artwork/run"),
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
  createTheme: (query: string, name?: string) =>
    request<ThemeDetail>("POST", `/api/themes${qs({ lang: getLocale() })}`, { query, name }),
  theme: (id: number, signal?: AbortSignal) => get<ThemeDetail>(`/api/themes/${id}${qs({ lang: getLocale() })}`, signal),
  refreshTheme: (id: number) => request<ThemeDetail>("POST", `/api/themes/${id}/refresh${qs({ lang: getLocale() })}`),
  renameTheme: (id: number, name: string) =>
    request<Theme>("PATCH", `/api/themes/${id}${qs({ lang: getLocale() })}`, { name }),
  deleteTheme: (id: number) => request<void>("DELETE", `/api/themes/${id}`),
  keepTheme: (id: number) => request<Theme>("POST", `/api/themes/${id}/keep${qs({ lang: getLocale() })}`),
  themeToPlaylist: (id: number, name?: string) =>
    request<{ playlistId: number }>("POST", `/api/themes/${id}/playlist${qs({ lang: getLocale() })}`, { name }),
  freshAlbums: (limit: number, signal?: AbortSignal) =>
    get<{ items: FreshAlbum[] }>(`/api/discover/fresh${qs({ limit })}`, signal).then((r) => r.items),
  rediscoverAlbums: (limit: number, signal?: AbortSignal) =>
    get<{ items: RediscoveredAlbum[] }>(`/api/discover/rediscover${qs({ limit })}`, signal).then((r) => r.items),
  setDiscoveryRange: (discoveryRange: number) => request<User>("PATCH", "/api/me", { discoveryRange }),
  setPlaylistBlend: (playlistBlend: number) => request<User>("PATCH", "/api/me", { playlistBlend }),
  playlists: (signal?: AbortSignal) => get<{ items: Playlist[] }>("/api/playlists", signal).then((r) => r.items),
  /** Public playlists of the other people on this server. */
  sharedPlaylists: (signal?: AbortSignal) => get<{ items: Playlist[] }>("/api/playlists/shared", signal).then((r) => r.items),
  playlist: (id: number, signal?: AbortSignal) => get<PlaylistDetail>(`/api/playlists/${id}`, signal),
  createPlaylist: (name: string, trackIds?: number[]) => request<Playlist>("POST", "/api/playlists", { name, trackIds }),
  updatePlaylist: (id: number, changes: { name?: string; comment?: string; public?: boolean; blend?: boolean }) =>
    request<Playlist>("PATCH", `/api/playlists/${id}`, changes),
  deletePlaylist: (id: number) => request<void>("DELETE", `/api/playlists/${id}`),
  /** Adds songs at the end, or in front of the song at `position` (0-based). */
  addToPlaylist: (id: number, trackIds: number[], position?: number) =>
    request<Playlist>("POST", `/api/playlists/${id}/tracks`, { trackIds, position }),
  /** Removes the entry at `position`; `trackId` guards against a list that changed meanwhile. */
  removeFromPlaylist: (id: number, position: number, trackId: number) =>
    request<void>("DELETE", `/api/playlists/${id}/tracks/${position}${qs({ trackId })}`),
  importProviders: (signal?: AbortSignal) =>
    get<{ items: ImportProvider[]; canFetch: boolean; online: boolean }>("/api/playlist-import/providers", signal),
  importPreview: (url: string, signal?: AbortSignal) => request<ImportPreview>("POST", "/api/playlist-import/preview", { url }, signal),
  /** Takes a playlist over from a link, or from a CSV file when `file` is set. */
  spotifyConnection: (signal?: AbortSignal) => get<SpotifyConnection>("/api/spotify/connection", signal),
  setSpotifyApp: (clientId: string, redirectUri = "") => request<SpotifyConnection>("PUT", "/api/spotify/app", { clientId, redirectUri }),
  spotifyConnect: () => request<{ authorizeUrl: string; redirectUri: string }>("POST", "/api/spotify/connect"),
  /** Finishes the connection with the address Spotify sent the browser to. */
  spotifyCallback: (url: string) => request<SpotifyConnection>("POST", "/api/spotify/callback", { url }),
  spotifyDisconnect: () => request<void>("DELETE", "/api/spotify/connection"),
  spotifyPlaylists: (signal?: AbortSignal) => get<SpotifyLists>("/api/spotify/playlists", signal),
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
  /** Forgets the source; the playlist stays. */
  forgetImport: (id: number) => request<void>("DELETE", `/api/playlist-import/${id}`),
  playlistSuggestions: (id: number, count: number, exclude: number[], signal?: AbortSignal) =>
    get<{ items: Suggestion[] }>(`/api/playlists/${id}/suggestions${qs({ count, exclude: exclude.join(",") || undefined })}`, signal).then(
      (r) => r.items,
    ),
  setDiscoveryFetch: (discoveryFetch: boolean) => request<User>("PATCH", "/api/me", { discoveryFetch }),
  /** Covers of one source (or of all without `source`). A failing source is an ApiError with code `musicbrainz_busy` or `lookup_failed`. */
  coverCandidates: (albumId: number, source?: CoverSource, signal?: AbortSignal) =>
    get<CoverCandidates>(`/api/albums/${albumId}/cover/candidates${qs({ source })}`, signal),
  setCover: (albumId: number, pick: { candidate: string } | { source: "local" | "auto" }) =>
    request<{ coverRev: number; hasCover: boolean }>("PUT", `/api/albums/${albumId}/cover`, pick),
  /** Makes an own picture the cover. Errors carry the code `unsupported_image` or `image_too_large`. */
  uploadCover: (albumId: number, file: File) => {
    const form = new FormData();
    form.set("file", file);
    return request<{ coverRev: number; hasCover: boolean }>("POST", `/api/albums/${albumId}/cover/upload`, form);
  },
  retouchStatus: (signal?: AbortSignal) => get<RetouchStatus>("/api/retouch/status", signal),
  startRetouch: () => request<void>("POST", "/api/retouch/run"),
  retouchProposals: (offset: number, limit = 24, signal?: AbortSignal) =>
    get<{ items: RetouchProposal[]; total: number }>(`/api/retouch/proposals${qs({ status: "ready", offset, limit })}`, signal),
  albumRetouch: (albumId: number, signal?: AbortSignal) => get<RetouchProposal>(`/api/albums/${albumId}/retouch`, signal),
  retouchDetect: (albumId: number, signal?: AbortSignal) =>
    request<RetouchProposal>("POST", `/api/albums/${albumId}/retouch/detect`, undefined, signal),
  retouchRender: (albumId: number, box: RetouchBox, signal?: AbortSignal) =>
    request<RetouchProposal>("POST", `/api/albums/${albumId}/retouch/render`, { x: box.x, y: box.y, w: box.w, h: box.h }, signal),
  retouchAccept: (albumId: number) => request<RetouchProposal>("POST", `/api/albums/${albumId}/retouch/accept`),
  retouchReject: (albumId: number) => request<RetouchProposal>("POST", `/api/albums/${albumId}/retouch/reject`),
  retouchRestore: (albumId: number) => request<RetouchProposal>("POST", `/api/albums/${albumId}/retouch/restore`),
  coverCheckStatus: (signal?: AbortSignal) => get<CoverCheckStatus>("/api/covercheck/status", signal),
  startCoverCheck: () => request<{ started: boolean }>("POST", "/api/covercheck/run"),
  setCoverCheckMinSize: (minSize: number) => request<{ minSize: number }>("PUT", "/api/covercheck/settings", { minSize }),
  coverCheckAlbums: (q: CoverCheckQuery, offset: number, limit = 50, signal?: AbortSignal) =>
    get<{ items: CoverFlag[]; total: number }>(`/api/covercheck/albums${qs({ ...q, limit, offset })}`, signal),
  albumCoverCheck: (albumId: number, signal?: AbortSignal) => get<CoverFlag>(`/api/albums/${albumId}/covercheck`, signal),
  recheckCover: (albumId: number) => request<CoverFlag>("POST", `/api/albums/${albumId}/covercheck`),
  ignoreCover: (albumId: number) => request<CoverFlag>("POST", `/api/albums/${albumId}/covercheck/ignore`),
  unignoreCover: (albumId: number) => request<CoverFlag>("POST", `/api/albums/${albumId}/covercheck/unignore`),
  artistFiles: (signal?: AbortSignal) => get<ArtistFilesStatus>("/api/artistfiles", signal),
  setArtistFiles: (settings: { write: boolean; language: "de" | "en" }) => request<ArtistFilesStatus>("PUT", "/api/artistfiles/settings", settings),
  runArtistFiles: () => request<void>("POST", "/api/artistfiles/run"),
  startMatching: (retryUnmatched = false) => request<void>("POST", "/api/metadata/match", { retryUnmatched }),

  requestsInfo: (signal?: AbortSignal) => get<RequestsInfo>("/api/acquisition/info", signal),
  /** With `type` only that kind is searched, albums and songs by title only. */
  acqSearch: (q: string, limit = 8, opts: { songs?: boolean; type?: "artists" | "albums" | "tracks"; signal?: AbortSignal } = {}) =>
    get<AcqSearch>(`/api/acquisition/search${qs({ q, limit, songs: opts.songs ? 1 : undefined, type: opts.type })}`, opts.signal),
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
  importSettings: () => get<ImportInfo>("/api/settings/import"),
  setImportSettings: (s: Partial<ImportSettings>) => request<ImportInfo>("PUT", "/api/settings/import", s),
  previewImportTemplate: (template: string, replacements?: Replacements, signal?: AbortSignal) =>
    request<TemplatePreview>("POST", "/api/settings/import/preview", { template, replacements }, signal),
  leftovers: (signal?: AbortSignal) => get<LeftoverStatus>("/api/leftovers", signal),
  leftoverScan: () => request<void>("POST", "/api/leftovers/scan"),
  leftoverStop: () => request<void>("POST", "/api/leftovers/scan/stop"),
  leftoverItems: (view: LeftoverView, offset: number, limit: number, signal?: AbortSignal) =>
    get<{ items: LeftoverItem[]; total: number }>(`/api/leftovers/items${qs({ view, offset, limit })}`, signal),
  leftoverItem: (id: number, signal?: AbortSignal) => get<LeftoverDetail>(`/api/leftovers/items/${id}`, signal),
  leftoverSearch: (id: number, q: string, signal?: AbortSignal) =>
    get<{ releases: LeftoverRelease[] | null }>(`/api/leftovers/items/${id}/search${qs({ q })}`, signal),
  leftoverMatch: (id: number, release: string) => request<LeftoverDetail>("POST", `/api/leftovers/items/${id}/match`, { release }),
  leftoverImport: (body: { ids: number[]; release?: string } | { view: "fits" | "better" }) =>
    request<{ queued: number }>("POST", "/api/leftovers/import", body),
  leftoverTrash: (body: { ids: number[] } | { view: "duplicate" }) => request<{ moved: number; failed: number }>("POST", "/api/leftovers/trash", body),
  leftoverRestore: (ids: number[]) => request<{ restored: number; failed: number }>("POST", "/api/leftovers/restore", { ids }),
  leftoverEmptyTrash: () => request<void>("POST", "/api/leftovers/trash/empty"),
  leftoverIgnore: (ids: number[], ignore: boolean) => request<void>("POST", "/api/leftovers/ignore", { ids, ignore }),
  cleanupStatus: (signal?: AbortSignal) => get<CleanupStatus>("/api/cleanup", signal),
  cleanupScan: (checkCover: boolean) => request<void>("POST", "/api/cleanup/scan", { checkCover }),
  cleanupPause: () => request<void>("POST", "/api/cleanup/scan/pause"),
  cleanupResume: () => request<void>("POST", "/api/cleanup/scan/resume"),
  cleanupItems: (category: CleanupCategory, status: string, offset: number, limit: number, signal?: AbortSignal) =>
    get<{ items: CleanupItem[]; total: number }>(`/api/cleanup/items${qs({ category, status: status || undefined, offset, limit })}`, signal),
  cleanupIgnore: (ids: number[], ignore: boolean) => request<void>("POST", "/api/cleanup/ignore", { ids, ignore }),
  cleanupApply: (category: CleanupCategory, ids: number[]) => request<void>("POST", "/api/cleanup/apply", { category, ids }),
  cleanupUndo: () => request<void>("POST", "/api/cleanup/undo"),
  cleanupEmptyTrash: () => request<void>("POST", "/api/cleanup/trash/empty"),
  imports: () => get<{ items: ImportItem[] }>("/api/imports").then((r) => r.items),
  importWith: (id: number, releaseMbid: string) => request<void>("POST", `/api/downloads/${id}/import`, { releaseMbid }),
  recheckImport: (id: number) => request<void>("POST", `/api/downloads/${id}/recheck`),
  discardImport: (id: number) => request<void>("POST", `/api/downloads/${id}/discard`),
  downloads: (o: { filter?: ListFilter; limit?: number; cursor?: string } = {}, signal?: AbortSignal) =>
    get<PagedList<Download>>(`/api/downloads${qs(o)}`, signal),
  cancelDownload: (id: number, deleteFiles: boolean) => request<void>("DELETE", `/api/downloads/${id}${qs({ files: deleteFiles ? 1 : undefined })}`),
  searchReleases: (mbid: string, signal?: AbortSignal) => request<ReleaseSearch>("POST", `/api/wanted/${mbid}/search`, undefined, signal),
  grabRelease: (mbid: string, c: Pick<ReleaseCandidate, "indexerId" | "guid">) =>
    request<Download>("POST", `/api/wanted/${mbid}/grab`, { indexerId: c.indexerId, guid: c.guid }),
  retryWanted: (mbid: string, clearBlocklist = false) => request<void>("POST", `/api/wanted/${mbid}/retry`, { clearBlocklist }),
  setWantedProfile: (mbid: string, profileId: number | null) => request<void>("PUT", `/api/wanted/${mbid}/profile`, { profileId }),
  prowlarr: () => get<ProwlarrConfig>("/api/settings/prowlarr"),
  setProwlarr: (c: { url?: string; apiKey?: string; clearApiKey?: boolean; enabled?: boolean }) => request<ProwlarrConfig>("PUT", "/api/settings/prowlarr", c),
  testProwlarr: (c: { url: string; apiKey: string }) => request<ConnectionTest>("POST", "/api/settings/prowlarr/test", c),
  downloadClients: () => get<{ items: DownloadClient[] }>("/api/download-clients").then((r) => r.items),
  createDownloadClient: (c: ClientInput) => request<DownloadClient>("POST", "/api/download-clients", c),
  updateDownloadClient: (id: number, c: Partial<ClientInput>) => request<DownloadClient>("PATCH", `/api/download-clients/${id}`, c),
  deleteDownloadClient: (id: number) => request<void>("DELETE", `/api/download-clients/${id}`),
  testDownloadClient: (c: Partial<ClientInput> & { id?: number }) => request<ConnectionTest>("POST", "/api/download-clients/test", c),
  qualityProfiles: () => get<{ items: QualityProfile[]; formats: FormatInfo[] }>("/api/quality-profiles"),
  createQualityProfile: (p: ProfileInput) => request<QualityProfile>("POST", "/api/quality-profiles", p),
  updateQualityProfile: (id: number, p: Partial<ProfileInput>) => request<QualityProfile>("PATCH", `/api/quality-profiles/${id}`, p),
  deleteQualityProfile: (id: number) => request<void>("DELETE", `/api/quality-profiles/${id}`),
  setDefaultQualityProfile: (id: number) => request<void>("POST", `/api/quality-profiles/${id}/default`),
  releases: (kind: "upcoming" | "recent", limit?: number, cursor?: string, signal?: AbortSignal) =>
    get<PagedList<ReleaseEvent>>(`/api/releases${qs({ kind, limit, cursor })}`, signal),
  radar: (signal?: AbortSignal) => get<{ items: RadarItem[]; online: boolean }>("/api/discover/radar", signal),
  weekly: (signal?: AbortSignal) => get<WeeklyList>("/api/discover/weekly", signal),
  arrivals: (limit?: number, cursor?: string, signal?: AbortSignal) => get<PagedList<Arrival>>(`/api/arrivals${qs({ limit, cursor })}`, signal),
  releaseSettings: () => get<ReleaseSettings>("/api/settings/releases"),
  setReleaseSettings: (s: Partial<ReleaseSettings>) => request<ReleaseSettings>("PUT", "/api/settings/releases", s),
  albumUpgrade: (id: number, signal?: AbortSignal) => get<UpgradeState>(`/api/albums/${id}/upgrade`, signal),
  requestUpgrade: (id: number) => request<void>("POST", `/api/albums/${id}/upgrade`),
  requestSettings: () => get<RequestSettings>("/api/settings/requests"),
  setRequestSettings: (s: Partial<RequestSettings>) => request<RequestSettings>("PUT", "/api/settings/requests", s),
  requestOverrides: () =>
    get<{ items: (RequestOverride & { id: number })[] }>("/api/settings/requests/users").then((r) => r.items),
  setRequestOverride: (id: number, o: RequestOverride) =>
    request<RequestOverride>("PUT", `/api/settings/requests/users/${id}`, o),

  likes: (cursor?: string, limit = 100, signal?: AbortSignal) =>
    get<Page<Track>>(`/api/likes${qs({ cursor, limit })}`, signal),
  setLike: (trackId: number, liked: boolean) => request<void>(liked ? "PUT" : "DELETE", `/api/likes/${trackId}`),
  history: (cursor?: string, limit = 60, signal?: AbortSignal) =>
    get<Page<HistoryItem>>(`/api/plays${qs({ cursor, limit })}`, signal),
  recentlyPlayedAlbums: (limit: number, signal?: AbortSignal) =>
    get<{ items: Album[] }>(`/api/plays/albums${qs({ limit })}`, signal).then((r) => r.items),
  /** A short-lived token for a Chromecast, which fetches songs and covers without our cookie. */
  castSession: () => request<{ token: string; expiresAt: string }>("POST", "/api/cast/session"),
  /** The own Cast receiver ID; "" means Google's default receiver. */
  castConfig: () => get<{ appId: string }>("/api/cast/config"),
  setCastAppId: (appId: string) => request<{ appId: string }>("PUT", "/api/settings/cast", { appId }),
  castDevices: (refresh = false) => get<{ items: CastDevice[]; discovery: "ok" | "none" }>(`/api/cast/devices${refresh ? "?refresh=1" : ""}`),
  castAddDevice: (host: string, name?: string) => request<CastDevice>("POST", "/api/cast/devices", { host, name }),
  castRemoveDevice: (id: string) => request<void>("DELETE", `/api/cast/devices/${encodeURIComponent(id)}`),
  castPlayer: (queue = false) => get<{ session: CastSession | null }>(`/api/cast/player${queue ? "?queue=1" : ""}`),
  castPlay: (body: CastPlayRequest) => request<{ session: CastSession | null }>("PUT", "/api/cast/player", body),
  castQueue: (body: CastQueue & { version: number }) => request<{ session: CastSession | null }>("PUT", "/api/cast/player/queue", body),
  castCommand: (action: CastAction, value?: number) => request<{ session: CastSession | null; last?: CastLast }>("POST", "/api/cast/player/command", { action, value }),
  recordPlay: (p: PlayReport) => request<void>("POST", "/api/plays", p),
  /** The songs of these IDs (at most 5000); unknown ones are left out. */
  lookupTracks: (ids: number[]) => request<{ items: Track[] }>("POST", "/api/tracks/lookup", { ids }).then((r) => r.items),

  devices: () => get<{ items: Device[] }>("/api/playback/devices").then((r) => r.items),
  /** Registers the device; with `state` (and `queue`) also tells what it plays. */
  putDevice: (id: string, body: object, signal?: AbortSignal) =>
    request<void>("PUT", `/api/playback/devices/${encodeURIComponent(id)}`, body, signal),
  renameDevice: (id: string, name: string) => request<void>("PATCH", `/api/playback/devices/${encodeURIComponent(id)}`, { name }),
  forgetDevice: (id: string) => request<void>("DELETE", `/api/playback/devices/${encodeURIComponent(id)}`),
  deviceState: (id: string) => get<DevicePlayback>(`/api/playback/devices/${encodeURIComponent(id)}/state`),
  deviceCommand: (id: string, command: DeviceCommand) =>
    request<void>("POST", `/api/playback/devices/${encodeURIComponent(id)}/commands`, command),

  authStatus: () => get<AuthStatus>("/api/auth/status"),
  lyrics: (trackId: number) => get<Lyrics>(`/api/tracks/${trackId}/lyrics`),
  setup: (username: string, password: string, displayName: string, setupToken: string) =>
    request<User>("POST", "/api/auth/setup", { username, password, displayName, setupToken }),
  login: (username: string, password: string) => request<User>("POST", "/api/auth/login", { username, password }),
  logout: () => request<void>("POST", "/api/auth/logout"),
  updateMe: (displayName: string) => request<User>("PATCH", "/api/me", { displayName }),
  setAvatar: (image: Blob) => request<User>("PUT", "/api/me/avatar", image),
  deleteAvatar: () => request<User>("DELETE", "/api/me/avatar"),
  changePassword: (current: string, next: string) =>
    request<void>("POST", "/api/me/password", { current, new: next }),
  appPasswords: () => get<{ items: AppPassword[]; max: number }>("/api/me/app-passwords"),
  createAppPassword: (name: string) => request<AppPassword & { secret: string }>("POST", "/api/me/app-passwords", { name }),
  revokeAppPassword: (id: number) => request<void>("DELETE", `/api/me/app-passwords/${id}`),
  users: () => get<{ items: User[] }>("/api/users").then((r) => r.items),
  createUser: (u: { username: string; password: string; displayName: string; role: Role }) =>
    request<User>("POST", "/api/users", u),
  updateUser: (id: number, upd: { displayName?: string; role?: Role; password?: string }) =>
    request<User>("PATCH", `/api/users/${id}`, upd),
  deleteUser: (id: number) => request<void>("DELETE", `/api/users/${id}`),
};

/** Maps an account error from the server to a translated message key. */
export function accountError(e: unknown): "login_failed" | "login_locked" | "setup_token_invalid" | "username_taken" | "invalid_username" | "weak_password" | "last_admin" | "error_generic" {
  if (!(e instanceof ApiError)) return "error_generic";
  if (e.status === 401) return "login_failed";
  if (e.status === 429) return "login_locked";
  if (e.status === 403 && e.message.includes("setup token")) return "setup_token_invalid";
  if (e.message.includes("taken")) return "username_taken";
  if (e.message.includes("username must")) return "invalid_username";
  if (e.message.includes("password must")) return "weak_password";
  if (e.message.includes("last admin")) return "last_admin";
  return "error_generic";
}

/**
 * Cover URL; with `size` a square WebP thumbnail (64, 128, 256 or 512 px).
 * `rev` is the album's cover revision: a new value makes browsers fetch the
 * new image instead of showing a cached one.
 */
export const coverUrl = (albumId: number, size?: 64 | 128 | 256 | 512, rev?: number) =>
  `/api/albums/${albumId}/cover${qs({ size, v: rev })}`;

/** srcset with all thumbnail sizes; the browser picks one for the shown size and pixel density. */
export const coverSrcset = (albumId: number, rev?: number) =>
  ([64, 128, 256, 512] as const).map((px) => `${coverUrl(albumId, px, rev)} ${px}w`).join(", ");

/** URL of an artist's photo; with `size` a square WebP thumbnail. `rev` is the artist's `imageRev`. */
export const artistImageUrl = (artistId: number, size?: 64 | 128 | 256 | 512, rev?: number) =>
  `/api/artists/${artistId}/image${qs({ size, v: rev })}`;

export const artistImageSrcset = (artistId: number, rev?: number) =>
  ([64, 128, 256, 512] as const).map((px) => `${artistImageUrl(artistId, px, rev)} ${px}w`).join(", ");

/** Front cover of a MusicBrainz release group, fetched by the server from the Cover Art Archive. 404 without one. */
export const releaseCoverUrl = (mbid: string, size: 250 | 500 = 250) => `/api/acquisition/cover/${mbid}?size=${size}`;
