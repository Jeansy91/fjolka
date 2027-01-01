// Downloads: activity, import into the library, Prowlarr, download clients and quality profiles.

import { request, get, qs, type PagedList } from "./http";
import type { ListFilter } from "./requests";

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
  /** Admins only, like `indexer`, `client`, `size` and `error`: the release name. */
  title?: string;
  indexer?: string;
  client?: string;
  size?: number;
  error?: string;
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
  /** Permanently delete imported Usenet downloads from SABnzbd's history. */
  clearHistory: boolean;
  /** Delete downloads that clearly lack songs of the album and search on. */
  deleteIncomplete: boolean;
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
  /** Usual largest size of an album in this format, in bytes. */
  maxAlbumBytes: number;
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
  /** Upper size limit in percent of the usual one; 0 = none. */
  maxSizePercent: number;
  inUse: number;
}

export type ProfileInput = Pick<QualityProfile, "name" | "formats" | "cutoff" | "minSeeders" | "preferredWords" | "ignoredWords" | "upgrade" | "preferExplicit" | "maxSizePercent">;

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

export default {
  importSettings: () => get<ImportInfo>("/api/settings/import"),
  setImportSettings: (s: Partial<ImportSettings>) => request<ImportInfo>("PUT", "/api/settings/import", s),
  previewImportTemplate: (template: string, replacements?: Replacements, signal?: AbortSignal) =>
    request<TemplatePreview>("POST", "/api/settings/import/preview", { template, replacements }, signal),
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
};
