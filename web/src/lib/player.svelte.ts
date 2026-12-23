// The audio player. The <audio> element lives outside the component tree,
// so playback survives navigation and language switches.
import { api, ApiError, coverUrl, type CastLast, type CastSession, type RadioKind, type RadioReason, type Track } from "./api";
import { discoveryRange } from "./discoveryRange.svelte";
import { cast, type CastRunning } from "./cast.svelte";
import { covers } from "./covers.svelte";
import { serverCast } from "./serverCast.svelte";
import { streaming } from "./stream.svelte";
import { toast } from "./toast.svelte";
import { m } from "./paraglide/messages.js";
import { permutation, shuffleTracks, spread } from "./shuffle";
import { clearPlayback, loadPlayback, saveProgress, saveQueue, PLAYBACK_VERSION, type PlaybackState, type ProgressState, type QueueState } from "./playbackState";

// A play shorter than this isn't reported (accidental clicks).
const MIN_REPORT_MS = 1000;

// A radio fetches its next batch when this many songs or fewer are left.
const RADIO_REFILL_AT = 5;
// How many song IDs a radio request excludes (the server accepts 500).
const RADIO_EXCLUDE_MAX = 500;

// After this many songs in a row that don't play, stop trying.
const MAX_FAILURES = 5;
// The queue is stored a moment after it changes, the position this often while playing.
const SAVE_QUEUE_MS = 300;
const SAVE_PROGRESS_MS = 5000;
// How long a restored player waits for a Cast session to come back.
const CAST_RESUME_MS = 8000;
// Only the tab that holds this lock drives the receiver.
const CAST_LOCK = "fjolka.cast";
// Set while this tab steers the server's session: after a reload it goes on
// telling the other devices what plays.
const STEERING = "fjolka.steering";
// How long to wait for it: after a reload the old page may still be unloading.
const CAST_LOCK_WAIT_MS = 1000;
// How many song IDs one lookup takes.
const LOOKUP_MAX = 5000;
// This much of the listening history tells the shuffle what was heard lately.
const RECENT_PLAYS = 200;
// Queue edits go to the server's session a moment after they are made.
const REMOTE_QUEUE_MS = 400;
// The server takes this many songs; a longer queue is sent as a window that
// starts a bit before the current song and is moved on near its end.
const REMOTE_QUEUE_MAX = 5000;
const REMOTE_QUEUE_MARGIN = 100;
// How often the position is moved on between two readings of the session.
const REMOTE_TICK_MS = 500;

const tabStore = () => sessionStorage;
const browserStore = () => localStorage;

/** The radio that is feeding the queue. */
export interface ActiveRadio {
  kind: RadioKind;
  id: number;
  /** Shown as "Radio: <label>": the artist's name or the song's title. */
  label: string;
}

class Player {
  queue = $state<Track[]>([]);
  /** Stable ids for queue entries, parallel to `queue`; the same song can be queued twice. */
  keys = $state<number[]>([]);
  private nextKey = 1;
  index = $state(-1);
  playing = $state(false);
  currentTime = $state(0);
  duration = $state(0);
  volume = $state(1);

  /** AirPlay targets are in reach (Safari only). The sound still comes from our own audio element. */
  airplayAvailable = $state(false);
  /** The audio is playing on an AirPlay target right now. */
  airplayActive = $state(false);
  /** The server plays on a Chromecast and this tab controls it (see serverCast). */
  remote = $state(false);
  private remoteDevice = "";
  private remoteStatus: CastSession["status"] = "paused";
  // The session played while this tab watched; only then may a radio restart it.
  private remoteRan = false;
  // The keys of the queue the server has.
  private serverKeys: number[] = [];
  // The position at a moment, to count on from.
  private remoteAnchor = { position: 0, at: 0 };
  private remoteTicker: ReturnType<typeof setInterval> | undefined;
  private remoteQueueTimer: ReturnType<typeof setTimeout> | undefined;
  // The first reading of the session after signing in (or asking to join it)
  // takes it over even while something plays here.
  private joinNext = true;

  /** Whether the songs play on a Chromecast instead of this device. */
  get casting(): boolean {
    return this.remote || cast.connected;
  }

  /** The name of the device they play on; may be empty. */
  get outputName(): string {
    return this.remote ? (serverCast.session?.deviceName ?? "") : cast.deviceName;
  }

  /** Told after every save of the progress (queue changes arrive with one), for playback across devices. */
  onSave: (() => void) | null = null;

  /** Where the queue came from, e.g. "album:12"; stored with plays. */
  context = "";

  /** The queue is in random order and can be put back (see toggleShuffle). */
  shuffled = $state(false);
  // While shuffled: the queue keys in their original order.
  private order: number[] = [];
  // Queue keys in the order they were played, and those put in with "play next".
  private played: number[] = [];
  private upNextKeys = new Set<number>();
  /** Track id -> when it was last heard, so the shuffle can put it later. */
  readonly recent = new Map<number, number>();

  /** Set while a radio keeps the queue filled; null otherwise. */
  radio = $state<ActiveRadio | null>(null);
  // Why each radio song is in the queue, by queue key.
  private reasons = $state<Record<number, RadioReason>>({});
  // Songs of a playlist queue that are suggestions and not part of the playlist, by queue key.
  private suggested = $state<Record<number, RadioReason>>({});
  // Songs this radio already queued or played, oldest first.
  private radioSeen: number[] = [];
  private radioLoading = false;
  private radioDone = false;
  // Bumped whenever a radio starts or ends, so late answers are dropped.
  private radioGen = 0;

  private audio: HTMLAudioElement;
  // Listening time of the current track, counted from timeupdate deltas so
  // that seeking doesn't count as listening.
  private listenedMs = 0;
  private lastTime = 0;
  // The exact string that is reported: the server merges reports of one play by it.
  private startedAt = new Date().toISOString();
  // A transcode started with ?start= begins at `offset` seconds into the
  // track, and live transcodes can't seek past what has arrived; seeking
  // there restarts the stream at the new position.
  private offset = 0;
  private transcoded = false;
  private fellBack = false;
  // While casting the volume slider is the receiver's; this is the device's own.
  private localVolume = 1;
  // Bumped on every load on the receiver, so answers to older loads are dropped.
  private castGen = 0;
  // Wall clock of the last receiver position, to tell playing from seeking.
  private castTick = 0;
  // The receiver plays our current song (we loaded or took over its media).
  private castOwned = false;
  // The held lock, a request to take it over, and releases seen so far.
  private receiverLock: { release(): void } | null = null;
  private stealing = false;
  private releases = 0;
  // Set after a reload while the Cast session may still come back.
  private awaiting: { playing: boolean; savedAt: number; timer: ReturnType<typeof setTimeout> } | null = null;

  // Whether playback is meant to go on; `playing` says what really happens.
  private wantPlay = false;
  // Bumped with every new source, so late errors of an old one are dropped.
  private loadGen = 0;
  // The current source failed; pressing play loads it again.
  private broken = false;
  // Songs in a row that didn't play.
  private failures = 0;

  private userId: number | null = null;
  // Set once this tab played or changed something; an untouched restored state
  // must not overwrite what another tab stores for the browser.
  private owns = false;
  private queueDirty = false;
  private queueId = "";
  private saveTimer: ReturnType<typeof setTimeout> | undefined;
  private savedProgressAt = 0;
  private unloading = false;
  // Bumped when the queue is replaced, so a restore that took long gives way.
  private replaced = 0;
  private restoring = false;
  private firstRestore = true;
  private autoplaying = false;
  private unblock: (() => void) | null = null;

