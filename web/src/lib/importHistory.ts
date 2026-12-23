// Logic of the import history (admin): grouping by day, walking through the
// open covers and ticking them off. Pure, so it can be tested without a browser.
import type { CoverIssue } from "./api/covers.ts";
import type { ImportCounts, ImportReviewItem } from "./api/covers.ts";

/** The most albums one review request takes. */
export const REVIEW_CHUNK = 500;

type Ticked = { albumId: number; reviewed: boolean };

/** The local calendar day of a time, as YYYY-MM-DD. */
export function dayKey(time: string | number | Date): string {
  const d = new Date(time);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

export interface DayGroup<T> {
  key: string;
  when: "today" | "yesterday" | "earlier";
  /** Time of the group's first item. */
  date: string;
  items: T[];
}

/** Groups a list that is sorted by import time into days. */
export function groupByDay<T extends { importedAt: string }>(items: T[], now: Date = new Date()): DayGroup<T>[] {
  const today = dayKey(now);
  const yesterday = dayKey(new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1));
  const groups = new Map<string, DayGroup<T>>();
  for (const item of items) {
    const key = dayKey(item.importedAt);
    let group = groups.get(key);
    if (!group) {
      const when = key === today ? "today" : key === yesterday ? "yesterday" : "earlier";
      groups.set(key, (group = { key, when, date: item.importedAt, items: [] }));
    }
    group.items.push(item);
  }
  return [...groups.values()];
}

/** Index of the first open item after `from` (-1: from the start), or -1. */
export function nextOpen(items: Ticked[], from = -1): number {
  for (let i = from + 1; i < items.length; i++) if (!items[i].reviewed) return i;
  return -1;
}

/** Ticks or unticks the given albums; returns those that changed. */
export function setReviewed(items: Ticked[], counts: ImportCounts, albumIds: Iterable<number>, reviewed: boolean): number[] {
  const ids = new Set(albumIds);
  const changed: number[] = [];
  for (const item of items) {
    if (!ids.has(item.albumId) || item.reviewed === reviewed) continue;
    item.reviewed = reviewed;
    changed.push(item.albumId);
  }
  const delta = reviewed ? changed.length : -changed.length;
  counts.open = Math.max(0, counts.open - delta);
  counts.done = Math.max(0, counts.done + delta);
  return changed;
}

export interface ReviewResult {
  /** Accepted by the server. */
  applied: ImportReviewItem[];
  /** Cover changed meanwhile: the album stays open. */
  missed: number[];
  /** A request failed; what it and later ones contained is as before. */
  failed: boolean;
}

/** Sends the ticks in chunks the server accepts. */
export async function sendReview(
  targets: ImportReviewItem[],
  reviewed: boolean,
  post: (items: ImportReviewItem[], reviewed: boolean) => Promise<{ applied: number[] }>,
): Promise<ReviewResult> {
  const result: ReviewResult = { applied: [], missed: [], failed: false };
  for (let i = 0; i < targets.length; i += REVIEW_CHUNK) {
    const part = targets.slice(i, i + REVIEW_CHUNK);
    try {
      const applied = new Set((await post(part, reviewed)).applied);
      for (const t of part) {
        if (applied.has(t.albumId)) result.applied.push(t);
        else result.missed.push(t.albumId);
      }
    } catch {
      result.failed = true;
      break;
    }
  }
  return result;
}

/**
 * Undoes the optimistic state where the server didn't follow: missed albums
 * are open, albums of a failed request are as before.
 */
export function settleReview(
  items: Ticked[],
  counts: ImportCounts,
  changed: number[],
  reviewed: boolean,
  result: ReviewResult,
): void {
  const done = new Set(result.applied.map((t) => t.albumId));
  const missed = new Set(result.missed);
  setReviewed(items, counts, missed, false);
  setReviewed(items, counts, changed.filter((id) => !done.has(id) && !missed.has(id)), !reviewed);
}

/** The finding to show on a tile: the first problem, else the first hint. */
export const worstIssue = (issues: CoverIssue[]): CoverIssue | undefined => issues.find((i) => i.severity === "problem") ?? issues[0];
