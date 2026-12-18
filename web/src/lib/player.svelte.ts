// The audio player. The <audio> element lives outside the component tree,
// so playback survives navigation and language switches.
import { api, coverUrl, type RadioKind, type RadioReason, type Track } from "./api";
import { discoveryRange } from "./discoveryRange.svelte";
import { cast } from "./cast.svelte";
import { covers } from "./covers.svelte";
import { streaming } from "./stream.svelte";

// A play shorter than this isn't reported (accidental clicks).
const MIN_REPORT_MS = 1000;

// A radio fetches its next batch when this many songs or fewer are left.
const RADIO_REFILL_AT = 5;
// How many song IDs a radio request excludes (the server accepts 500).
const RADIO_EXCLUDE_MAX = 500;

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
  /** Whether the songs play on a Chromecast instead of this device. */
  get casting(): boolean {
    return cast.connected;
  }

  /** Where the queue came from, e.g. "album:12"; stored with plays. */
  context = "";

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
  private startedAt = new Date();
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
    this.audio.addEventListener("play", () => cast.connected || (this.playing = true));
    this.audio.addEventListener("pause", () => cast.connected || (this.playing = false));
    this.audio.addEventListener("timeupdate", () => {
      if (cast.connected) return;
      const t = this.offset + this.audio.currentTime;
      const delta = t - this.lastTime;
      if (delta > 0 && delta < 2) this.listenedMs += delta * 1000;
      this.lastTime = t;
      this.currentTime = t;
    });
    this.audio.addEventListener("seeking", () => !cast.connected && (this.lastTime = this.offset + this.audio.currentTime));
    this.audio.addEventListener("durationchange", () => {
      // Live transcodes report no or a guessed duration; the library knows better.
      if (!cast.connected && !this.transcoded && Number.isFinite(this.audio.duration)) this.duration = this.audio.duration;
    });
    // The browser couldn't play the original (e.g. ALAC in Chrome): try a transcode once.
    this.audio.addEventListener("error", () => {
      if (!this.current || this.transcoded || this.fellBack || !streaming.available || !this.audio.getAttribute("src")) return;
      this.fellBack = true;
      this.setSource(this.currentTime, true, true);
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
      disconnected: () => this.castDisconnected(),
      time: (t) => this.castTime(t),
      playing: (p) => (this.playing = p),
      finished: () => {
        this.report(false);
        this.next(true);
      },
      failed: () => {
        // Like the browser: try a transcode once.
        if (!this.current || this.transcoded || this.fellBack || !streaming.available) return;
        this.fellBack = true;
        this.setSource(this.currentTime, true, true);
      },
      volume: (v) => (this.volume = v),
    });
    // Closing the tab still records what was heard.
    addEventListener("pagehide", () => this.report(true, true));

    if ("mediaSession" in navigator) {
      const ms = navigator.mediaSession;
      ms.setActionHandler("play", () => this.play());
      ms.setActionHandler("pause", () => this.pause());
      ms.setActionHandler("previoustrack", () => this.previous());
      ms.setActionHandler("nexttrack", () => this.next());
      ms.setActionHandler("seekto", (d) => d.seekTime !== undefined && this.seek(d.seekTime));
    }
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
   */
  playTracks(tracks: Track[], start = 0, context = "", suggestions?: (RadioReason | undefined)[]) {
    if (tracks.length === 0) return;
    this.stopRadio();
    this.startQueue(tracks, start, context);
    if (suggestions) this.keys.forEach((k, i) => suggestions[i] && (this.suggested[k] = suggestions[i]));
  }

  private startQueue(tracks: Track[], start: number, context: string) {
    this.report(true);
    // A copy: the queue is edited in place and must not change the caller's list.
    this.queue = [...tracks];
    this.keys = tracks.map(() => this.nextKey++);
    this.context = context;
    this.reasons = {};
    this.suggested = {};
    this.load(Math.min(Math.max(start, 0), tracks.length - 1));
  }

  /**
   * Start a song or artist radio and play its first batch. Resolves to false
   * when the radio has no songs. Errors are thrown (nothing changes then).
   */
  async startRadio(kind: RadioKind, id: number): Promise<boolean> {
    const gen = ++this.radioGen;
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
    this.refillRadio();
    return true;
  }

  /** Leave radio mode. The queue and the current song stay as they are. */
  stopRadio() {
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
    } catch {
      // The next song change tries again.
    } finally {
      if (gen === this.radioGen) this.radioLoading = false;
    }
  }

  /** Play the songs in random order. */
  shuffle(tracks: Track[], context = "") {
    const t = [...tracks];
    for (let i = t.length - 1; i > 0; i--) {
      const j = Math.floor(Math.random() * (i + 1));
      [t[i], t[j]] = [t[j], t[i]];
    }
    this.playTracks(t, 0, context);
  }

  /** Insert songs right after the current one. Starts playing if nothing is queued. */
  playNext(tracks: Track[]) {
    if (!tracks.length) return;
    if (!this.current) return this.playTracks(tracks);
    const at = this.index + 1;
    this.queue.splice(at, 0, ...tracks);
    this.keys.splice(at, 0, ...tracks.map(() => this.nextKey++));
  }

  /** Append songs to the end of the queue. Starts playing if nothing is queued. */
  enqueue(tracks: Track[]) {
    if (!tracks.length) return;
    if (!this.current) return this.playTracks(tracks);
    this.queue.push(...tracks);
    this.keys.push(...tracks.map(() => this.nextKey++));
  }

  /** Remove an upcoming song. The current one can't be removed here. */
  remove(index: number) {
    if (index <= this.index || index >= this.queue.length) return;
    this.queue.splice(index, 1);
    this.keys.splice(index, 1);
    this.refillRadio();
  }

  /** Move an upcoming song to another upcoming position. */
  move(from: number, to: number) {
    const n = this.queue.length;
    if (from <= this.index || to <= this.index || from >= n || to >= n || from === to) return;
    const [t] = this.queue.splice(from, 1);
    const [k] = this.keys.splice(from, 1);
    this.queue.splice(to, 0, t);
    this.keys.splice(to, 0, k);
  }

  /** Drop everything after the current song. */
  clearUpcoming() {
    this.queue.splice(this.index + 1);
    this.keys.splice(this.index + 1);
    this.refillRadio();
  }

  playAt(index: number) {
    if (index < 0 || index >= this.queue.length) return;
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
    if (cast.connected) cast.play();
    else this.audio.play().catch(() => {});
  }

  pause() {
    if (cast.connected) cast.pause();
    else this.audio.pause();
  }

  /** Open the AirPlay picker (Safari). */
  showAirplayPicker() {
    (this.audio as HTMLAudioElement & { webkitShowPlaybackTargetPicker?: () => void }).webkitShowPlaybackTargetPicker?.();
  }

  /** Skip to the next track. `reported` is set when the current one already ended. */
  next(reported = false) {
    if (!reported) this.report(true);
    if (this.index + 1 < this.queue.length) this.load(this.index + 1);
    else if (cast.connected) {
      // The receiver is done with the media; show the last song again, paused.
      this.report(true);
      this.setSource(0, false);
    } else {
      this.audio.pause();
      this.seek(0);
    }
  }

  previous() {
    // Like most players: restart the song unless we are at its beginning.
    if (this.currentTime > 3 || this.index <= 0) this.seek(0);
    else {
      this.report(true);
      this.load(this.index - 1);
    }
  }

  seek(seconds: number) {
    if (!Number.isFinite(seconds) || !this.current) return;
    seconds = Math.max(0, seconds);
    this.currentTime = seconds;
    if (cast.connected) {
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
    if (cast.connected) return this.setRemoteSource(track, start, play, force);
    const src = streaming.source(track, start, force || this.fellBack);
    this.transcoded = src.transcoded;
    // Originals are seekable, so they always start at 0 and seek locally.
    this.offset = src.transcoded ? Math.max(0, Math.round(start * 10) / 10) : 0;
    this.lastTime = start;
    this.audio.src = src.url;
    if (!src.transcoded && start > 0) this.audio.currentTime = start;
    if (play) this.audio.play().catch(() => (this.playing = false));
  }

  setVolume(v: number) {
    this.volume = Math.min(Math.max(v, 0), 1);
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
      autoplay: play,
    });
    if (gen === this.castGen && !ok && cast.connected) this.playing = false;
  }

  // A session started: the current song goes on playing on the receiver, where it was.
  private castConnected() {
    this.localVolume = this.volume;
    const wasPlaying = this.playing;
    const at = this.currentTime;
    this.audio.pause();
    // Nothing more is buffered here; the receiver loads the song itself.
    this.audio.removeAttribute("src");
    this.audio.load();
    this.playing = false;
    if (this.current) this.setSource(at, wasPlaying);
  }

  // The session ended: continue here at the receiver's last position, playing or paused as it was.
  private castDisconnected() {
    this.castGen++;
    this.volume = this.localVolume;
    this.audio.volume = this.volume;
    const wasPlaying = this.playing;
    this.playing = false;
    if (this.current) this.setSource(this.currentTime, wasPlaying);
  }

  // The receiver reports its position about once a second. Playing moves it
  // forward by about the time that passed; a seek jumps and doesn't count as listening.
  private castTime(seconds: number) {
    const t = this.offset + seconds;
    // The SDK resets to 0 when a session ends; real zeros are set by us first.
    if (t === 0 && this.currentTime > 2) return;
    const now = Date.now();
    const delta = t - this.lastTime;
    if (delta > 0 && delta <= (now - this.castTick) / 1000 + 1) this.listenedMs += delta * 1000;
    this.castTick = now;
    this.lastTime = t;
    this.currentTime = t;
  }

  /** Stop and forget the queue, e.g. on sign-out. */
  reset() {
    this.stopRadio();
    this.report(true);
    this.castGen++;
    cast.stop();
    this.audio.pause();
    this.audio.removeAttribute("src");
    this.audio.load();
    this.queue = [];
    this.keys = [];
    this.suggested = {};
    this.index = -1;
    this.offset = 0;
    this.transcoded = false;
    this.currentTime = 0;
    this.duration = 0;
  }

  /**
   * Report the current track's play once. `movedOn` means the listener left
   * the track before it ended, which counts as a skip.
   */
  private report(movedOn: boolean, beacon = false) {
    const track = this.current;
    const played = Math.round(this.listenedMs);
    this.listenedMs = 0;
    if (!track || played < MIN_REPORT_MS) return;
    const play = {
      trackId: track.id,
      startedAt: this.startedAt.toISOString(),
      playedMs: played,
      durationMs: track.durationMs,
      skipped: movedOn && played < track.durationMs * 0.9,
      context: this.context,
    };
    if (beacon && navigator.sendBeacon) {
      navigator.sendBeacon("/api/plays", new Blob([JSON.stringify(play)], { type: "application/json" }));
    } else {
      api.recordPlay(play).catch(() => {});
    }
  }

  private load(index: number) {
    const track = this.queue[index];
    this.index = index;
    this.listenedMs = 0;
    this.startedAt = new Date();
    this.currentTime = 0;
    this.duration = track.durationMs / 1000;
    this.fellBack = false;
    this.setSource(0, true);
    this.refillRadio();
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

export const player = new Player();