  constructor() {
    this.audio = new Audio();
    this.audio.preload = "auto";
    this.audio.setAttribute("x-webkit-airplay", "allow");
    try {
      const v = Number(localStorage.getItem("fjolka.volume"));
      if (Number.isFinite(v) && v >= 0 && v <= 1 && localStorage.getItem("fjolka.volume") !== null) this.volume = v;
    } catch {
      /* ignore */
    }
    this.localVolume = this.volume;
    this.audio.volume = this.volume;
    // While casting the local element is silent and its events don't count.
    this.audio.addEventListener("play", () => {
      if (this.casting) return;
      this.playing = this.wantPlay = this.owns = true;
      this.saveProgress();
    });
    this.audio.addEventListener("pause", () => {
      if (this.casting || this.unloading) return;
      this.playing = false;
      // Paused from outside (headset, system); the end and errors are not that.
      if (!this.audio.ended && !this.audio.error) this.wantPlay = false;
      this.saveProgress();
    });
    this.audio.addEventListener("timeupdate", () => {
      if (this.casting || !this.audio.getAttribute("src")) return;
      const t = this.offset + this.audio.currentTime;
      const delta = t - this.lastTime;
      if (delta > 0 && delta < 2) {
        this.listenedMs += delta * 1000;
        this.failures = 0;
      }
      this.lastTime = t;
      this.currentTime = t;
      this.saveProgressNow();
    });
    this.audio.addEventListener("seeking", () => !this.casting && (this.lastTime = this.offset + this.audio.currentTime));
    this.audio.addEventListener("durationchange", () => {
      // Live transcodes report no or a guessed duration; the library knows better.
      if (!this.casting && !this.transcoded && Number.isFinite(this.audio.duration)) this.duration = this.audio.duration;
    });
    // The browser couldn't play the original (e.g. ALAC in Chrome): try a
    // transcode once, then give the song up.
    this.audio.addEventListener("error", () => {
      if (this.casting || !this.current || !this.audio.getAttribute("src")) return;
      if (this.transcoded || this.fellBack || !streaming.available) return void this.unplayable();
      this.fellBack = true;
      this.setSource(this.currentTime, this.wantPlay, true);
    });
    this.audio.addEventListener("ended", () => {
      this.report(false);
      this.next(true);
    });
    // AirPlay (Safari): the browser tells whether targets exist and whether the sound goes to one.
    this.audio.addEventListener("webkitplaybacktargetavailabilitychanged", (e) => {
      this.airplayAvailable = (e as Event & { availability?: string }).availability === "available";
    });
    this.audio.addEventListener("webkitcurrentplaybacktargetiswirelesschanged", () => {
      this.airplayActive = !!(this.audio as HTMLAudioElement & { webkitCurrentPlaybackTargetIsWireless?: boolean }).webkitCurrentPlaybackTargetIsWireless;
    });
    cast.attach({
      connected: () => this.castConnected(),
      resumed: (info) => this.castResumed(info),
      disconnected: () => this.castDisconnected(),
      time: (t) => this.castTime(t),
      playing: (p) => {
        if (!this.castOwned) return;
        this.playing = p;
        if (p) this.wantPlay = this.owns = true;
        this.saveProgress();
      },
      finished: () => {
        if (!this.castOwned) return;
        this.report(false);
        this.next(true);
      },
      failed: () => this.castOwned && this.castFailed(),
      volume: (v) => (this.volume = v),
    });
    // Closing or reloading the tab still records what was heard and where we were.
    addEventListener("pagehide", () => {
      this.flush();
      this.unloading = true;
      this.report(true, true);
    });
    addEventListener("pageshow", () => (this.unloading = false));
    document.addEventListener("visibilitychange", () => {
      if (document.visibilityState === "hidden" && !this.unloading) this.flush();
      else if (document.visibilityState === "visible") this.retryRestore();
    });
    addEventListener("online", () => this.retryRestore());

    if ("mediaSession" in navigator) {
      const ms = navigator.mediaSession;
      ms.setActionHandler("play", () => this.play());
      ms.setActionHandler("pause", () => this.pause());
      ms.setActionHandler("previoustrack", () => this.previous());
      ms.setActionHandler("nexttrack", () => this.next());
      ms.setActionHandler("seekto", (d) => d.seekTime !== undefined && this.seek(d.seekTime));
    }
  }

  /** This tab is the one that plays for this browser. */
  get owning(): boolean {
    return this.owns;
  }

  get current(): Track | undefined {
    return this.queue[this.index];
  }

  get upNext(): Track[] {
    return this.queue.slice(this.index + 1);
  }

  /** The reason a queued song is in the radio, if a radio is active. */
  reasonAt(index: number): RadioReason | undefined {
    return this.radio ? this.reasons[this.keys[index]] : undefined;
  }

  /** Why a queued song is a suggestion between the songs of a playlist; undefined for all other songs. */
  suggestionAt(index: number): RadioReason | undefined {
    return this.suggested[this.keys[index]];
  }

  /**
   * Replace the queue and start playing at `start`. Ends a radio.
   * `suggestions` marks entries (parallel to `tracks`) that are suggestions in a playlist.
   * `original` says that `tracks` are shuffled: their indices in the order to go back to.
   */
  playTracks(tracks: Track[], start = 0, context = "", suggestions?: (RadioReason | undefined)[], options: { original?: number[] } = {}) {
    if (tracks.length === 0) return;
    this.stopRadio();
    this.startQueue(tracks, start, context);
    if (suggestions) this.keys.forEach((k, i) => suggestions[i] && (this.suggested[k] = suggestions[i]));
    if (options.original) {
      this.shuffled = true;
      this.order = options.original.map((i) => this.keys[i]);
    }
  }

  private startQueue(tracks: Track[], start: number, context: string) {
    this.report(true);
    // A copy: the queue is edited in place and must not change the caller's list.
    this.queue = [...tracks];
    this.keys = tracks.map(() => this.nextKey++);
    this.context = context;
    this.reasons = {};
    this.suggested = {};
    this.resetOrder();
    this.failures = 0;
    this.replaced++;
    // Before loading: progress must not be stored against the old queue.
    this.queueChanged();
    this.load(Math.min(Math.max(start, 0), tracks.length - 1));
  }

  private resetOrder() {
    this.shuffled = false;
    this.order = [];
    this.played = [];
    this.upNextKeys.clear();
  }

  /**
   * Start a song or artist radio and play its first batch. Resolves to false
   * when the radio has no songs. Errors are thrown (nothing changes then).
   */
  async startRadio(kind: RadioKind, id: number): Promise<boolean> {
    const gen = ++this.radioGen;
    this.replaced++;
    const batch = await api.radio({ kind, id }, { range: discoveryRange.current(), limit: 20 });
    if (gen !== this.radioGen) return true; // another playback or radio took over
    if (batch.items.length === 0) return false;
    this.stopRadio(); // a radio that was running must not refill the new queue
    this.startQueue(
      batch.items.map((i) => i.track),
      0,
      batch.context,
    );
    this.radio = { kind, id, label: (kind === "track" ? batch.seed.title : batch.seed.name) ?? batch.seed.artistName };
    this.radioSeen = batch.items.map((i) => i.track.id);
    this.radioDone = false;
    this.radioLoading = false;
    this.keys.forEach((k, i) => (this.reasons[k] = batch.items[i].reason));
    this.queueChanged();
    this.refillRadio();
    return true;
  }

  /** Leave radio mode. The queue and the current song stay as they are. */
  stopRadio() {
    if (this.radio) this.queueChanged();
    this.radioGen++;
    this.radio = null;
    this.radioSeen = [];
    this.radioLoading = false;
    this.radioDone = false;
  }

