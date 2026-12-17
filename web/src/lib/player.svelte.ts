// The audio player. The <audio> element lives outside the component tree,
// so playback survives navigation and language switches.
import { api, coverUrl, type Track } from "./api";
import { covers } from "./covers.svelte";
import { streaming } from "./stream.svelte";

// A play shorter than this isn't reported (accidental clicks).
const MIN_REPORT_MS = 1000;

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

  /** Where the queue came from, e.g. "album:12"; stored with plays. */
  context = "";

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

  constructor() {
    this.audio = new Audio();
    this.audio.preload = "auto";
    try {
      const v = Number(localStorage.getItem("fjolka.volume"));
      if (Number.isFinite(v) && v >= 0 && v <= 1 && localStorage.getItem("fjolka.volume") !== null) this.volume = v;
    } catch {
      /* ignore */
    }
    this.audio.volume = this.volume;
    this.audio.addEventListener("play", () => (this.playing = true));
    this.audio.addEventListener("pause", () => (this.playing = false));
    this.audio.addEventListener("timeupdate", () => {
      const t = this.offset + this.audio.currentTime;
      const delta = t - this.lastTime;
      if (delta > 0 && delta < 2) this.listenedMs += delta * 1000;
      this.lastTime = t;
      this.currentTime = t;
    });
    this.audio.addEventListener("seeking", () => (this.lastTime = this.offset + this.audio.currentTime));
    this.audio.addEventListener("durationchange", () => {
      // Live transcodes report no or a guessed duration; the library knows better.
      if (!this.transcoded && Number.isFinite(this.audio.duration)) this.duration = this.audio.duration;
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
    // Closing the tab still records what was heard.
    addEventListener("pagehide", () => this.report(true, true));

    if ("mediaSession" in navigator) {
      const ms = navigator.mediaSession;
      ms.setActionHandler("play", () => this.audio.play());
      ms.setActionHandler("pause", () => this.audio.pause());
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

  /** Replace the queue and start playing at `start`. */
  playTracks(tracks: Track[], start = 0, context = "") {
    if (tracks.length === 0) return;
    this.report(true);
    // A copy: the queue is edited in place and must not change the caller's list.
    this.queue = [...tracks];
    this.keys = tracks.map(() => this.nextKey++);
    this.context = context;
    this.load(Math.min(Math.max(start, 0), tracks.length - 1));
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
  }

  playAt(index: number) {
    if (index < 0 || index >= this.queue.length) return;
    this.report(true);
    this.load(index);
  }

  toggle() {
    if (!this.current) return;
    if (this.audio.paused) this.audio.play().catch(() => {});
    else this.audio.pause();
  }

  /** Skip to the next track. `reported` is set when the current one already ended. */
  next(reported = false) {
    if (!reported) this.report(true);
    if (this.index + 1 < this.queue.length) this.load(this.index + 1);
    else {
      this.audio.pause();
      this.seek(0);
    }
  }

  previous() {
    // Like most players: restart the song unless we are at its beginning.
    if (this.audio.currentTime > 3 || this.index <= 0) this.seek(0);
    else {
      this.report(true);
      this.load(this.index - 1);
    }
  }

  seek(seconds: number) {
    if (!Number.isFinite(seconds) || !this.current) return;
    seconds = Math.max(0, seconds);
    this.currentTime = seconds;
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
    this.audio.volume = this.volume;
    try {
      localStorage.setItem("fjolka.volume", String(this.volume));
    } catch {
      /* ignore */
    }
  }

  /** Stop and forget the queue, e.g. on sign-out. */
  reset() {
    this.report(true);
    this.audio.pause();
    this.audio.removeAttribute("src");
    this.audio.load();
    this.queue = [];
    this.keys = [];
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
