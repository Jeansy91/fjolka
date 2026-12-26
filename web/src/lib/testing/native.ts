// The Android app's native player behind `window.fjolkaNative`, as
// docs/android.md describes it. It owns the queue and reports the plays it
// ends by itself; messages reach the page in a later microtask.
import type { Track } from "../api/index.ts";
import type { DownloadItem, NativeCache, NativeDownloads } from "../player/nativeBridge.ts";

/** A downloaded collection; `over` sets what a test is about. */
export function downloadItem(over: Partial<DownloadItem> = {}): DownloadItem {
  return { kind: "album", id: 1, title: "Album 1", subtitle: "", albums: [], songs: 3, done: 3, failed: 0, bytes: 1000, gone: false, ...over };
}

export interface AppQueue {
  tracks: Track[];
  keys: number[];
  context: string;
  radio: { kind: string; id: number; label: string } | null;
  original?: number[] | null;
}

export class FakeNativeApp {
  /** Everything the page sent, in order. */
  received: any[] = [];
  /** The plays the app reported itself. */
  reports: { trackId: number; startedAt: string; listenedMs: number }[] = [];
  userId: number | null = null;
  queue: AppQueue | null = null;
  index = 0;
  position = 0;
  playing = false;
  startedAt = "";
  listenedMs = 0;
  ack = 0;
  /** While off the app doesn't answer, like one that is still starting. */
  answering = true;
  /** Null: an older app that knows nothing about the car. */
  carAutoplay: boolean | null = true;
  /** What it says about itself; null: an older app that doesn't. */
  about: Record<string, unknown> | null = { version: "0.3.0", autoUpdate: true, allowed: true, status: "current" };

  /** False: an older app that ignores what the page rated. */
  rates = true;
  /** What the page looks like to it. */
  root = { dataset: { theme: "nordlicht", mode: "dark" } as Record<string, string>, lang: "en" };
  background = "rgb(16, 32, 48)";
  /** Its downloads; null: an older app that has none. */
  downloads: Omit<NativeDownloads, "type"> | null = {
    items: [],
    quality: "max",
    wifiOnly: true,
    forced: false,
    offline: false,
    status: "idle",
    reason: null,
    bytes: 0,
    free: 1_000_000,
    others: 0,
  };
  /** Its song cache; null: an older app that has none. */
  cache: Omit<NativeCache, "type"> | null = { limit: 0, bytes: 0, songs: 0, mobile: false, playlists: true };
  /** The songs on the phone. */
  songs: number[] = [];
  private observers: (() => void)[] = [];
  private page: { onmessage: ((event: { data: unknown }) => void) | null; postMessage(text: string): void } | null = null;

  /** A page loads: the object it finds. The player in the app goes on. */
  connect() {
    const page = {
      onmessage: null as ((event: { data: unknown }) => void) | null,
      postMessage: (text: string) => {
        if (this.page === page) this.handle(JSON.parse(text));
      },
    };
    return (this.page = page);
  }

  observer() {
    const observers = this.observers;
    return class {
      private changed: () => void;
      constructor(changed: () => void) {
        this.changed = changed;
      }
      observe() {
        observers.push(this.changed);
      }
    };
  }

  /** The page's theme or mode changed. */
  restyle(mode: string, background: string) {
    this.root.dataset.mode = mode;
    this.background = background;
    this.observers.forEach((changed) => changed());
  }

  /** The messages of one type. */
  got(type: string): any[] {
    return this.received.filter((m) => m.type === type);
  }

  /** The types of the messages that change playback, since `from`. */
  commands(from = 0): string[] {
    return this.received.slice(from).flatMap((m) => (m.seq === undefined ? [] : m.type));
  }

  get key(): number | null {
    return this.queue?.keys[this.index] ?? null;
  }

  get current(): Track | undefined {
    return this.queue?.tracks[this.index];
  }

  private handle(m: any) {
    this.received.push(m);
    if (m.type === "hello") {
      this.ack = 0;
      if (this.userId !== m.userId) this.queue = null;
      this.userId = m.userId;
      this.emit(true, this.carAutoplay === null ? {} : { carAutoplay: this.carAutoplay });
      this.sendAbout();
      this.sendDownloads();
      this.sendCache();
      if (this.downloads && this.answering) this.send({ type: "downloadedSongs", all: this.songs });
      return;
    }
    if (this.downloads && this.handleDownloads(m)) return;
    if (m.type === "cache" && this.cache) {
      const { type: _, action, ...settings } = m;
      return this.sendCache({ ...settings, ...(action === "clear" || settings.limit === 0 ? { bytes: 0, songs: 0 } : {}) });
    }
    if (m.type === "app") {
      this.about = { ...this.about, autoUpdate: m.autoUpdate };
      return this.sendAbout();
    }
    if (m.type === "car") this.carAutoplay = m.autoplay;
    if (m.type === "sync") return this.emit(true);
    if (m.type === "rated" && this.rates && this.queue) {
      this.queue.tracks = this.queue.tracks.map((t) => (t.id === m.id ? { ...t, liked: m.liked, disliked: m.disliked } : t));
    }
    if (m.seq === undefined) return;
    this.ack = m.seq;
    if (m.type === "queue") {
      this.queue = { tracks: m.tracks, keys: m.keys, context: m.context, radio: m.radio, original: m.original };
      this.index = m.index;
      if (m.position !== undefined) this.start(m);
    } else if (m.type === "jump") {
      this.index = this.queue!.keys.indexOf(m.key);
      if (this.index < 0) throw new Error(`jump to a key the app doesn't have: ${m.key}`);
      this.start(m);
    } else if (m.type === "play") this.playing = !!this.queue;
    else if (m.type === "pause") this.playing = false;
    else if (m.type === "seek") this.position = m.position;
    else if (m.type === "stop") {
      this.queue = null;
      this.playing = false;
    }
    this.emit();
  }

