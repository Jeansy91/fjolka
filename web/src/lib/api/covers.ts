// Covers and artist pictures: URLs, artwork lookup, cover picker, retouch and cover check.

import { request, get, qs } from "./http";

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

export type ImportKind = "download" | "upgrade" | "folder" | "added";

/** A freshly imported album in the import history. */
export interface ImportHistoryItem {
  albumId: number;
  title: string;
  artist: string;
  artistId: number;
  rev: number;
  hasCover: boolean;
  hasRelease: boolean;
  kind: ImportKind;
  importedAt: string;
  reviewed: boolean;
  /** 0 and "" (and no issues) while the cover isn't checked yet. */
  width: number;
  height: number;
  format: CoverFlag["format"];
  source: CoverFlag["source"] | "";
  issues: CoverIssue[];
}

export interface ImportCounts {
  open: number;
  done: number;
}

export interface ImportHistoryQuery {
  state: "open" | "done" | "all";
  /** 0 = everything. */
  days: number;
  /** Also albums that didn't come in through Fjolka. */
  added: boolean;
}

export interface ImportReviewItem {
  albumId: number;
  /** The cover revision that was looked at. */
  rev: number;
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

export default {
  artworkSettings: () => get<ArtworkSettings>("/api/settings/artwork"),
  setArtworkPreference: (preference: CoverPreference) =>
    request<ArtworkSettings>("PUT", "/api/settings/artwork", { preference }),
  setArtworkMaxSize: (maxSize: number) => request<ArtworkSettings>("PUT", "/api/settings/artwork", { maxSize }),
  shrinkArtwork: () => request<void>("POST", "/api/artwork/shrink"),
  startArtwork: () => request<void>("POST", "/api/artwork/run"),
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
  /**
   * Makes the current cover square. x, y and size are the section to keep ("crop") in pixels of the picture,
   * `rev` is the cover revision that was looked at. Errors carry the code `cover_changed`, `unsupported_image` or `image_too_large`.
   */
  squareCover: (albumId: number, body: { mode: "crop" | "stretch"; x: number; y: number; size: number; rev: number }) =>
    request<{ coverRev: number; hasCover: boolean }>("POST", `/api/albums/${albumId}/cover/square`, body),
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
  recheckCover: (albumId: number) => request<CoverFlag>("POST", `/api/albums/${albumId}/covercheck`),
  ignoreCover: (albumId: number) => request<CoverFlag>("POST", `/api/albums/${albumId}/covercheck/ignore`),
  unignoreCover: (albumId: number) => request<CoverFlag>("POST", `/api/albums/${albumId}/covercheck/unignore`),
  importHistory: (q: ImportHistoryQuery, limit = 50, cursor?: string, signal?: AbortSignal) =>
    get<{ items: ImportHistoryItem[]; next?: string; total: number; counts: ImportCounts }>(
      `/api/import-history${qs({ state: q.state, days: q.days, added: String(q.added), limit, cursor })}`,
      signal,
    ),
  /** Ticks albums off (or back on), at most 500. An album missing from `applied` had its cover changed meanwhile. */
  reviewImports: (items: ImportReviewItem[], reviewed: boolean) =>
    request<{ applied: number[] }>("POST", "/api/import-history/review", { items, reviewed }),
};
