// The three places a song can sound: this device's audio element (localOutput),
// a receiver driven by the browser's Cast SDK (receiverOutput) and a session of
// the server (serverOutput). What the listener does in the same way with all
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

/**
 * What an output that renders the song itself, here or on a receiver, tells the
 * player. Positions are seconds into the song.
 */
export interface SoundEvents {
  /** It started to sound. */
  playing(): void;
  /** Playback moved on to `position`; `counts` says whether that much was listened to. */
  heard(position: number, counts: (delta: number) => boolean): void;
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