  /** Append the next batch when the queue of a radio runs low. */
  private async refillRadio() {
    const radio = this.radio;
    if (!radio || this.radioLoading || this.radioDone) return;
    if (this.queue.length - this.index - 1 > RADIO_REFILL_AT) return;
    const gen = this.radioGen;
    this.radioLoading = true;
    try {
      // Everything played or queued so far, newest last, without duplicates.
      const all = [...this.radioSeen, ...this.queue.map((t) => t.id)];
      const exclude = [...new Set(all.reverse())].reverse().slice(-RADIO_EXCLUDE_MAX);
      const batch = await api.radio(
        { kind: radio.kind, id: radio.id },
        { range: discoveryRange.current(), limit: 20, exclude, after: this.queue[this.queue.length - 1]?.id },
      );
      if (gen !== this.radioGen) return;
      if (batch.items.length === 0) {
        this.radioDone = true;
        return;
      }
      const tracks = batch.items.map((i) => i.track);
      const keys = tracks.map(() => this.nextKey++);
      this.queue.push(...tracks);
      this.keys.push(...keys);
      keys.forEach((k, i) => (this.reasons[k] = batch.items[i].reason));
      this.radioSeen.push(...tracks.map((t) => t.id));
      if (this.radioSeen.length > RADIO_EXCLUDE_MAX * 2) this.radioSeen.splice(0, this.radioSeen.length - RADIO_EXCLUDE_MAX);
      this.queueChanged();
      this.resumeRadio();
    } catch {
      // The next song change tries again.
    } finally {
      if (gen === this.radioGen) this.radioLoading = false;
    }
  }

  /** Play the songs in random order. */
  shuffle(tracks: Track[], context = "") {
    const order = shuffleTracks(tracks, { recent: this.recent });
    this.playTracks(order, 0, context, undefined, { original: permutation(tracks, order) });
  }

  /**
   * Switch random order on or off for the queue that is playing; the current
   * song plays on. A radio has no fixed order.
   */
  toggleShuffle() {
    const current = this.current;
    if (!current || this.radio) return;
    const key = this.keys[this.index];
    const byKey = new Map(this.keys.map((k, i) => [k, this.queue[i]]));
    let keys: number[];
    if (this.shuffled) {
      keys = this.order.filter((k) => byKey.has(k));
      this.order = [];
    } else {
      this.order = [...this.keys];
      // What was heard stays before the current song, "play next" right after it, everything else is mixed.
      const before = this.played.filter((k) => k !== key && byKey.has(k));
      const taken = new Set([...before, key]);
      const next = this.keys.filter((k) => !taken.has(k) && this.upNextKeys.has(k));
      for (const k of next) taken.add(k);
      const rest = this.keys
        .filter((k) => !taken.has(k))
        .map((k) => {
          const t = byKey.get(k)!;
          return { key: k, id: t.id, artist: t.artist, album: t.album };
        });
      const mix = (list: typeof rest) => shuffleTracks(list, { recent: this.recent, after: current }).map((t) => t.key);
      // Suggestions stay spread between the songs.
      keys = [
        ...before,
        key,
        ...next,
        ...spread(mix(rest.filter((t) => !this.suggested[t.key])), mix(rest.filter((t) => this.suggested[t.key]))),
      ];
    }
    this.queue = keys.map((k) => byKey.get(k)!);
    this.keys = keys;
    this.index = keys.indexOf(key);
    this.shuffled = !this.shuffled;
    this.owns = true;
    this.queueChanged();
  }

  /** Insert songs right after the current one. Starts playing if nothing is queued. */
  playNext(tracks: Track[]) {
    if (!tracks.length) return;
    if (!this.current) return this.playTracks(tracks);
    const at = this.index + 1;
    const keys = tracks.map(() => this.nextKey++);
    if (this.shuffled) this.order.splice(this.order.indexOf(this.keys[this.index]) + 1, 0, ...keys);
    for (const k of keys) this.upNextKeys.add(k);
    this.queue.splice(at, 0, ...tracks);
    this.keys.splice(at, 0, ...keys);
    this.owns = true;
    this.queueChanged();
  }

  /** Append songs to the end of the queue. Starts playing if nothing is queued. */
  enqueue(tracks: Track[]) {
    if (!tracks.length) return;
    if (!this.current) return this.playTracks(tracks);
    const keys = tracks.map(() => this.nextKey++);
    if (this.shuffled) this.order.push(...keys);
    this.queue.push(...tracks);
    this.keys.push(...keys);
    this.owns = true;
    this.queueChanged();
  }

  /** Remove an upcoming song. The current one can't be removed here. */
  remove(index: number) {
    if (index <= this.index || index >= this.queue.length) return;
    this.queue.splice(index, 1);
    this.forget(this.keys.splice(index, 1));
    this.refillRadio();
  }

  private forget(keys: number[]) {
    const gone = new Set(keys);
    this.order = this.order.filter((k) => !gone.has(k));
    this.played = this.played.filter((k) => !gone.has(k));
    for (const k of keys) this.upNextKeys.delete(k);
    this.owns = true;
    this.queueChanged();
  }

  /** Move an upcoming song to another upcoming position. */
  move(from: number, to: number) {
    const n = this.queue.length;
    if (from <= this.index || to <= this.index || from >= n || to >= n || from === to) return;
    const [t] = this.queue.splice(from, 1);
    const [k] = this.keys.splice(from, 1);
    this.queue.splice(to, 0, t);
    this.keys.splice(to, 0, k);
    this.owns = true;
    this.queueChanged();
  }

  /** Drop everything after the current song. */
  clearUpcoming() {
    this.queue.splice(this.index + 1);
    this.forget(this.keys.splice(this.index + 1));
    this.refillRadio();
  }

  playAt(index: number) {
    if (index < 0 || index >= this.queue.length) return;
    if (this.remote) return this.remoteSkip(index, "jump");
    this.report(true);
    this.load(index);
  }

  toggle() {
    if (!this.current) return;
    if (this.playing) this.pause();
    else this.play();
  }

  /** Start or continue playback on this device or on the receiver. */
  play() {
    if (!this.current) return;
    this.takeOver();
    this.wantPlay = true;
    if (this.remote) return this.remotePlaying(true);
    if (this.broken || (cast.connected && !this.castOwned)) {
      // Loading again is the retry, e.g. once the server is back, or takes the
      // receiver over from another tab.
      this.fellBack = false;
      this.failures = 0;
      this.setSource(this.currentTime, true);
    } else if (cast.connected) cast.play();
    else this.startAudio();
  }

  pause() {
    this.takeOver();
    this.wantPlay = false;
    if (this.remote) return this.remotePlaying(false);
    if (!cast.connected) this.audio.pause();
    else if (this.castOwned) cast.pause();
  }

  // The listener acted: whatever was still to happen after a restore is off.
  private takeOver() {
    this.owns = true;
    if (this.remote) setSteering(true);
    this.unblock?.();
    this.stopAwaiting();
  }

  private startAudio() {
    const gen = this.loadGen;
    this.audio.play().catch((e: unknown) => {
      // A newer source or a pause ended this attempt; it says nothing about the current one.
      const name = (e as Error | undefined)?.name;
      if (gen !== this.loadGen || name === "AbortError") return;
      this.playing = false;
      if (name === "NotAllowedError" && this.autoplaying) this.playOnFirstClick();
    });
  }

  /** Another device took the song over: pause, and close the play report so it isn't counted as skipped later. */
  handOver() {
    this.pause();
    this.report(false);
    this.saveProgress();
  }

  /** Call inside a click whose song only starts after a request: Safari then lets the element play. */
  unlock() {
    if (!this.audio.getAttribute("src")) this.audio.load();
  }

  /** Open the AirPlay picker (Safari). */
  showAirplayPicker() {
    (this.audio as HTMLAudioElement & { webkitShowPlaybackTargetPicker?: () => void }).webkitShowPlaybackTargetPicker?.();
  }

  /** Skip to the next track. `reported` is set when the current one already ended. */
  next(reported = false) {
    if (this.remote) return this.remoteNext();
    if (!reported) this.report(true);
    if (this.index + 1 < this.queue.length) this.load(this.index + 1);
    else if (cast.connected) {
      // The receiver is done with the media; show the last song again, paused.
      this.report(true);
      this.currentTime = 0;
      if (this.castOwned) this.setSource(0, false);
    } else {
      this.pause();
      this.seek(0);
    }
  }

