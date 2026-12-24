// A receiver driven by the browser's Cast SDK (lib/cast.svelte.ts): which media
// on it is ours, the one tab that drives it, and its reports of the position.
import type { Track } from "../api";
import { cast, type CastRunning } from "../cast.svelte";
import { covers } from "../covers.svelte";
import { streaming } from "../stream.svelte";
import type { Output, SoundEvents } from "./output";
import { ReceiverLock } from "./receiverLock";

export interface ReceiverEvents extends SoundEvents {
  /** A session started. */
  connected(): void;
  /** A session came back, with what the receiver is doing. */
  resumed(info: CastRunning | null): void;
  /** The session ended. */
  disconnected(): void;
  /** Another tab took the receiver. */
  lost(): void;
  /** Our song stopped sounding on the receiver. */
  stopped(): void;
  /** A load is on its way; `play` says whether it will sound. */
  starting(play: boolean): void;
  volume(volume: number): void;
  /** Where the player is in the song. */
  position(): number;
}

export class ReceiverOutput implements Output {
  /** The receiver plays our current song (we loaded or took over its media). */
  owned = false;
  /** Wall clock of the last receiver position, to tell playing from seeking. */
  lastReportAt = 0;
  // Bumped on every load on the receiver, so answers to older loads are dropped.
  private gen = 0;
  // A transcode begins `offset` seconds into the track.
  private offset = 0;
  private transcoded = false;
  private events: ReceiverEvents;
  private lock: ReceiverLock;

  constructor(events: ReceiverEvents) {
    this.events = events;
    this.lock = new ReceiverLock(() => events.lost());
    cast.attach({
      connected: () => events.connected(),
      resumed: (info) => events.resumed(info),
      disconnected: () => events.disconnected(),
      time: (t) => this.time(t),
      playing: (p) => {
        if (!this.owned) return;
        if (p) events.playing();
        else events.stopped();
      },
      finished: () => this.owned && events.ended(),
      failed: () => this.owned && events.failed(this.transcoded),
      volume: (v) => events.volume(v),
    });
  }

  /** Play the song on the receiver, starting at `start` seconds. */
  async load(track: Track, start: number, play: boolean, force: boolean) {
    const src = streaming.castSource(track, start, force);
    this.transcoded = src.transcoded;
    this.events.source(src.transcoded);
    this.offset = src.transcoded ? Math.max(0, Math.round(start * 10) / 10) : 0;
    this.events.jumped(start);
    this.lastReportAt = Date.now();
    const gen = ++this.gen;
    this.owned = true;
    this.lock.hold();
    this.events.starting(play);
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
    if (gen === this.gen && !ok && cast.connected) {
      this.events.idle();
      this.events.failed(this.transcoded);
    }
  }

  play() {
    cast.play();
  }

  pause() {
    if (this.owned) cast.pause();
  }

  seek(seconds: number, playing: boolean) {
    // Another tab's media stays as it is; play starts ours from here.
    if (!this.owned) return;
    this.events.jumped(seconds);
    // Transcodes start anew at the position; originals seek on the receiver.
    if (this.transcoded) this.events.restart(seconds, playing);
    else cast.seek(seconds);
  }

  setVolume(volume: number) {
    cast.setVolume(volume);
  }

  /** Take over media the receiver already plays. Returns the position in the song. */
  adopt(info: CastRunning): number {
    this.gen++;
    this.owned = true;
    this.transcoded = info.transcoded;
    this.events.source(info.transcoded);
    this.offset = info.transcoded ? info.start : 0;
    this.lastReportAt = Date.now();
    return this.offset + info.time;
  }

  /** Take the receiver only if no other tab has it. */
  claim(): Promise<boolean> {
    return this.lock.claim();
  }

  /** Its media is not ours (any more); a load still under way is dropped. */
  disown() {
    this.owned = false;
    this.gen++;
  }

  /** Let go of the receiver: nothing on it is ours, and other tabs may have it. */
  release() {
    this.disown();
    this.lock.release();
  }

  /** `release`, stopping our song first. */
  stop() {
    this.gen++;
    if (this.owned) cast.stop();
    this.release();
  }

  // The receiver reports its position about once a second. Playing moves it
  // forward by about the time that passed; a seek jumps and doesn't count as listening.
  private time(seconds: number) {
    if (!this.owned) return;
    const t = this.offset + seconds;
    // The SDK resets to 0 when a session ends; real zeros are set by us first.
    if (t === 0 && this.events.position() > 2) return;
    const now = Date.now();
    const since = now - this.lastReportAt;
    this.lastReportAt = now;
    this.events.heard(t, (delta) => delta <= since / 1000 + 1);
  }
}
