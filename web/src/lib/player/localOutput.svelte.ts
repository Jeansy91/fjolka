// This device's own <audio> element: the stream it plays, where a transcode
// begins, seeking in it, the next songs fetched ahead, the device's volume and
// AirPlay.
import type { Track } from "../api";
import { streaming } from "../stream.svelte";
import type { DeviceOutput, SoundEvents } from "./output";
import { Preloader } from "./preloader";

// So many songs after the current one are fetched ahead.
const PRELOAD_SONGS = 3;
// This much of the song that plays must be there for the next ones to be fetched.
// What is on its way when the download is held still arrives and slows the
// current song down, so there has to be some reserve.
const AHEAD_SECONDS = 15;
// So long a song has to play first where the browser only says it has enough.
const PLAYED_SECONDS = 5;
// HTMLMediaElement.NETWORK_IDLE.
const HAVE_ALL_IT_WANTS = 1;

export interface LocalEvents extends SoundEvents {
  /** While casting the local element is silent and its events don't count. */
  muted(): boolean;
  /** `fromOutside`: by the headset or the system; the end and errors are not that. */
  paused(fromOutside: boolean): void;
  duration(seconds: number): void;
  /** Changes with every new source, so that a late answer about an old one is dropped. */
  generation(): number;
  /** The browser didn't start the song; `name` is the error's. */
  refused(name: string | undefined): void;
  /** Up to `count` songs that come after the current one. */
  upcoming(count: number): Track[];
}

export class LocalOutput implements DeviceOutput {
  /** AirPlay targets are in reach (Safari only). The sound still comes from our own audio element. */
  airplayAvailable = $state(false);
  /** The audio is playing on an AirPlay target right now. */
  airplayActive = $state(false);
  /** This device's own volume; while casting the slider is the receiver's. */
  deviceVolume = 1;

  private audio: HTMLAudioElement;
  // A transcode started with ?start= begins at `offset` seconds into the
  // track, and live transcodes can't seek past what has arrived; seeking
  // there restarts the stream at the new position.
  private offset = 0;
  private transcoded = false;
  private preloader = new Preloader();
  // The song's length by the library, and what played of the current source.
  private length = 0;
  private played = 0;
  private lastTime = 0;
  private events: LocalEvents;

  constructor(events: LocalEvents) {
    this.events = events;
    this.audio = new Audio();
    this.audio.preload = "auto";
    this.audio.setAttribute("x-webkit-airplay", "allow");
    try {
      const v = Number(localStorage.getItem("fjolka.volume"));
      if (Number.isFinite(v) && v >= 0 && v <= 1 && localStorage.getItem("fjolka.volume") !== null) this.deviceVolume = v;
    } catch {
      /* ignore */
    }
    this.audio.volume = this.deviceVolume;
    this.listen();
  }

  private listen() {
    const events = this.events;
    this.audio.addEventListener("play", () => {
      if (events.muted()) return;
      events.playing();
    });
    this.audio.addEventListener("pause", () => {
      if (events.muted()) return;
      events.paused(!this.audio.ended && !this.audio.error);
    });
    this.audio.addEventListener("timeupdate", () => {
      if (events.muted() || !this.audio.getAttribute("src")) return;
      events.heard(this.offset + this.audio.currentTime, (delta) => delta < 2);
      const delta = this.audio.currentTime - this.lastTime;
      if (delta > 0 && delta < 2) this.played += delta;
      this.lastTime = this.audio.currentTime;
      this.preload();
    });
    this.audio.addEventListener("seeking", () => !events.muted() && events.jumped(this.offset + this.audio.currentTime));
    this.audio.addEventListener("durationchange", () => {
      // Live transcodes report no or a guessed duration; the library knows better.
      if (!events.muted() && !this.transcoded && Number.isFinite(this.audio.duration)) events.duration(this.audio.duration);
    });
    this.audio.addEventListener("error", () => {
      if (events.muted() || !this.audio.getAttribute("src")) return;
      // A broken copy: the song is streamed normally before it counts as failing.
      if (this.preloader.playing) {
        this.preloader.dropCurrent();
        return this.restartHere();
      }
      events.failed(this.transcoded);
    });
    this.audio.addEventListener("ended", () => events.ended());
    // AirPlay (Safari): the browser tells whether targets exist and whether the sound goes to one.
    this.audio.addEventListener("webkitplaybacktargetavailabilitychanged", (e) => {
      this.airplayAvailable = (e as Event & { availability?: string }).availability === "available";
    });
    this.audio.addEventListener("webkitcurrentplaybacktargetiswirelesschanged", () => {
      this.airplayActive = !!(this.audio as HTMLAudioElement & { webkitCurrentPlaybackTargetIsWireless?: boolean }).webkitCurrentPlaybackTargetIsWireless;
      if (!this.airplayActive) return;
      // AirPlay receivers can't load blob: URLs.
      if (this.preloader.playing) this.restartHere();
      else this.preloader.clear();
    });
  }

