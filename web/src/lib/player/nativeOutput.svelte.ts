// The Android app's native player, in the place of this device's <audio>
// element. It owns the queue and plays on without the page: the page sends a
// window of its queue and what the listener does, and mirrors the app's state
// (docs/android.md).
import { untrack } from "svelte";
import type { Track } from "../api";
import { discoveryRange } from "../discoveryRange.svelte";
import { likes, type Rating } from "../likes.svelte";
import { downloads } from "../downloads.svelte";
import { songCache } from "../songCache.svelte";
import { streaming } from "../stream.svelte";
import { NativeBridge, type BluetoothOutput, type FoundDevice, type FromApp, type NativeApp, type NativeAppInfo, type NativeError, type NativePlay, type NativeRadio, type NativeSettings, type NativeState, type UpdateAction } from "./nativeBridge";
import { pageTheme, watchTheme } from "./nativeTheme";
import { nearWindowEnd, windowStart, type DeviceOutput } from "./output";
import type { PlayQueue } from "./queue.svelte";

// Queue edits go to the app a moment after they are made.
const QUEUE_MS = 200;
// The app takes this many songs, from at most this many before the current one.
const QUEUE_MAX = 1000;
const QUEUE_BEFORE = 100;
// How long the app may take to say what it plays before the page goes on without.
const HELLO_MS = 1500;
// The app's device search takes about 4 s; without a last word it counts as over.
const SEARCH_MS = 8000;

/** What the output needs of the player. */
export interface NativeHost {
  queue: Readonly<Pick<PlayQueue, "tracks" | "keys" | "index" | "shuffled" | "original">>;
  context(): string;
  radio(): NativeRadio | null;
  position(): number;
  play(): NativePlay;
  /** What was just asked of the app is shown right away. */
  intend(play: boolean): void;
  /** A current state of the app's player. */
  state(state: NativeState): void;
  failed(error: NativeError): void;
}

export class NativeOutput implements DeviceOutput {
  readonly airplayAvailable = false;
  readonly airplayActive = false;
  deviceVolume = 1;
  /** Whether music starts by itself in the car; null until the app has said (an older one never does). */
  carAutoplay = $state<boolean | null>(null);
  /** The app and its updates; null until it has said (an older one never does). */
  appInfo = $state<NativeAppInfo | null>(null);
  /** The connected Bluetooth audio devices; null until the app has said (an older one never does). */
  bluetooth = $state<BluetoothOutput[] | null>(null);

  private bridge: NativeBridge;
  private host: NativeHost;
  // Signed in and not reset since; only then does the app's state count.
  private greeted = false;
  // The keys of the queue the app has, and what else was said about it.
  private sent: number[] = [];
  private about = "";
  private queueTimer: ReturnType<typeof setTimeout> | undefined;
  private helloTimer: ReturnType<typeof setTimeout> | undefined;
  private answered: ((state: NativeState | null) => void) | null = null;
  private settings = "";
  // Per song, the rating the app's track last carried, and the one it was told since.
  private ratings = new Map<number, { has?: string; told?: string }>();
  private echoTimer: ReturnType<typeof setTimeout> | undefined;
  private searching: ((devices: FoundDevice[] | null, done: boolean) => void) | null = null;
  private searchTimer: ReturnType<typeof setTimeout> | undefined;

  constructor(app: NativeApp, host: NativeHost) {
    this.host = host;
    this.bridge = new NativeBridge(app, (message) => this.receive(message));
    downloads.connect((notice) => this.bridge.send(notice));
    songCache.connect((notice) => this.bridge.send(notice));
    try {
      const v = localStorage.getItem("fjolka.volume");
      if (v !== null && Number(v) >= 0 && Number(v) <= 1) this.deviceVolume = Number(v);
    } catch {
      /* ignore */
    }
    likes.onRated = (id, rating) => this.rated(id, rating);
    this.sendTheme();
    watchTheme(() => this.sendTheme());
    $effect.root(() => {
      $effect(() => {
        const now = this.readSettings();
        untrack(() => this.sendSettings(now));
      });
    });
  }

  // The session.

  /** Someone signed in. `answered` gets the app's first state, or null if none comes. */
  hello(userId: number, answered: (state: NativeState | null) => void) {
    this.greeted = true;
    this.sent = [];
    this.answered = answered;
    const settings = this.readSettings();
    this.settings = JSON.stringify(settings);
    this.bridge.send({ type: "hello", v: 1, userId, ...settings });
    this.bridge.send({ type: "volume", volume: this.deviceVolume });
    this.sendTheme();
    clearTimeout(this.helloTimer);
    this.helloTimer = setTimeout(() => this.answer(null), HELLO_MS);
  }