  previous() {
    // Like most players: restart the song unless we are at its beginning.
    if (this.currentTime > 3 || this.index <= 0) this.seek(0);
    else if (this.remote) this.remoteSkip(this.index - 1, "previous");
    else {
      this.report(true);
      this.load(this.index - 1);
    }
  }

  seek(seconds: number) {
    if (!Number.isFinite(seconds) || !this.current) return;
    seconds = Math.max(0, seconds);
    this.takeOver();
    this.currentTime = seconds;
    this.saveProgress();
    if (this.remote) {
      this.anchor(seconds);
      return serverCast.slide("seek", seconds);
    }
    if (cast.connected) {
      // Another tab's media stays as it is; play starts ours from here.
      if (!this.castOwned) return;
      this.lastTime = seconds;
      // Transcodes start anew at the position; originals seek on the receiver.
      if (this.transcoded) this.setSource(seconds, this.playing);
      else cast.seek(seconds);
      return;
    }
    const local = seconds - this.offset;
    if (this.transcoded && (local < 0 || !this.isSeekable(local))) {
      this.setSource(seconds, !this.audio.paused);
      return;
    }
    this.audio.currentTime = local;
  }

  private isSeekable(t: number): boolean {
    const r = this.audio.seekable;
    for (let i = 0; i < r.length; i++) if (t >= r.start(i) && t <= r.end(i)) return true;
    return false;
  }

  /** Point the audio element at the current track, starting at `start` seconds. */
  private setSource(start: number, play: boolean, force = false) {
    const track = this.current;
    if (!track) return;
    this.loadGen++;
    this.broken = false;
    this.wantPlay = play;
    if (this.remote) return void this.startRemote(start, play);
    if (cast.connected) return void this.setRemoteSource(track, start, play, force);
    const src = streaming.source(track, start, force || this.fellBack);
    this.transcoded = src.transcoded;
    // Originals are seekable, so they always start at 0 and seek locally.
    this.offset = src.transcoded ? Math.max(0, Math.round(start * 10) / 10) : 0;
    this.lastTime = start;
    this.audio.src = src.url;
    // Before the metadata is there this becomes the position playback starts at.
    if (!src.transcoded && start > 0) this.audio.currentTime = start;
    if (play) this.startAudio();
    else this.playing = false;
  }

  // The current song doesn't play, not even transcoded: go on with the next one.
  private async unplayable() {
    const track = this.current;
    if (!track) return;
    const gen = this.loadGen;
    this.broken = true;
    this.playing = false;
    // If the network or the server is gone, every song would fail: stay here.
    const away = await serverAway();
    if (gen !== this.loadGen) return;
    const giveUp = !away && (++this.failures >= MAX_FAILURES || this.index + 1 >= this.queue.length);
    if (away || giveUp) {
      if (giveUp) toast.show(m.play_failed({ title: track.title }));
      if (!cast.connected) this.audio.pause();
      this.playing = false;
      this.saveProgress();
      return;
    }
    toast.show(m.play_failed_next({ title: track.title }));
    this.report(false);
    this.load(this.index + 1, this.wantPlay);
  }

  // The receiver couldn't load or play the song: like the browser, try a transcode once.
  private castFailed() {
    if (!this.current) return;
    if (this.transcoded || this.fellBack || !streaming.available) return void this.unplayable();
    this.fellBack = true;
    this.setSource(this.currentTime, this.wantPlay, true);
  }

  setVolume(v: number) {
    this.volume = Math.min(Math.max(v, 0), 1);
    if (this.remote) return serverCast.slide("volume", this.volume);
    if (cast.connected) return cast.setVolume(this.volume);
    this.localVolume = this.volume;
    this.audio.volume = this.volume;
    try {
      localStorage.setItem("fjolka.volume", String(this.volume));
    } catch {
      /* ignore */
    }
  }

  /** Play the current song on the receiver, starting at `start` seconds. */
  private async setRemoteSource(track: Track, start: number, play: boolean, force: boolean) {
    const src = streaming.castSource(track, start, force || this.fellBack);
    this.transcoded = src.transcoded;
    this.offset = src.transcoded ? Math.max(0, Math.round(start * 10) / 10) : 0;
    this.lastTime = start;
    this.castTick = Date.now();
    const gen = ++this.castGen;
    this.castOwned = true;
    this.holdReceiver();
    this.playing = play;
    const ok = await cast.load({
      path: src.path,
      contentType: src.contentType,
      title: track.title,
      artist: track.artist.name,
      album: track.album.name,
      albumId: track.album.id,
      coverRev: covers.rev(track.album.id, track.coverRev),
      hasCover: track.hasCover,
      duration: track.durationMs / 1000,
      start: src.transcoded ? 0 : start,
      end: track.durationMs / 1000 - this.offset,
      autoplay: play,
    });
    if (gen === this.castGen && !ok && cast.connected) {
      this.playing = false;
      this.castFailed();
    }
  }

  // One tab drives the receiver, else two would answer the end of a song. Web
  // Locks settle which one; without them (old browsers) every tab may.
  private requestReceiver(options: LockOptions): Promise<boolean> {
    if (!navigator.locks) return Promise.resolve(true);
    const releases = this.releases;
    return new Promise((resolve) => {
      let release!: () => void;
      const held = new Promise<void>((r) => (release = r));
      const lock = { release };
      navigator.locks
        .request(CAST_LOCK, options, (granted) => {
          resolve(!!granted);
          // Given up while the request was waiting.
          if (!granted || releases !== this.releases) return;
          this.receiverLock = lock;
          return held;
        })
        .catch(() => {
          resolve(false);
          // Another tab stole it.
          if (this.receiverLock !== lock) return;
          this.receiverLock = null;
          this.standBy();
        });
    });
  }

  // Take the receiver from whoever has it: the listener chose to play here.
  private holdReceiver() {
    if (this.receiverLock || this.stealing) return;
    this.stealing = true;
    this.requestReceiver({ steal: true }).finally(() => (this.stealing = false));
  }

  // Take the receiver only if no other tab has it.
  private async claimReceiver(): Promise<boolean> {
    for (let waited = 0; ; waited += 100) {
      if (this.receiverLock || (await this.requestReceiver({ ifAvailable: true }))) return true;
      if (waited >= CAST_LOCK_WAIT_MS) return false;
      await new Promise((r) => setTimeout(r, 100));
    }
  }

  private releaseReceiver() {
    this.releases++;
    this.receiverLock?.release();
    this.receiverLock = null;
  }

  // Another tab has the receiver: stay quiet and paused; play takes it back.
  private standBy() {
    this.stopAwaiting();
    // What was heard here is this tab's; from now on the play is the other's.
    if (this.owns) this.report(false);
    this.listenedMs = 0;
    this.startedAt = new Date().toISOString();
    this.castOwned = false;
    this.castGen++;
    this.silence();
    this.wantPlay = false;
    // What this tab stores for the browser must not replace the other one's.
    this.owns = false;
    this.saveProgress();
  }

  // A session started: the current song goes on playing on the receiver, where it was.
  private castConnected() {
    this.stopAwaiting();
    this.unblock?.();
    if (this.remote) {
      // Another device was chosen in Google's chooser: the server's session ends.
      const playing = this.playing;
      const keys = this.serverKeys;
      this.leaveRemote();
      this.playing = playing;
      this.listenedMs = 0;
      this.startedAt = new Date().toISOString();
      void this.takeBack(keys);
    }
    this.localVolume = this.volume;
    const wasPlaying = this.playing;
    const at = this.currentTime;
    this.silence();
    if (this.current) this.setSource(at, wasPlaying);
  }

  // Stop the local element; nothing more is buffered here.
  private silence() {
    this.loadGen++;
    this.audio.pause();
    this.audio.removeAttribute("src");
    this.audio.load();
    this.playing = false;
  }

