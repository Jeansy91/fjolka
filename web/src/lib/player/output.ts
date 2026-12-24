// The places a song can sound: this device's audio element (localOutput) or, in
// the Android app, its native player (nativeOutput), a receiver driven by the
// browser's Cast SDK (receiverOutput) and a session of the server
// (serverOutput). What the listener does in the same way with all
// of them is here; the player asks whichever is in use.
import type { Track } from "../api";

export interface Output {
  /**
   * Point the output at the current song, starting at `start` seconds. `force`
   * asks for a transcode. The server's session takes the whole queue instead.
   */
  load(track: Track, start: number, play: boolean, force: boolean): void;
  play(): void;
  pause(): void;
  /** Jump within the current song; `playing` says whether it plays right now. */
  seek(seconds: number, playing: boolean): void;
  /** 0 to 1. */
  setVolume(volume: number): void;
}

/** This device's own output: what sounds when nothing is cast. */
export interface DeviceOutput extends Output {
  readonly airplayAvailable: boolean;
  readonly airplayActive: boolean;
  /** This device's own volume; while casting the slider is the receiver's. */
  deviceVolume: number;
  /** Sound comes back here: returns the device's volume and applies it. */
  restoreVolume(): number;
  /** Stop, e.g. because the sound goes elsewhere; `forget` when signing out. */
  silence(forget?: boolean): void;
  reset(): void;
  unlock(): void;
  showAirplayPicker(): void;
}

// A queue too long to send whole goes as a window of `max` songs that starts
// `margin` songs before the current one and is moved on near its end.

export function windowStart(index: number, length: number, max: number, margin: number): number {
  return Math.max(0, Math.min(index - margin, length - max));
}

/** Whether the song at `at` of the window `sent` is near its end and more songs follow it. */
export function nearWindowEnd(at: number, sent: readonly number[], keys: readonly number[], margin: number): boolean {
  return at > sent.length - margin && sent.at(-1) !== keys.at(-1);
}

/**
 * What an output that renders the song itself, here or on a receiver, tells the
 * player. Positions are seconds into the song.
 */
export interface SoundEvents {
  /** It started to sound. */
  playing(): void;
  /** Playback moved on to `position`; `counts` says whether that much was listened to. */
  heard(position: number, counts: (delta: number) => boolean): void;
  /** A source was loaded or taken over; `transcoded` says it is not the original file. */
  source(transcoded: boolean): void;
  /** A jump to `position`: nothing was listened to. */
  jumped(position: number): void;
  /** Nothing plays after a load that wasn't meant to start. */
  idle(): void;
  /** The song played to its end. */
  ended(): void;
  /** The current source can't be played. */
  failed(transcoded: boolean): void;
  /** Seeking needs a new stream from `start`. */
  restart(start: number, play: boolean): void;
}
