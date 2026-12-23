// Library cleanup.

import { request, get, qs } from "./http";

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

export default {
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
};
