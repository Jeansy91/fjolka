// Duplicates of the library cleanup, as the page shows them.

import type { CleanupItem, CleanupSide } from "./api/cleanup.ts";

export interface FolderPair {
  /** Folders below the library, "" for the top. */
  from: string;
  to: string;
  items: CleanupItem[];
}

export const folderOf = (path: string) => path.slice(0, Math.max(path.lastIndexOf("/"), 0));
export const fileOf = (path: string) => path.slice(path.lastIndexOf("/") + 1);

/** Groups by source and target folder of the plan, which the server matches, in the order they come. */
export function folderPairs(items: CleanupItem[]): FolderPair[] {
  const pairs = new Map<string, FolderPair>();
  for (const it of items) {
    const from = folderOf(it.detail.from);
    const to = folderOf(it.detail.to);
    const key = JSON.stringify([from, to]);
    const pair = pairs.get(key);
    if (pair) pair.items.push(it);
    else pairs.set(key, { from, to, items: [it] });
  }
  return [...pairs.values()];
}

/** "FLAC · 24 bit · 96 kHz" or "MP3 · 320 kbit/s". */
export function formatLabel(s: CleanupSide, locale: string): string {
  const num = (v: number) => new Intl.NumberFormat(locale, { maximumFractionDigits: 1 }).format(v);
  const parts = [s.format.toUpperCase()];
  if (s.lossless) {
    if (s.bitDepth > 0) parts.push(`${s.bitDepth} bit`);
    if (s.sampleRate > 0) parts.push(`${num(s.sampleRate / 1000)} kHz`);
  } else if (s.bitrate > 0) {
    parts.push(`${s.bitrate} kbit/s`);
  }
  return parts.join(" · ");
}
