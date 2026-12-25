// Duplicates of the library cleanup, as the page shows them.

import type { CleanupDuplicate, CleanupItem, CleanupSide } from "./api/cleanup.ts";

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

export interface PathSegment {
  name: string;
  differs: boolean;
}

/**
 * The segments of two folders, marking those the other one does not have at
 * that place. The longest common sequence is taken as equal, so that an
 * additional folder does not mark everything after it.
 */
export function diffFolders(a: string, b: string): [PathSegment[], PathSegment[]] {
  const split = (folder: string) => (folder ? folder.split("/").map((name) => ({ name, differs: true })) : []);
  const x = split(a);
  const y = split(b);
  // len[i][j] is the length of the longest common sequence of x from i and y from j.
  const len = Array.from({ length: x.length + 1 }, () => new Array<number>(y.length + 1).fill(0));
  for (let i = x.length - 1; i >= 0; i--) {
    for (let j = y.length - 1; j >= 0; j--) {
      len[i][j] = x[i].name === y[j].name ? len[i + 1][j + 1] + 1 : Math.max(len[i + 1][j], len[i][j + 1]);
    }
  }
  for (let i = 0, j = 0; i < x.length && j < y.length; ) {
    if (x[i].name === y[j].name) x[i++].differs = y[j++].differs = false;
    else if (len[i + 1][j] >= len[i][j + 1]) i++;
    else j++;
  }
  return [x, y];
}

/**
 * Whether neither file is the better one: same format and length, and for lossy
 * files a bit rate within 16 kbit/s (averages of one quality wobble), for
 * lossless ones the same bit depth and sample rate.
 */
export function sameQuality(d: Pick<CleanupDuplicate, "source" | "target" | "lengthDiffers">): boolean {
  const { source: a, target: b } = d;
  if (d.lengthDiffers || a.format.toLowerCase() !== b.format.toLowerCase() || a.lossless !== b.lossless) return false;
  if (a.lossless) return a.bitDepth === b.bitDepth && a.sampleRate === b.sampleRate;
  return a.bitrate > 0 && b.bitrate > 0 && Math.abs(a.bitrate - b.bitrate) <= 16;
}