  /**
   * A session came back, after a reload or a network dropout, with what the
   * receiver is doing. Takes its media over instead of loading the song anew.
   */
  private async castResumed(info: CastRunning | null | undefined) {
    if (this.remote) return cast.endSession();
    // Nothing restored yet: restore() asks the receiver itself.
    if (!this.current || info === undefined) return;
    if (this.castOwned) return this.castReconnected(info);
    const gen = this.loadGen;
    const mine = await this.claimReceiver();
    // The listener acted, or another call was first.
    if (gen !== this.loadGen || !cast.connected || !this.current) return;
    if (!mine) return this.standBy();
    const awaiting = this.awaiting;
    this.stopAwaiting();
    this.unblock?.();
    const current = info && info.trackId === this.current.id;
    this.localVolume = this.volume;
    const intent = awaiting?.playing ?? this.wantPlay;
    const at = this.currentTime;
    this.silence();
    // The listener chose something else meanwhile: their choice wins.
    if (this.owns && !awaiting) return this.setSource(at, intent);
    if (info && info.trackId !== null && !current) {
      // Another song of our queue: move there, looking ahead first.
      let i = this.queue.findIndex((t, j) => j > this.index && t.id === info.trackId);
      if (i < 0) i = this.queue.findIndex((t) => t.id === info.trackId);
      if (i >= 0) {
        this.select(i);
        this.startedAt = new Date().toISOString();
        this.listenedMs = 0;
        return this.adopt(info);
      }
    } else if (current) {
      return info.ended ? this.castEnded() : this.adopt(info);
    } else if (!info && awaiting?.playing && this.ranOut(at, awaiting.savedAt)) {
      return this.castEnded();
    }
    this.setSource(at, intent);
  }

  // Only the connection was gone: keep our state, re-sync.
  private castReconnected(info: CastRunning | null) {
    this.stopAwaiting();
    const current = info && info.trackId === this.current!.id;
    if (current && info.ended) return this.castEnded();
    if (current && info.state !== "IDLE") return this.adopt(info);
    if (info && !current) return;
    // The receiver has nothing any more: did the song end while we were away?
    if (this.wantPlay && this.ranOut(this.currentTime, this.castTick)) return this.castEnded();
    this.playing = this.wantPlay = false;
    this.broken = true;
    this.saveProgress();
  }

  // Whether the song had time to end since it was at `position`.
  private ranOut(position: number, since: number): boolean {
    return position + (Date.now() - since) / 1000 >= this.duration - 3;
  }

  private castEnded() {
    this.castOwned = true;
    this.report(false);
    if (this.index + 1 < this.queue.length) this.load(this.index + 1);
    else {
      this.currentTime = 0;
      this.setSource(0, false);
    }
  }

  private adopt(info: CastRunning) {
    this.loadGen++;
    this.castGen++;
    this.castOwned = true;
    // An idle media can't be resumed: pressing play loads the song again.
    this.broken = info.state === "IDLE";
    this.transcoded = info.transcoded;
    this.offset = info.transcoded ? info.start : 0;
    this.currentTime = this.lastTime = this.offset + info.time;
    this.castTick = Date.now();
    this.playing = this.wantPlay = info.state === "PLAYING" || info.state === "BUFFERING";
    this.owns = true;
    this.flush();
  }

  // The session ended: continue here at the receiver's last position, playing or paused as it was.
  private castDisconnected() {
    this.castGen++;
    this.castOwned = false;
    this.releaseReceiver();
    // Ended because the server takes over: nothing starts here.
    if (this.remote) return;
    this.volume = this.localVolume;
    this.audio.volume = this.volume;
    const wasPlaying = this.playing;
    this.playing = false;
    if (this.current) this.setSource(this.currentTime, wasPlaying);
  }

  // The receiver reports its position about once a second. Playing moves it
  // forward by about the time that passed; a seek jumps and doesn't count as listening.
  private castTime(seconds: number) {
    if (!this.castOwned) return;
    const t = this.offset + seconds;
    // The SDK resets to 0 when a session ends; real zeros are set by us first.
    if (t === 0 && this.currentTime > 2) return;
    const now = Date.now();
    const delta = t - this.lastTime;
    if (delta > 0 && delta <= (now - this.castTick) / 1000 + 1) {
      this.listenedMs += delta * 1000;
      this.failures = 0;
    }
    this.castTick = now;
    this.lastTime = t;
    this.currentTime = t;
    this.saveProgressNow();
  }

  /**
   * Stop and clear the player, e.g. when the session is gone. What is stored
   * for a reload stays; only signing out removes it (see signOut).
   */
  reset() {
    this.flush();
    // The server goes on playing; only this tab lets go.
    if (this.remote) this.leaveRemote();
    serverCast.stop();
    this.joinNext = true;
    this.stopRadio();
    this.report(true);
    this.replaced++;
    this.takeOver();
    this.castGen++;
    if (this.castOwned) cast.stop();
    this.castOwned = false;
    this.releaseReceiver();
    this.silence();
    this.queue = [];
    this.keys = [];
    this.suggested = {};
    this.resetOrder();
    this.index = -1;
    this.offset = 0;
    this.transcoded = false;
    this.broken = false;
    this.currentTime = 0;
    this.duration = 0;
    this.owns = false;
    this.queueDirty = false;
    clearTimeout(this.saveTimer);
    this.recent.clear();
  }

  /** Signing out: stop, and forget what was playing. */
  signOut() {
    // Sent right away, before the sign-in is gone.
    if (this.remote) api.castCommand("stop").catch(() => {});
    setSteering(false);
    this.reset();
    clearPlayback(tabStore);
    clearPlayback(browserStore);
  }

  /**
   * Called once the person is signed in: brings back what played before a
   * reload, and learns what they heard lately.
   */
  resume(userId: number) {
    this.userId = userId;
    this.loadRecent();
    this.restoreStored();
    serverCast.start({
      wantsQueue: (session) => this.remote || this.mayJoin(session),
      update: (session) => this.serverUpdate(session),
    });
  }

  private async loadRecent() {
    try {
      const page = await api.history(undefined, RECENT_PLAYS);
      for (const h of page.items) {
        const at = Date.parse(h.startedAt);
        if (at > (this.recent.get(h.track.id) ?? 0)) this.recent.set(h.track.id, at);
      }
    } catch {
      /* the shuffle does without */
    }
  }

  private retryRestore() {
    if (this.userId !== null && !this.firstRestore) this.restoreStored();
  }

  private async restoreStored() {
    if (this.restoring || this.queue.length > 0) return;
    const mine = (s: PlaybackState | null) => (s?.userId === this.userId ? s : null);
    const tab = mine(loadPlayback(tabStore));
    const state = tab ?? mine(loadPlayback(browserStore));
    // Music only starts by itself when this very tab was reloaded while playing.
    const reloaded = (performance.getEntriesByType("navigation")[0] as PerformanceNavigationTiming | undefined)?.type === "reload";
    const autoplay = this.firstRestore && reloaded && !!tab?.playing;
    this.firstRestore = false;
    if (!state) return;
    this.restoring = true;
    try {
      await this.restore(state, { autoplay });
    } catch {
      // The server is away: the stored state stays, a later try picks it up.
    } finally {
      this.restoring = false;
    }
  }

  /** The player's state as plain JSON; null if nothing is queued. */
  snapshot(): PlaybackState | null {
    if (!this.current || this.userId === null) return null;
    return { v: PLAYBACK_VERSION, ...this.queueState(), ...this.progressState() };
  }

  /** The progress now and, only when asked for, the queue; for playback across devices. */
  share() {
    const track = this.current;
    if (!track || this.userId === null) return null;
    let progress: ProgressState & { server?: boolean } = this.progressState();
    if (this.remote) {
      // The other devices see what the session plays. `server` says it is the
      // one session all of this person's browsers steer; the play report is
      // the server's, so that whoever continues it adds to the same play.
      const session = serverCast.session;
      progress = {
        ...progress,
        playing: this.playing,
        startedAt: session?.startedAt || progress.startedAt,
        listenedMs: session?.listenedMs ?? progress.listenedMs,
        server: true,
      };
    }
    return {
      queueId: this.queueDirty ? "" : this.queueId,
      trackId: track.id,
      queueLength: this.queue.length,
      progress,
      queue: () => this.queueState(),
    };
  }

