// Library scan, metadata matching and the files in the artist folders.

import { request, get } from "./http";
import type { ArtworkStatus } from "./covers";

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

export default {
  scanStatus: () => get<ScanStatus>("/api/scan"),
  startScan: () => request<void>("POST", "/api/scan"),
  metadataStatus: () => get<MetadataStatus>("/api/metadata/status"),
  artistFiles: (signal?: AbortSignal) => get<ArtistFilesStatus>("/api/artistfiles", signal),
  setArtistFiles: (settings: { write: boolean; language: "de" | "en" }) => request<ArtistFilesStatus>("PUT", "/api/artistfiles/settings", settings),
  runArtistFiles: () => request<void>("POST", "/api/artistfiles/run"),
  startMatching: (retryUnmatched = false) => request<void>("POST", "/api/metadata/match", { retryUnmatched }),
};
