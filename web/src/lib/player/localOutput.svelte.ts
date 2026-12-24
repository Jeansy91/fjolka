// This device's own <audio> element: the stream it plays, where a transcode
// begins, seeking in it, the device's volume and AirPlay.
import type { Track } from "../api";
import { streaming } from "../stream.svelte";
import type { DeviceOutput, SoundEvents } from "./output";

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
    });
    this.audio.addEventListener("seeking", () => !events.muted() && events.jumped(this.offset + this.audio.currentTime));
    this.audio.addEventListener("durationchange", () => {
      // Live transcodes report no or a guessed duration; the library knows better.
      if (!events.muted() && !this.transcoded && Number.isFinite(this.audio.duration)) events.duration(this.audio.duration);
    });
    this.audio.addEventListener("error", () => {
      if (events.muted() || !this.audio.getAttribute("src")) return;
      events.failed(this.transcoded);
    });
    this.audio.addEventListener("ended", () => events.ended());
    // AirPlay (Safari): the browser tells whether targets exist and whether the sound goes to one.
    this.audio.addEventListener("webkitplaybacktargetavailabilitychanged", (e) => {
      this.airplayAvailable = (e as Event & { availability?: string }).availability === "available";
    });
    this.audio.addEventListener("webkitcurrentplaybacktargetiswirelesschanged", () => {
      this.airplayActive = !!(this.audio as HTMLAudioElement & { webkitCurrentPlaybackTargetIsWireless?: boolean }).webkitCurrentPlaybackTargetIsWireless;
    });
  }

  load(track: Track, start: number, play: boolean, force: boolean) {
    const src = streaming.source(track, start, force);
    this.transcoded = src.transcoded;
    this.events.source(src.transcoded);
    // Originals are seekable, so they always start at 0 and seek locally.
    this.offset = src.transcoded ? Math.max(0, Math.round(start * 10) / 10) : 0;
    this.events.jumped(start);
    this.audio.src = src.url;
    // Before the metadata is there this becomes the position playback starts at.
    if (!src.transcoded && start > 0) this.audio.currentTime = start;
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
    if (this.transcoded && (local < 0 || !this.isSeekable(local))) {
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
  }

  /** Forget the source's offset, when the player is emptied. */
  reset() {
    this.offset = 0;
    this.transcoded = false;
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