  /** The player was emptied: nothing the app says counts until the next `hello`. */
  detach() {
    this.greeted = false;
    this.answered = null;
    this.carAutoplay = null;
    this.appInfo = null;
    this.bluetooth = null;
    this.ratings.clear();
    clearTimeout(this.echoTimer);
    this.searched(null, true);
    downloads.reset();
    songCache.reset();
    clearTimeout(this.helloTimer);
    clearTimeout(this.queueTimer);
  }

  private answer(state: NativeState | null) {
    clearTimeout(this.helloTimer);
    const answered = this.answered;
    this.answered = null;
    answered?.(state);
  }

  private receive(message: FromApp) {
    if (!this.greeted) return;
    if (message.type === "error") return this.host.failed(message);
    if (message.type === "downloads" || message.type === "downloadedSongs" || message.type === "downloadProgress") return downloads.receive(message);
    if (message.type === "cache") return songCache.receive(message);
    if (message.type === "castDevices") return this.searched(message.devices, message.done);
    if (message.type === "audioOutputs") {
      this.bluetooth = message.bluetooth;
      return;
    }
    if (message.type === "app") {
      this.appInfo = message;
      return;
    }
    // Not about the queue, so it counts even from an outdated state.
    if (message.carAutoplay !== undefined) this.carAutoplay = message.carAutoplay;
    if (!this.bridge.isCurrent(message.ack)) return;
    if (message.queue) this.learnRatings(message.queue.tracks);
    if (!this.answered) return this.host.state(message);
    // A song without the queue was sent before the app heard `hello`.
    if (message.queue || message.key === null) this.answer(message);
  }

  // Devices on the phone's network.

  get canSearchCast(): boolean {
    return !!this.appInfo?.castSearch;
  }

  /**
   * Lets the app look for Chromecasts; `found` hears what there is until `done`.
   * Its list is null if the app didn't say. False if the app can't search.
   */
  searchCast(found: (devices: FoundDevice[] | null, done: boolean) => void): boolean {
    if (!this.greeted || !this.canSearchCast) return false;
    this.searching = found;
    clearTimeout(this.searchTimer);
    this.searchTimer = setTimeout(() => this.searched(null, true), SEARCH_MS);
    this.bridge.send({ type: "castSearch" });
    return true;
  }

  private searched(devices: FoundDevice[] | null, done: boolean) {
    const found = this.searching;
    if (done) {
      this.searching = null;
      clearTimeout(this.searchTimer);
    }
    found?.(devices, done);
  }

  // Where the phone's sound goes.

  /** Open Android's output switcher. */
  chooseOutput() {
    this.bridge.send({ type: "outputPicker" });
  }

  private readSettings(): NativeSettings {
    return { quality: streaming.quality, transcode: streaming.available, range: discoveryRange.value };
  }

  private sendSettings(settings: NativeSettings) {
    const json = JSON.stringify(settings);
    if (!this.greeted || json === this.settings) return;
    this.settings = json;
    this.bridge.send({ type: "settings", ...settings });
  }

  private sendTheme() {
    const theme = pageTheme();
    if (theme) this.bridge.send({ type: "theme", ...theme });
  }

  // Ratings. The app can rate too (in the car) and then sends its queue with
  // the changed songs.

  private rated(id: number, rating: Rating) {
    if (!this.greeted) return;
    const known = this.ratings.get(id);
    this.ratings.set(id, { has: known?.has, told: ratingKey(rating) });
    this.bridge.send({ type: "rated", id, ...rating });
    // Its queue then shows whether it took the rating, so that a later change in
    // the car is seen. A moment later: what the rating does to the queue goes first.
    clearTimeout(this.echoTimer);
    this.echoTimer = setTimeout(() => {
      this.flush();
      this.sync();
    }, QUEUE_MS);
  }

  // A value the app's track didn't have before is newer than this session's.
  // One it had already says nothing: an older app doesn't know what it was told.
  private learnRatings(tracks: Track[]) {
    for (const t of tracks) {
      const rating = { liked: t.liked, disliked: !!t.disliked };
      const has = ratingKey(rating);
      const known = this.ratings.get(t.id);
      if (known?.has === has) continue;
      this.ratings.set(t.id, { has });
      // What it was told and now has is no news; a song new to it was just looked up.
      if (known?.told === has) continue;
      if (known || likes.overridden(t.id)) likes.learn(t.id, rating);
    }
  }

  // What the listener does.

  setAutoUpdate(autoUpdate: boolean) {
    if (this.appInfo) this.appInfo = { ...this.appInfo, autoUpdate };
    this.bridge.send({ type: "app", autoUpdate });
  }

  update(action: UpdateAction) {
    this.bridge.send({ type: "update", action });
  }

  setCarAutoplay(autoplay: boolean) {
    this.carAutoplay = autoplay;
    this.bridge.send({ type: "car", autoplay });
  }