  /**
   * Take over a stored state: its songs, position and play report. Does nothing
   * if the queue was replaced while the songs were looked up. Errors are thrown.
   * `own`: the listener takes over another device's queue, so this tab plays it
   * from now on, on the receiver if one is connected.
   */
  async restore(state: PlaybackState, { autoplay, own = false }: { autoplay: boolean; own?: boolean }): Promise<"restored" | "replaced" | "empty"> {
    // A takeover also wins over a restore that is still under way.
    const before = own ? ++this.replaced : this.replaced;
    const found = new Map<number, Track>();
    const ids = [...new Set(state.trackIds)];
    for (let i = 0; i < ids.length; i += LOOKUP_MAX) {
      for (const t of await api.lookupTracks(ids.slice(i, i + LOOKUP_MAX))) found.set(t.id, t);
    }
    if (before !== this.replaced) return "replaced";

    // Songs deleted meanwhile drop out: old index -> new index.
    const at = new Map<number, number>();
    const tracks: Track[] = [];
    state.trackIds.forEach((id, i) => {
      const t = found.get(id);
      if (t) at.set(i, tracks.push(t) - 1);
    });
    if (tracks.length === 0) return "empty";
    const same = at.has(state.index);
    // The current song is gone: the next one that is left, from its start.
    const index = at.get(state.index) ?? [...at].find(([old]) => old > state.index)?.[1] ?? tracks.length - 1;

    this.report(true);
    this.stopRadio();
    this.replaced++;
    const keys = tracks.map(() => this.nextKey++);
    const keysOf = (indices: number[]) => indices.filter((i) => at.has(i)).map((i) => keys[at.get(i)!]);
    const byKey = (by: Record<number, RadioReason>) => {
      const out: Record<number, RadioReason> = {};
      for (const [i, reason] of Object.entries(by)) if (at.has(Number(i))) out[keys[at.get(Number(i))!]] = reason;
      return out;
    };
    this.queue = tracks;
    this.keys = keys;
    this.context = state.context;
    this.reasons = byKey(state.reasons);
    this.suggested = byKey(state.suggestions);
    this.resetOrder();
    this.shuffled = state.shuffled;
    this.order = keysOf(state.original);
    this.played = keysOf(state.played);
    this.upNextKeys = new Set(keysOf(state.next));
    this.radio = state.radio;
    this.radioSeen = [...state.radioSeen];
    this.failures = 0;

    this.select(index);
    const position = same ? Math.min(state.position, this.duration) : 0;
    this.currentTime = position;
    this.startedAt = same ? state.startedAt : new Date().toISOString();
    this.listenedMs = same ? state.listenedMs : 0;
    if (own) {
      this.takeOver();
      // A queue chosen here beats a session found by the first reading.
      this.joinNext = false;
    } else this.owns = false;

    const castMayResume = !own && state.casting && cast.enabled && cast.supported && !cast.connected;
    this.queueChanged();
    // A takeover is a newly chosen song: nothing to wait for or adopt on the receiver.
    const resume = !own && (cast.connected || castMayResume);
    if (resume) {
      this.awaiting = {
        playing: state.casting ? state.playing : autoplay,
        savedAt: state.savedAt,
        timer: setTimeout(() => (this.stopAwaiting(), this.saveProgress()), CAST_RESUME_MS),
      };
    }
    if (resume && cast.connected) {
      // The session was there before the queue: ask what the receiver plays.
      this.playing = this.wantPlay = this.castOwned = false;
      this.castResumed(await cast.running());
    } else {
      // While a Cast session may come back, this device stays quiet.
      this.autoplaying = autoplay && !castMayResume;
      if (own && this.remote) {
        // The queue goes to the device the session plays on, with its play.
        const handed = { startedAt: this.startedAt, listenedMs: Math.round(this.listenedMs) };
        this.listenedMs = 0;
        // Not started: the other device must not be paused.
        if (!(await this.startRemote(position, autoplay, handed))) return "replaced";
      } else this.setSource(position, this.autoplaying);
    }
    this.refillRadio();
    return "restored";
  }

  private stopAwaiting() {
    clearTimeout(this.awaiting?.timer);
    this.awaiting = null;
  }

  // The browser didn't let the song start after a reload: go on with the first
  // click that isn't in the player and doesn't start something else.
  private playOnFirstClick() {
    this.autoplaying = false;
    this.unblock?.();
    const key = this.keys[this.index];
    // On window, so the page's own handlers ran first.
    const onclick = (e: MouseEvent) => {
      if (e.composedPath().some((n) => n instanceof HTMLElement && n.tagName === "FOOTER")) return;
      this.unblock?.();
      if (!this.playing && this.keys[this.index] === key) this.play();
    };
    addEventListener("click", onclick);
    this.unblock = () => {
      removeEventListener("click", onclick);
      this.unblock = null;
    };
  }

  private queueState(): QueueState {
    const index = new Map(this.keys.map((k, i) => [k, i]));
    const indices = (keys: Iterable<number>) => [...keys].flatMap((k) => index.get(k) ?? []);
    const byIndex = (by: Record<number, RadioReason>) => {
      const out: Record<number, RadioReason> = {};
      this.keys.forEach((k, i) => by[k] && (out[i] = by[k]));
      return out;
    };
    return {
      userId: this.userId!,
      trackIds: this.queue.map((t) => t.id),
      context: this.context,
      radio: this.radio ? { ...this.radio } : null,
      radioSeen: this.radio ? this.radioSeen.slice(-RADIO_EXCLUDE_MAX) : [],
      reasons: this.radio ? byIndex(this.reasons) : {},
      suggestions: byIndex(this.suggested),
      shuffled: this.shuffled,
      original: indices(this.order),
      next: indices(this.upNextKeys),
    };
  }

  private progressState(): ProgressState {
    const index = new Map(this.keys.map((k, i) => [k, i]));
    return {
      index: this.index,
      position: this.currentTime,
      // The server's session plays on by itself; a reload must not start the music here too.
      playing: !this.remote && (this.playing || (!!this.awaiting && this.awaiting.playing)),
      casting: cast.connected || !!this.awaiting,
      played: this.played.flatMap((k) => index.get(k) ?? []),
      startedAt: this.startedAt,
      listenedMs: Math.round(this.listenedMs),
      savedAt: Date.now(),
    };
  }

  private queueChanged() {
    if (this.remote) {
      clearTimeout(this.remoteQueueTimer);
      this.remoteQueueTimer = setTimeout(() => this.pushQueue(), REMOTE_QUEUE_MS);
    }
    this.queueDirty = true;
    clearTimeout(this.saveTimer);
    this.saveTimer = setTimeout(() => this.flush(), SAVE_QUEUE_MS);
  }