  /** The `downloads` message, with `change` applied. */
  sendDownloads(change: Partial<Omit<NativeDownloads, "type">> = {}) {
    if (!this.downloads || !this.answering) return;
    this.downloads = { ...this.downloads, ...change };
    this.send({ type: "downloads", ...this.downloads });
  }

  /** The `cache` message, with `change` applied. */
  sendCache(change: Partial<Omit<NativeCache, "type">> = {}) {
    if (!this.cache || !this.answering) return;
    this.cache = { ...this.cache, ...change };
    this.send({ type: "cache", ...this.cache });
  }

  private handleDownloads(m: any): boolean {
    const state = this.downloads!;
    if (m.type === "download") {
      const rest = state.items.filter((i) => i.kind !== m.kind || i.id !== m.id);
      this.sendDownloads({ items: m.on ? [...rest, downloadItem({ kind: m.kind, id: m.id, done: 0 })] : rest });
    } else if (m.type === "downloads") {
      if (m.action === "clear") this.sendDownloads({ items: [], bytes: 0 });
      if (m.action === "clearOthers") this.sendDownloads({ others: 0 });
    } else if (m.type === "downloadSettings") {
      this.sendDownloads({
        quality: m.quality ?? state.quality,
        wifiOnly: m.wifiOnly ?? state.wifiOnly,
        forced: m.offline ?? state.forced,
        offline: m.offline ?? state.offline,
      });
    } else return m.type === "report" || m.type === "check";
    return true;
  }

  private start(m: any) {
    this.position = m.position;
    this.playing = m.play;
    this.startedAt = m.startedAt;
    this.listenedMs = m.listenedMs;
  }

  /** A state, with the queue if asked. */
  state(withQueue = false) {
    const track = this.current;
    return {
      type: "state",
      ack: this.ack,
      key: this.key,
      index: this.index,
      position: this.position,
      duration: track ? track.durationMs / 1000 : 0,
      playing: this.playing,
      buffering: false,
      startedAt: this.startedAt,
      listenedMs: this.listenedMs,
      ...(withQueue && this.queue ? { queue: structuredClone(this.queue) } : {}),
    };
  }

  /** The `app` message, with `change` applied. */
  sendAbout(change: Record<string, unknown> = {}) {
    if (!this.about || !this.answering) return;
    this.about = { ...this.about, ...change };
    this.send({ type: "app", ...this.about });
  }

  emit(withQueue = false, more: object = {}) {
    if (this.answering) this.send({ ...this.state(withQueue), ...more });
  }

  send(message: unknown) {
    const page = this.page;
    const data = JSON.stringify(message);
    queueMicrotask(() => page?.onmessage?.({ data }));
  }

  // What happens without the page.

  /** The song plays on for `seconds`. */
  listen(seconds: number) {
    this.position += seconds;
    this.listenedMs += seconds * 1000;
    this.emit();
  }

  private report() {
    if (this.current && this.listenedMs >= 1000) this.reports.push({ trackId: this.current.id, startedAt: this.startedAt, listenedMs: this.listenedMs });
  }

  private fresh() {
    this.position = 0;
    this.listenedMs = 0;
    this.startedAt = new Date().toISOString();
  }

  /** The song ended, or a button of the lock screen was pressed. */
  skip(to = this.index + 1) {
    this.report();
    this.index = to;
    this.fresh();
    this.emit();
  }

  /** The car chose something else. */
  fromCar(tracks: Track[], context: string, radio: AppQueue["radio"] = null) {
    this.report();
    this.queue = { tracks, keys: tracks.map((_, i) => 1000 + i), context, radio };
    this.index = 0;
    this.playing = true;
    this.fresh();
    this.emit(true);
  }

  /** The car's shuffle button: mix what follows, or restore the original order around the current song. */
  shuffle() {
    const queue = this.queue!;
    const key = this.key!;
    const byKey = new Map(queue.keys.map((k, i) => [k, queue.tracks[i]]));
    let keys: number[];
    if (queue.original) {
      keys = queue.original;
      queue.original = null;
    } else {
      queue.original = [...queue.keys];
      // Reversed is as random as a test needs.
      keys = [...queue.keys.slice(0, this.index + 1), ...queue.keys.slice(this.index + 1).reverse()];
    }
    queue.keys = keys;
    queue.tracks = keys.map((k) => byKey.get(k)!);
    this.index = keys.indexOf(key);
    this.emit(true);
  }

  /** The app refilled a radio itself. */
  refill(tracks: Track[]) {
    const queue = this.queue!;
    for (const t of tracks) {
      queue.keys.push(Math.max(...queue.keys) + 1);
      queue.tracks.push(t);
    }
    this.emit(true);
  }
}