  load(_track: Track, start: number, play: boolean) {
    this.host.intend(play);
    const at = { position: start, play, ...this.host.play() };
    if (this.outdated()) return this.sendQueue(at);
    // Any edit still waiting turned out to change nothing.
    clearTimeout(this.queueTimer);
    this.bridge.command({ type: "jump", key: this.currentKey, ...at });
  }

  play() {
    // The app dropped the queue meanwhile: give it back.
    if (!this.sent.includes(this.currentKey)) return this.load(this.host.queue.tracks[this.host.queue.index], this.host.position(), true);
    this.flush();
    this.host.intend(true);
    this.bridge.command({ type: "play" });
  }

  pause() {
    this.flush();
    this.host.intend(false);
    this.bridge.command({ type: "pause" });
  }

  seek(seconds: number) {
    // Without the queue the position goes along with the next `play`.
    if (!this.sent.includes(this.currentKey)) return;
    this.flush();
    this.bridge.command({ type: "seek", position: seconds });
  }

  setVolume(volume: number) {
    this.deviceVolume = volume;
    this.bridge.send({ type: "volume", volume });
    try {
      localStorage.setItem("fjolka.volume", String(volume));
    } catch {
      /* ignore */
    }
  }

  restoreVolume(): number {
    this.bridge.send({ type: "volume", volume: this.deviceVolume });
    return this.deviceVolume;
  }

  /** Stop the app's player; `forget` when signing out. */
  silence(forget = false) {
    clearTimeout(this.queueTimer);
    this.sent = [];
    if (this.greeted) this.bridge.command({ type: "stop", forget });
  }

  reset() {
    this.sent = [];
  }

  // Only a browser needs these.
  unlock() {}
  showAirplayPicker() {}

  // The queue.

  private get currentKey(): number {
    return this.host.queue.keys[this.host.queue.index];
  }

  /** The keys of the queue the app has. */
  get sentKeys(): readonly number[] {
    return this.sent;
  }

  /** The player took the app's queue: nothing to send. */
  adopted(keys: number[]) {
    clearTimeout(this.queueTimer);
    this.sent = [...keys];
    this.about = this.describe();
  }

  /** Ask for the app's queue, e.g. after it named a song we don't have. */
  sync() {
    this.bridge.send({ type: "sync" });
  }

  /** The app no longer has a queue. */
  dropped() {
    this.sent = [];
  }

  /** Send an edit a moment later. */
  queueChanged() {
    if (!this.sent.length) return;
    clearTimeout(this.queueTimer);
    this.queueTimer = setTimeout(() => this.flush(), QUEUE_MS);
  }

  /** Near the end of a very long queue's window: send the next part. */
  followWindow() {
    const { keys, index } = this.host.queue;
    if (nearWindowEnd(this.sent.indexOf(keys[index]), this.sent, keys, QUEUE_BEFORE)) this.flush();
  }

  /** Send an edit that is still waiting. */
  flush() {
    clearTimeout(this.queueTimer);
    if (this.sent.length && this.host.queue.keys[this.host.queue.index] !== undefined && this.outdated()) this.sendQueue();
  }

  // Whether the app's queue is no longer a part of ours that will do.
  private outdated(): boolean {
    const { keys, index } = this.host.queue;
    const sent = this.sent;
    const from = keys.indexOf(sent[0]);
    const at = sent.indexOf(keys[index]);
    if (from < 0 || at < 0 || this.about !== this.describe()) return true;
    if (sent.some((k, i) => keys[from + i] !== k)) return true;
    // Songs were added that there is room for, or the window has to move on.
    return (sent.length < QUEUE_MAX && sent.at(-1) !== keys.at(-1)) || nearWindowEnd(at, sent, keys, QUEUE_BEFORE);
  }

  private describe(): string {
    return JSON.stringify([this.host.context(), this.host.radio(), this.host.queue.shuffled]);
  }

  // With the rating as it is now, which the app then has.
  private outgoing(t: Track): Track {
    const track = likes.rated(t);
    this.ratings.set(t.id, { has: ratingKey({ liked: track.liked, disliked: !!track.disliked }) });
    return track;
  }

  private sendQueue(start?: { position: number; play: boolean } & NativePlay) {
    clearTimeout(this.queueTimer);
    const { tracks, keys, index } = this.host.queue;
    const from = windowStart(index, tracks.length, QUEUE_MAX, QUEUE_BEFORE);
    this.sent = keys.slice(from, from + QUEUE_MAX);
    this.about = this.describe();
    const inWindow = new Set(this.sent);
    this.bridge.command({
      type: "queue",
      tracks: tracks.slice(from, from + QUEUE_MAX).map((t) => this.outgoing(t)),
      keys: this.sent,
      index: index - from,
      context: this.host.context(),
      radio: this.host.radio(),
      original: this.host.queue.original?.filter((k) => inWindow.has(k)) ?? null,
      ...start,
    });
  }
}

const ratingKey = (r: Rating) => `${r.liked} ${r.disliked}`;
