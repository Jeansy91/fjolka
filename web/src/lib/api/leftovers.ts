// Old music in the downloads folder: scan, sort in, trash and ignore.

import { request, get, qs } from "./http";
import type { ImportItem, ImportReason } from "./downloads";

/** Music in the downloads folder that isn't in the library (admins). */
export type LeftoverView = "fits" | "better" | "duplicate" | "unsure" | "unknown" | "audiobook" | "in_use" | "ignored" | "queued" | "imported" | "trash";
export type LeftoverState = "ok" | "no_downloads_dir" | "downloads_not_found" | "downloads_not_writable" | "library_not_writable" | "library_not_found" | "offline";

export interface LeftoverScan {
  status: "running" | "paused" | "done" | "failed";
  phase: "files" | "match";
  done: number;
  total: number;
  /** Folders left out because files in them are still changing. */
  busy: number;
  /** Folders left out because of file names that can't be read (not UTF-8). */
  badNames: number;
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
  /** files and bytes include the side files of imported albums, items doesn't. */
  trash: { items: number; files: number; bytes: number };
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
  verdict: "fits" | "better" | "duplicate" | "unsure" | "unknown" | "audiobook" | "in_use" | "";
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

export default {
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
};
