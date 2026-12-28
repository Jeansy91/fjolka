// Library cleanup.

import { request, get, qs } from "./http";

export type CleanupCategory = "rename" | "singles" | "eps" | "fill" | "tags" | "containers" | "lyrics" | "cover" | "orphans" | "folders";

export const cleanupCategories: CleanupCategory[] = ["rename", "singles", "eps", "fill", "tags", "containers", "lyrics", "cover", "orphans", "folders"];

export interface CleanupCounts {
  pending: number;
  applied: number;
  ignored: number;
  failed: number;
  skipped: number;
  /** Open rename items that are duplicates; not part of pending and failed. */
  duplicate: number;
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
  summary: { applied?: number; skipped?: number; failed?: number; movedFiles?: number; lyricsLeft?: number; trashed?: number; differentLength?: number; singles?: number; eps?: number; undo?: { restored: number; failed: number } };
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
  /** Both files compared, in the list of duplicates. */
  duplicate?: CleanupDuplicate;
}

export interface CleanupSide {
  path: string;
  /** 0 when the library has no track for the file. */
  trackId: number;
  album: string;
  format: string;
  codec: string;
  bitrate: number;
  sampleRate: number;
  bitDepth: number;
  durationMs: number;
  size: number;
  lossless: boolean;
}

export type CleanupKeep = "source" | "target";
/** "recommended" keeps the suggested file of each duplicate. */
export type CleanupChoice = CleanupKeep | "recommended";

export interface CleanupDuplicate {
  /** exists: the name is taken; other_format: the target folder has the title in another format. */
  kind: "exists" | "other_format";
  source: CleanupSide;
  target: CleanupSide;
  lengthDiffers: boolean;
  suggest: CleanupKeep;
}

/** The categories whose findings can also be removed automatically after an import. */
export type CleanupAutoKind = "singles" | "eps";

/** A song of a single or EP and the album it is on as well. */
export interface CleanupSingleSong {
  title: string;
  album: string;
  albumId: number;
}

/** The detail of an item of the categories "singles" and "eps". */
export interface CleanupSingleDetail {
  albumId: number;
  title: string;
  artist: string;
  bytes: number;
  songs: CleanupSingleSong[];
}

/** A single or EP that was removed automatically after an import. */
export interface CleanupRemovedSingle {
  id: number;
  title: string;
  artist: string;
  album: string;
  /** 0 when there is no album page to link to. */
  albumId: number;
  tracks: number;
  removedAt: string;
}

export interface CleanupSingles {
  /** Remove them after every import. */
  auto: boolean;
  /** Newest first. */
  removed: CleanupRemovedSingle[];
}

/** What deleting an album would take with it. */
export interface AlbumDeletionPreview {
  tracks: number;
  bytes: number;
  /** Playlists with songs of the album. */
  playlists: number;
  likes: number;
}

/** An album that was deleted and is still in the trash. */
export interface CleanupRemovedAlbum {
  /** The id to restore it with. */
  id: number;
  title: string;
  artist: string;
  tracks: number;
  bytes: number;
  removedBy: string;
  removedAt: string;
}

/** Items by id, all between two folders, or all open duplicates. Different lengths need ids and differentLength. */
export type CleanupResolution = { keep: CleanupChoice } & ({ ids: number[]; differentLength?: boolean } | { from: string; to: string } | { all: true });

export default {
  cleanupStatus: (signal?: AbortSignal) => get<CleanupStatus>("/api/cleanup", signal),
  cleanupScan: (checkCover: boolean) => request<void>("POST", "/api/cleanup/scan", { checkCover }),
  cleanupPause: () => request<void>("POST", "/api/cleanup/scan/pause"),
  cleanupResume: () => request<void>("POST", "/api/cleanup/scan/resume"),
  cleanupItems: (category: CleanupCategory, status: string, offset: number, limit: number, signal?: AbortSignal) =>
    get<{ items: CleanupItem[]; total: number }>(`/api/cleanup/items${qs({ category, status: status || undefined, offset, limit })}`, signal),
  cleanupIgnore: (ids: number[], ignore: boolean) => request<void>("POST", "/api/cleanup/ignore", { ids, ignore }),
  cleanupApply: (category: CleanupCategory, ids: number[]) => request<void>("POST", "/api/cleanup/apply", { category, ids }),
  cleanupDuplicates: (r: CleanupResolution) => request<void>("POST", "/api/cleanup/duplicates", r),
  cleanupAutoRemoved: (kind: CleanupAutoKind, signal?: AbortSignal) => get<CleanupSingles>(`/api/cleanup/${kind}`, signal),
  cleanupSetAuto: (kind: CleanupAutoKind, auto: boolean) => request<CleanupSingles>("PUT", `/api/cleanup/${kind}`, { auto }),
  cleanupRestoreRemoved: (kind: CleanupAutoKind, id: number) => request<void>("POST", `/api/cleanup/${kind}/${id}/restore`),
  albumDeletion: (albumId: number, signal?: AbortSignal) => get<AlbumDeletionPreview>(`/api/albums/${albumId}/deletion`, signal),
  /** The files go to the trash; `id` is what `cleanupRestoreAlbum` takes. */
  deleteAlbum: (albumId: number) => request<{ id: number; artistGone: boolean }>("DELETE", `/api/albums/${albumId}`),
  cleanupAlbums: (signal?: AbortSignal) => get<{ removed: CleanupRemovedAlbum[] }>("/api/cleanup/albums", signal),
  cleanupRestoreAlbum: (id: number) => request<{ albumId: number }>("POST", `/api/cleanup/albums/${id}/restore`),
  cleanupUndo: () => request<void>("POST", "/api/cleanup/undo"),
  cleanupEmptyTrash: () => request<void>("POST", "/api/cleanup/trash/empty"),
};
