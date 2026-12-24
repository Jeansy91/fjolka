// The Android app's song cache: songs it keeps by itself to play them without
// loading, apart from the downloads (docs/android.md, "Offline"). In a browser
// and with an older app nothing arrives here and `available` stays false.
import type { NativeCache, Notice } from "./player/nativeBridge";

class SongCache {
  /** The app has a cache. */
  available = $state(false);
  /** How much room it may take in bytes; 0 is off. */
  limit = $state(0);
  bytes = $state(0);
  songs = $state(0);
  /** Also loads ahead over mobile data. */
  mobile = $state(false);
  /** Loads recently played playlists ahead. */
  playlists = $state(false);

  private send: ((notice: Notice) => void) | null = null;

  /** The page runs in the app: how to reach it. */
  connect(send: (notice: Notice) => void) {
    this.send = send;
  }

  /** The player was emptied: the app says it all again after `hello`. */
  reset() {
    this.available = false;
    this.limit = 0;
    this.bytes = 0;
    this.songs = 0;
  }

  receive(message: NativeCache) {
    this.available = true;
    this.limit = message.limit;
    this.bytes = message.bytes;
    this.songs = message.songs;
    this.mobile = message.mobile;
    this.playlists = message.playlists;
  }

  setSettings(changes: { limit?: number; mobile?: boolean; playlists?: boolean }) {
    // Shown right away; the app's answer has the last word.
    if (changes.limit !== undefined) this.limit = changes.limit;
    if (changes.mobile !== undefined) this.mobile = changes.mobile;
    if (changes.playlists !== undefined) this.playlists = changes.playlists;
    this.send?.({ type: "cache", ...changes });
  }

  clear() {
    this.send?.({ type: "cache", action: "clear" });
  }
}

export const songCache = new SongCache();