  // Store what is not stored yet.
  private flush() {
    if (!this.current || this.userId === null) return;
    if (this.queueDirty) {
      this.queueDirty = false;
      clearTimeout(this.saveTimer);
      this.queueId = `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
      const queue = this.queueState();
      saveQueue(tabStore, this.queueId, queue);
      if (this.owns) saveQueue(browserStore, this.queueId, queue);
    }
    this.saveProgress();
  }

  private saveProgressNow() {
    if (Date.now() - this.savedProgressAt >= SAVE_PROGRESS_MS) this.saveProgress();
  }

  private saveProgress() {
    // A queue still to be written takes the progress along.
    if (!this.current || this.userId === null || this.queueDirty || this.unloading) return;
    this.savedProgressAt = Date.now();
    const progress = this.progressState();
    for (const store of this.owns ? [tabStore, browserStore] : [tabStore]) {
      if (saveProgress(store, this.queueId, progress)) continue;
      saveQueue(store, this.queueId, this.queueState());
      saveProgress(store, this.queueId, progress);
    }
    this.onSave?.();
  }

  /**
   * Report the current track's play once. `movedOn` means the listener left
   * the track before it ended, which counts as a skip. When the page is closed
   * or reloaded (`unloading`) the play may go on afterwards, so it keeps
   * counting; the server merges the later report into this one.
   */
  private report(movedOn: boolean, unloading = false) {
    // During a session the server records the plays.
    if (this.remote) return;
    const track = this.current;
    const played = Math.round(this.listenedMs);
    const startedAt = this.startedAt;
    if (!unloading) {
      // What comes after this report is a new play.
      this.listenedMs = 0;
      if (played > 0) this.startedAt = new Date().toISOString();
    }
    if (!track || played < MIN_REPORT_MS) return;
    this.recent.set(track.id, Date.now());
    const play = {
      trackId: track.id,
      startedAt,
      playedMs: played,
      durationMs: track.durationMs,
      // A reload while playing is no skip.
      skipped: movedOn && !(unloading && this.playing) && played < track.durationMs * 0.9,
      context: this.context,
    };
    if (unloading && navigator.sendBeacon) {
      navigator.sendBeacon("/api/plays", new Blob([JSON.stringify(play)], { type: "application/json" }));
    } else {
      api.recordPlay(play).catch(() => {});
    }
  }

  private load(index: number, play = true) {
    this.takeOver();
    this.select(index);
    this.listenedMs = 0;
    this.startedAt = new Date().toISOString();
    this.currentTime = 0;
    this.autoplaying = false;
    this.setSource(0, play);
    this.saveProgress();
    this.refillRadio();
  }

  // Make a queue entry the current song, without loading it.
  // Casting through the server: the third output, next to the local element and
  // the Cast SDK. The server holds the queue and plays it; this tab mirrors the
  // session and sends what the listener does.

  /** Plays the queue on a device the server found, or moves the session there. */
  async castTo(deviceId: string) {
    if (!this.current) return toast.show(m.scast_pick_song());
    const moving = this.remote;
    if (moving && deviceId === this.remoteDevice) return;
    const at = this.currentTime;
    const play = this.playing || !!this.awaiting?.playing;
    if (!moving) {
      this.takeOver();
      // With the SDK connected the slider is the receiver's and ours is kept already.
      if (!cast.connected) this.localVolume = this.volume;
      this.enterRemote();
      setSteering(true);
      this.castGen++;
      this.castOwned = false;
      this.releaseReceiver();
      this.silence();
      cast.endSession();
    }
    this.remoteDevice = deviceId;
    // The play goes over to the server as it is; it is not reported here.
    const handed = moving ? undefined : { startedAt: this.startedAt, listenedMs: Math.round(this.listenedMs) };
    if (handed) this.listenedMs = 0;
    if (!(await this.startRemote(at, play, handed)) && handed && this.remote) {
      this.goLocal(at, play);
      // Still the same play.
      this.startedAt = handed.startedAt;
      this.listenedMs = handed.listenedMs;
    }
  }

  /** Takes control of the session that already runs. */
  joinSession() {
    this.joinNext = true;
    serverCast.version = 0;
    serverCast.refresh();
  }

  /** Ends the session and goes on here, at the same spot, paused if it was paused. */
  stopCasting() {
    if (!this.remote) return serverCast.command("stop");
    const keys = this.serverKeys;
    // Right away, while the click still allows the sound to start.
    this.goLocal(this.currentTime, this.playing);
    void this.takeBack(keys);
  }

  // Ends the session this tab went on from, and continues its play report.
  private async takeBack(keys: number[]) {
    const key = this.keys[this.index];
    const startedAt = this.startedAt;
    const last = await serverCast.takeBack();
    if (!last) return;
    // The listener moved on meanwhile: the play is over, report it.
    if (this.remote || this.keys[this.index] !== key || this.startedAt !== startedAt) return this.reportLast(last);
    this.startedAt = last.startedAt;
    this.listenedMs += last.listenedMs;
    if (this.current!.id === last.trackId) {
      if (Math.abs(this.currentTime - last.position) > 3) this.seek(last.position);
    } else {
      // The server was a song further than the last reading.
      const at = this.keys.indexOf(keys[last.index]);
      if (at < 0 || this.queue[at].id !== last.trackId) return;
      this.select(at);
      this.currentTime = last.position;
      this.setSource(last.position, this.wantPlay);
    }
    this.saveProgress();
  }

  private reportLast({ trackId, startedAt, listenedMs }: CastLast) {
    const track = this.queue.find((t) => t.id === trackId);
    if (!track || listenedMs < MIN_REPORT_MS) return;
    api
      .recordPlay({ trackId, startedAt, playedMs: listenedMs, durationMs: track.durationMs, skipped: listenedMs < track.durationMs * 0.9, context: this.context })
      .catch(() => {});
  }

  private enterRemote() {
    this.remote = true;
    this.remoteRan = false;
    this.broken = false;
    this.remoteTicker = setInterval(() => {
      if (this.remoteStatus !== "playing") return;
      const { position, at } = this.remoteAnchor;
      this.currentTime = Math.min(this.duration, position + (performance.now() - at) / 1000);
    }, REMOTE_TICK_MS);
  }

  private leaveRemote() {
    this.remote = false;
    clearInterval(this.remoteTicker);
    clearTimeout(this.remoteQueueTimer);
    this.serverKeys = [];
    serverCast.version = 0;
    this.playing = false;
    this.volume = this.localVolume;
    this.audio.volume = this.volume;
  }

  private goLocal(position: number, play: boolean) {
    this.leaveRemote();
    setSteering(false);
    this.listenedMs = 0;
    this.startedAt = new Date().toISOString();
    this.owns = true;
    this.currentTime = position;
    this.setSource(position, play);
    this.saveProgress();
  }

  // At page load (or when asked) the session wins. Later only one that is
  // playing is taken over, and only while nothing plays here: a paused one, e.g.
  // left behind by a takeover, must not replace this device's own queue.
  private mayJoin(session: CastSession): boolean {
    if (cast.connected) return false;
    const running = session.status === "playing" || session.status === "buffering" || session.status === "connecting";
    return this.joinNext || (running && !this.playing && !this.wantPlay);
  }

  private serverUpdate(session: CastSession | null) {
    const join = !this.remote && !!session?.tracks?.length && session.status !== "error" && this.mayJoin(session);
    this.joinNext = false;
    if (join) return this.join(session);
    if (!this.remote) return;
    if (session && session.status !== "error") return this.follow(session);
    // The server ended it (device taken over, an error, or the queue ran out):
    // the queue stays here, paused.
    const ran = this.remoteStatus === "ended";
    const device = this.outputName || m.cast_device_fallback();
    this.goLocal(ran ? 0 : this.currentTime, false);
    if (session) toast.show(m.scast_failed({ device }));
    else if (!ran) toast.show(m.scast_ended());
  }

  // Take the session over, e.g. after a reload; it wins over what is stored here.
  private join(session: CastSession) {
    this.stopAwaiting();
    this.unblock?.();
    this.autoplaying = false;
    this.report(false);
    this.listenedMs = 0;
    const mine = (s: PlaybackState | null) => (s?.userId === this.userId ? s : null);
    const stored = mine(loadPlayback(tabStore)) ?? mine(loadPlayback(browserStore));
    this.replaced++;
    // Only the tab that was the player (also before a reload) tells the other
    // devices about the session; one that just looks on stays quiet.
    this.owns ||= steering();
    this.localVolume = this.volume;
    this.enterRemote();
    this.silence();
    // Radio, shuffle and reasons aren't the server's; they come from the stored
    // state if it is about the same queue.
    this.stopRadio();
    this.reasons = {};
    this.suggested = {};
    this.resetOrder();
    this.adoptQueue(session);
    if (stored && stored.trackIds.join() === this.queue.map((t) => t.id).join()) {
      const keysOf = (indices: number[]) => indices.map((i) => this.keys[i]);
      const byKey = (by: Record<number, RadioReason>) =>
        Object.fromEntries(Object.entries(by).map(([i, reason]) => [this.keys[Number(i)], reason]));
      this.reasons = byKey(stored.reasons);
      this.suggested = byKey(stored.suggestions);
      this.shuffled = stored.shuffled;
      this.order = keysOf(stored.original);
      this.played = keysOf(stored.played);
      this.upNextKeys = new Set(keysOf(stored.next));
      this.radio = stored.radio;
      this.radioSeen = [...stored.radioSeen];
    }
    this.wantPlay = session.status !== "paused" && session.status !== "ended";
    this.follow(session);
    this.queueChanged();
    this.refillRadio();
  }

  // The server's queue replaces ours.
  private adoptQueue(session: CastSession) {
    const tracks = session.tracks!;
    const keys = tracks.map((_, i) => session.keys?.[i] ?? this.nextKey++);
    this.nextKey = keys.reduce((next, k) => Math.max(next, k + 1), this.nextKey);
    this.queue = tracks;
    this.keys = keys;
    this.context = session.context;
    const there = new Set(keys);
    this.order = this.order.filter((k) => there.has(k));
    this.played = this.played.filter((k) => there.has(k));
    // An incomplete original order can't be gone back to.
    if (this.shuffled && this.order.length !== keys.length) {
      this.shuffled = false;
      this.order = [];
    }
    this.queueChanged();
    // It is the server's already: nothing to send.
    clearTimeout(this.remoteQueueTimer);
    this.serverKeys = keys;
    serverCast.version = session.queueVersion;
    this.select(session.index);
  }

  private follow(session: CastSession) {
    const was = { playing: this.playing, index: this.index };
    if (session.tracks?.length && session.queueVersion !== serverCast.version) this.adoptQueue(session);
    this.remoteDevice = session.deviceId;
    this.remoteStatus = session.status;
    const at = this.keys.indexOf(this.serverKeys[session.index]);
    if (at >= 0 && at !== this.index) {
      this.select(at);
      this.refillRadio();
    }
    // Near the end of the window: send the next part of a very long queue.
    if (session.index > this.serverKeys.length - REMOTE_QUEUE_MARGIN && this.serverKeys.at(-1) !== this.keys.at(-1)) this.queueChanged();
    if (session.status === "playing") this.wantPlay = true;
    else if (session.status === "paused" || session.status === "ended") this.wantPlay = false;
    this.playing = session.status === "playing" || (this.wantPlay && (session.status === "buffering" || session.status === "connecting"));
    if (session.duration > 0) this.duration = session.duration;
    const changed = this.playing !== was.playing || this.index !== was.index;
    if (session.status !== "ended") this.remoteRan = true;
    this.anchor(Math.min(session.position, this.duration));
    // Before it is connected the server doesn't know the device's volume.
    if (session.status !== "connecting") this.volume = session.muted ? 0 : session.volume;
    if (changed) this.saveProgress();
    else this.saveProgressNow();
    this.resumeRadio();
  }

  // A radio's next songs came too late for the server to go on by itself.
  private resumeRadio() {
    if (!this.remote || !this.radio || !this.remoteRan || this.remoteStatus !== "ended") return;
    if (this.index + 1 < this.queue.length) this.remoteSkip(this.index + 1, "jump");
  }

  private anchor(position: number) {
    this.currentTime = position;
    this.remoteAnchor = { position, at: performance.now() };
  }

  private remotePlaying(play: boolean) {
    this.playing = play;
    this.remoteStatus = play ? "playing" : "paused";
    this.anchor(this.currentTime);
    serverCast.command(play ? "play" : "pause");
    this.saveProgress();
  }

  private remoteNext() {
    if (this.index + 1 < this.queue.length) return this.remoteSkip(this.index + 1, "next");
    // Like here: the last song again, paused.
    this.playing = this.wantPlay = false;
    this.remoteStatus = "paused";
    this.anchor(0);
    serverCast.command("next");
    this.saveProgress();
  }

  private remoteSkip(index: number, action: "next" | "previous" | "jump") {
    this.takeOver();
    this.select(index);
    this.playing = this.wantPlay = true;
    this.remoteStatus = "buffering";
    this.anchor(0);
    // Edits still waiting go first, so both mean the same song.
    this.pushQueue();
    const at = this.serverKeys.indexOf(this.keys[index]);
    if (at < 0) void this.startRemote(0, true);
    else serverCast.command(action, action === "jump" ? at : undefined);
    this.saveProgress();
    this.refillRadio();
  }

  private queueWindow() {
    const from = Math.max(0, Math.min(this.index - REMOTE_QUEUE_MARGIN, this.queue.length - REMOTE_QUEUE_MAX));
    return {
      trackIds: this.queue.slice(from, from + REMOTE_QUEUE_MAX).map((t) => t.id),
      keys: this.keys.slice(from, from + REMOTE_QUEUE_MAX),
      index: this.index - from,
    };
  }

  // Sends the queue with the current song at `position`: a new session, another
  // device or other songs. False if it failed (and says so).
  private async startRemote(position: number, play: boolean, handed?: { startedAt: string; listenedMs: number }): Promise<boolean> {
    clearTimeout(this.remoteQueueTimer);
    const queue = this.queueWindow();
    this.serverKeys = queue.keys;
    this.playing = this.wantPlay = play;
    this.remoteStatus = play ? "buffering" : "paused";
    this.anchor(position);
    try {
      await serverCast.play({ ...queue, ...handed, deviceId: this.remoteDevice, position, play, quality: streaming.quality, context: this.context });
      this.saveProgress();
      return true;
    } catch (e) {
      // Whatever the server still has is read again.
      serverCast.version = 0;
      toast.show(startProblem(e));
      return false;
    }
  }

  private pushQueue() {
    clearTimeout(this.remoteQueueTimer);
    if (!this.remote || !this.current) return;
    const queue = this.queueWindow();
    if (queue.keys.join() === this.serverKeys.join()) return;
    this.serverKeys = queue.keys;
    serverCast.replaceQueue(queue).catch((e: unknown) => {
      // Changed elsewhere (409) or gone: take what the server has.
      serverCast.version = 0;
      if (e instanceof ApiError && e.code === "stale") toast.show(m.scast_stale());
    });
  }

  private select(index: number) {
    const track = this.queue[index];
    const key = this.keys[index];
    this.index = index;
    this.played = this.played.filter((k) => k !== key);
    this.played.push(key);
    this.duration = track.durationMs / 1000;
    this.fellBack = false;
    if ("mediaSession" in navigator) {
      navigator.mediaSession.metadata = new MediaMetadata({
        title: track.title,
        artist: track.artist.name,
        album: track.album.name,
        artwork: track.hasCover
          ? [
              { src: coverUrl(track.album.id, 256, covers.rev(track.album.id, track.coverRev)), sizes: "256x256", type: "image/webp" },
              { src: coverUrl(track.album.id, 512, covers.rev(track.album.id, track.coverRev)), sizes: "512x512", type: "image/webp" },
            ]
          : [],
      });
    }
  }
}

function steering(): boolean {
  try {
    return tabStore().getItem(STEERING) !== null;
  } catch {
    return false;
  }
}

function setSteering(on: boolean) {
  try {
    if (on) tabStore().setItem(STEERING, "1");
    else tabStore().removeItem(STEERING);
  } catch {
    /* private mode */
  }
}

// Why the server could not start playing on a device.
function startProblem(e: unknown): string {
  const code = e instanceof ApiError ? e.code : undefined;
  if (code === "local_address") return m.scast_local();
  if (code === "too_many") return m.scast_too_many();
  if (code === "device_unreachable") return m.scast_unreachable();
  return m.scast_start_failed();
}

// Whether songs fail because the server can't be reached (or the session is gone).
async function serverAway(): Promise<boolean> {
  if (!navigator.onLine) return true;
  try {
    return !(await api.authStatus()).user;
  } catch {
    return true;
  }
}

export const player = new Player();
