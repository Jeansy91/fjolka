// The parts of a browser the player talks to, as far as it uses them. Events of
// the audio element arrive in a later microtask, like in a browser.

export class FakeStorage {
  map = new Map<string, string>();
  /** Every write, in order. */
  writes: string[] = [];
  getItem(key: string): string | null {
    return this.map.get(key) ?? null;
  }
  setItem(key: string, value: string) {
    this.writes.push(key);
    this.map.set(key, String(value));
  }
  removeItem(key: string) {
    this.map.delete(key);
  }
  json(key: string): any {
    return JSON.parse(this.map.get(key) ?? "null");
  }
}

export class FakeAudio extends EventTarget {
  /** File formats (by MIME type) the browser can play; change before a page opens. */
  static playable = new Set<string>();
  static all: FakeAudio[] = [];

  preload = "";
  volume = 1;
  paused = true;
  ended = false;
  error: { code: number } | null = null;
  currentTime = 0;
  duration = NaN;
  /** 0 with a new source; 3 and up once it can play on. */
  readyState = 0;
  /** 2 while it loads, 1 once it has buffered all it wants. */
  networkState = 2;
  /** Ranges of a live transcode that have arrived, as [start, end]. */
  buffered_: [number, number][] = [];
  /** Name of the error play() rejects with, e.g. "NotAllowedError". */
  refuse: string | null = null;
  /** Calls, to tell what the player asked for. */
  calls: string[] = [];
  private attributes = new Map<string, string>();

  constructor() {
    super();
    FakeAudio.all.push(this);
  }

  canPlayType(mime: string): string {
    return FakeAudio.playable.has(mime) ? "probably" : "";
  }
  setAttribute(name: string, value: string) {
    this.attributes.set(name, value);
  }
  getAttribute(name: string): string | null {
    return this.attributes.get(name) ?? null;
  }
  removeAttribute(name: string) {
    this.attributes.delete(name);
  }
  get src(): string {
    return this.getAttribute("src") ?? "";
  }
  set src(url: string) {
    this.setAttribute("src", url);
    this.reset();
  }
  get buffered() {
    return this.seekable;
  }
  get seekable() {
    const ranges = this.buffered_;
    return { length: ranges.length, start: (i: number) => ranges[i][0], end: (i: number) => ranges[i][1] };
  }
  load() {
    this.calls.push("load");
    this.reset();
  }
  private reset() {
    this.paused = true;
    this.ended = false;
    this.error = null;
    this.currentTime = 0;
    this.duration = NaN;
    this.readyState = 0;
    this.networkState = 2;
    this.buffered_ = [];
  }
  play(): Promise<void> {
    this.calls.push("play");
    if (this.refuse) return Promise.reject(Object.assign(new Error(this.refuse), { name: this.refuse }));
    if (this.paused) {
      this.paused = false;
      this.emit("play");
    }
    return Promise.resolve();
  }
  pause() {
    this.calls.push("pause");
    if (this.paused) return;
    this.paused = true;
    this.emit("pause");
  }
  emit(type: string, fields: Record<string, unknown> = {}) {
    queueMicrotask(() => this.dispatchEvent(Object.assign(new Event(type), fields)));
  }

  /** Playback runs on to `seconds` (of the media), with a timeupdate about every second. */
  playTo(seconds: number) {
    while (this.currentTime < seconds) {
      this.currentTime = Math.min(seconds, this.currentTime + 1);
      this.dispatchEvent(new Event("timeupdate"));
    }
  }
  /** The media played to its end. */
  finish() {
    this.paused = this.ended = true;
    this.emit("pause");
    this.emit("ended");
  }
  /** The browser can't play the source. */
  fail() {
    this.error = { code: 4 };
    this.emit("error");
  }
}

export class FakeMediaSession {
  metadata: any = null;
  handlers = new Map<string, (details?: any) => void>();
  setActionHandler(action: string, handler: (details?: any) => void) {
    this.handlers.set(action, handler);
  }
  press(action: string, details: Record<string, unknown> = {}) {
    this.handlers.get(action)!({ action, ...details });
  }
}

/** Web Locks of one browser, as far as the player uses them: one holder per name. */
export class FakeLocks {
  private held = new Map<string, (reason: Error) => void>();

  request(name: string, options: { steal?: boolean; ifAvailable?: boolean }, callback: (lock: object | null) => unknown): Promise<unknown> {
    if (this.held.has(name)) {
      if (options.ifAvailable) return Promise.resolve().then(() => callback(null));
      // The player only ever steals or asks without waiting.
      this.held.get(name)!(Object.assign(new Error("stolen"), { name: "AbortError" }));
    }
    return new Promise((resolve, reject) => {
      this.held.set(name, reject);
      queueMicrotask(async () => {
        await callback({ name });
        if (this.held.get(name) === reject) this.held.delete(name);
        resolve(undefined);
      });
    });
  }

  /** Another tab takes the lock and keeps it. */
  steal(name: string) {
    this.request(name, { steal: true }, () => new Promise(() => {})).catch(() => {});
  }
}

export class FakeMediaMetadata {
  constructor(init: Record<string, unknown>) {
    Object.assign(this, init);
  }
}

export class FakeElement {
  tagName: string;
  constructor(tagName = "DIV") {
    this.tagName = tagName;
  }
}

export function setGlobal(name: string, value: unknown) {
  Object.defineProperty(globalThis, name, { value, configurable: true, writable: true });
}
