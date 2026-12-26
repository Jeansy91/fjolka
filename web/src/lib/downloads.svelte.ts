// What the Android app keeps on the phone, and whether it is offline
// (docs/android.md, "Offline"). In a browser and with an older app nothing
// arrives here, `available` stays false and no request is treated differently.
import { ApiError, setRequestObserver } from "./api/http";
import type { PlayReport } from "./api";
import type { DownloadItem, DownloadKind, NativeDownloadedSongs, NativeDownloadProgress, NativeDownloads, Notice } from "./player/nativeBridge";
import type { Quality } from "./stream.svelte";
import { toast } from "./toast.svelte";
import { m } from "./paraglide/messages.js";

// At most one `check` in this time.
const CHECK_MS = 5000;
// Changes of a downloaded collection are told to the app once they settle.
const REFRESH_MS = 2000;
// Changes nobody asked for by tapping: they fail without a word.
const BACKGROUND = /^\/api\/(plays|playback|tracks\/lookup|auth)\b/;

export type DownloadState = "loading" | "done" | "failed";

/** How far a kept collection is. */
export function downloadState(item: DownloadItem, status: NativeDownloads["status"]): DownloadState {
  if (item.failed > 0 && item.done + item.failed >= item.songs) return "failed";
  // Without a number of songs the app may still be asking the server.
  return item.done >= item.songs && (item.songs > 0 || status === "idle") ? "done" : "loading";
}

class Downloads {
  /** The app offers downloads. */
  available = $state(false);
  /** The app answers instead of the server; known from the sign-in on. */
  offline = $state(false);
  items = $state.raw<DownloadItem[]>([]);
  quality = $state<Quality>("max");
  wifiOnly = $state(true);
  /** "Offline mode" is on. */
  forced = $state(false);
  status = $state<NativeDownloads["status"]>("idle");
  reason = $state<NativeDownloads["reason"]>(null);
  bytes = $state(0);
  free = $state(0);
  others = $state(0);
  /** What is coming in right now; null if the app doesn't say. */
  progress = $state.raw<Omit<NativeDownloadProgress, "type"> | null>(null);
  private songs = $state.raw<ReadonlySet<number>>(new Set());

  private send: ((notice: Notice) => void) | null = null;
  private checked = -CHECK_MS;
  private refreshTimer: ReturnType<typeof setTimeout> | undefined;

  constructor() {
    setRequestObserver({
      unreachable: () => {
        if (!this.send || Date.now() - this.checked < CHECK_MS) return;
        this.checked = Date.now();
        this.check();
      },
      refused: (path) => {
        // The server says "offline" too, about its online lookups.
        if (this.offline && !BACKGROUND.test(path)) toast.insist(m.off_needs_server());
      },
      changed: (path) => this.changed(path),
    });
  }

  /** The page runs in the app: how to reach it. */
  connect(send: (notice: Notice) => void) {
    this.send = send;
  }

  /** The player was emptied: the app says it all again after `hello`. */
  reset() {
    clearTimeout(this.refreshTimer);
    this.available = false;
    this.items = [];
    this.songs = new Set();
    this.progress = null;
  }

  receive(message: NativeDownloads | NativeDownloadedSongs | NativeDownloadProgress) {
    if (message.type === "downloadProgress") {
      this.progress = { active: message.active, bytes: message.bytes, speed: message.speed };
      return;
    }
    if (message.type === "downloadedSongs") {
      const songs = new Set(message.all ?? this.songs);
      for (const id of message.added) songs.add(id);
      for (const id of message.removed) songs.delete(id);
      this.songs = songs;
      return;
    }
    this.available = true;
    this.items = message.items;
    this.quality = message.quality;
    this.wifiOnly = message.wifiOnly;
    this.forced = message.forced;
    this.offline = message.offline;
    this.status = message.status;
    if (message.status !== "running") this.progress = null;
    this.reason = message.reason;
    this.bytes = message.bytes;
    this.free = message.free;
    this.others = message.others;
  }

  /** Whether this song is on the phone. */
  has(trackId: number): boolean {
    return this.songs.has(trackId);
  }

  item(kind: DownloadKind, id: number): DownloadItem | undefined {
    return this.items.find((i) => i.kind === kind && i.id === id);
  }

  /** Whether all of a collection is on the phone. */
  complete(kind: DownloadKind, id: number): boolean {
    const item = this.item(kind, id);
    return !!item && downloadState(item, this.status) === "done";
  }

  /** Keep a collection on the phone, or delete it. */
  set(kind: DownloadKind, id: number, on: boolean) {
    this.send?.({ type: "download", kind, id, on });
  }

  refresh() {
    this.send?.({ type: "downloads", action: "refresh" });
  }

  retry() {
    this.send?.({ type: "downloads", action: "retry" });
  }

  clear() {
    this.send?.({ type: "downloads", action: "clear" });
  }

  clearOthers() {
    this.send?.({ type: "downloads", action: "clearOthers" });
  }

  setSettings(changes: { quality?: Quality; wifiOnly?: boolean; offline?: boolean }) {
    // Shown right away; the app's answer has the last word.
    if (changes.quality !== undefined) this.quality = changes.quality;
    if (changes.wifiOnly !== undefined) this.wifiOnly = changes.wifiOnly;
    if (changes.offline !== undefined) this.forced = changes.offline;
    this.send?.({ type: "downloadSettings", ...changes });
  }

  /** Look whether the server is there. */
  check() {
    this.send?.({ type: "check" });
  }

  /** A play report failed: without a connection the app sends it later. */
  unsent(play: PlayReport, error: unknown) {
    const offline = error instanceof TypeError || (error instanceof ApiError && error.code === "offline");
    if (offline) this.send?.({ type: "report", body: play });
  }

  // The page changed something a kept collection shows.
  private changed(path: string) {
    const [, , area, id] = path.split(/[/?]/);
    const kinds: Record<string, DownloadKind> = { albums: "album", playlists: "playlist", themes: "theme" };
    const touched =
      area === "likes"
        ? !!this.item("liked", 0)
        : // An import changes playlists we can't tell from the address.
          area === "playlist-import"
          ? this.items.some((i) => i.kind === "playlist")
          : area in kinds && !!this.item(kinds[area], Number(id));
    if (!touched) return;
    clearTimeout(this.refreshTimer);
    this.refreshTimer = setTimeout(() => this.refresh(), REFRESH_MS);
  }
}

export const downloads = new Downloads();