  private restartHere() {
    this.events.restart(this.offset + this.audio.currentTime, !this.audio.paused);
  }

  // Fetch the next songs while this one plays.
  private preload() {
    const saveData = (navigator as Navigator & { connection?: { saveData?: boolean } }).connection?.saveData;
    if (this.audio.paused || this.airplayActive || saveData) return;
    const urls = this.events.upcoming(PRELOAD_SONGS).map((track) => streaming.source(track).url);
    this.preloader.want(urls, () => this.calm());
  }

  // Whether the song that plays can spare the bandwidth.
  private calm(): boolean {
    const audio = this.audio;
    if (audio.paused || this.preloader.playing) return true;
    if (audio.readyState < 3) return false;
    const t = audio.currentTime;
    const r = audio.buffered;
    const end = !this.transcoded && Number.isFinite(audio.duration) ? audio.duration : this.length - this.offset;
    for (let i = 0; i < r.length; i++) {
      if (t >= r.start(i) && t <= r.end(i) && (r.end(i) >= t + AHEAD_SECONDS || r.end(i) >= end - 0.5)) return true;
    }
    // A live transcode is only buffered a little ahead: the browser being idle tells that it has what it wants.
    return audio.networkState === HAVE_ALL_IT_WANTS && this.played >= PLAYED_SECONDS;
  }

  load(track: Track, start: number, play: boolean, force: boolean) {
    const src = streaming.source(track, start, force);
    // A copy is the whole song, asked for without a start.
    const copy = this.preloader.take(this.airplayActive ? null : streaming.source(track, 0, force).url);
    this.transcoded = src.transcoded;
    this.events.source(src.transcoded);
    // Originals and copies are seekable, so they always start at 0 and seek locally.
    const seekLocally = !!copy || !src.transcoded;
    this.offset = seekLocally ? 0 : Math.max(0, Math.round(start * 10) / 10);
    this.length = track.durationMs / 1000;
    this.played = 0;
    this.lastTime = seekLocally ? start : 0;
    this.events.jumped(start);
    this.audio.src = copy ?? src.url;
    this.preloader.release();
    // Before the metadata is there this becomes the position playback starts at.
    if (seekLocally && start > 0) this.audio.currentTime = start;
    if (play) this.play();
    else this.events.idle();
  }

  play() {
    const gen = this.events.generation();
    this.audio.play().catch((e: unknown) => {
      // A newer source or a pause ended this attempt; it says nothing about the current one.
      const name = (e as Error | undefined)?.name;
      if (gen !== this.events.generation() || name === "AbortError") return;
      this.events.refused(name);
    });
  }

  pause() {
    this.audio.pause();
  }

  seek(seconds: number) {
    const local = seconds - this.offset;
    if (this.transcoded && !this.preloader.playing && (local < 0 || !this.isSeekable(local))) {
      this.events.restart(seconds, !this.audio.paused);
      return;
    }
    this.audio.currentTime = local;
  }

  private isSeekable(t: number): boolean {
    const r = this.audio.seekable;
    for (let i = 0; i < r.length; i++) if (t >= r.start(i) && t <= r.end(i)) return true;
    return false;
  }

  setVolume(volume: number) {
    this.deviceVolume = volume;
    this.audio.volume = volume;
    try {
      localStorage.setItem("fjolka.volume", String(volume));
    } catch {
      /* ignore */
    }
  }

  /** Sound comes back here: the element gets the device's volume again, which is returned. */
  restoreVolume(): number {
    this.audio.volume = this.deviceVolume;
    return this.deviceVolume;
  }

  /** Stop the element; nothing more is buffered here. */
  silence() {
    this.audio.pause();
    this.audio.removeAttribute("src");
    this.audio.load();
    this.preloader.clear();
  }

  /** Forget the source's offset, when the player is emptied. */
  reset() {
    this.offset = 0;
    this.transcoded = false;
    this.preloader.clear();
  }

  /** Call inside a click whose song only starts after a request: Safari then lets the element play. */
  unlock() {
    if (!this.audio.getAttribute("src")) this.audio.load();
  }

  /** Open the AirPlay picker (Safari). */
  showAirplayPicker() {
    (this.audio as HTMLAudioElement & { webkitShowPlaybackTargetPicker?: () => void }).webkitShowPlaybackTargetPicker?.();
  }
}

/**
 * For a start the browser refused: calls `run` with the first click that isn't
 * in the player and doesn't start something else. Returns how to call it off.
 */
export function onClickOutsidePlayer(run: () => void): () => void {
  // On window, so the page's own handlers ran first.
  const onclick = (e: MouseEvent) => {
    if (e.composedPath().some((n) => n instanceof HTMLElement && n.tagName === "FOOTER")) return;
    run();
  };
  addEventListener("click", onclick);
  return () => removeEventListener("click", onclick);
}
