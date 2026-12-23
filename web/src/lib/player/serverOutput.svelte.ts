// Casting through the server: the third output, next to the local element and
// the Cast SDK. The server holds the queue and plays it; this tab mirrors the
// session and sends what the listener does. lib/serverCast.svelte.ts wraps the
// API.
import { api, ApiError, type CastLast, type CastSession } from "../api";
import { cast } from "../cast.svelte";
import { m } from "../paraglide/messages.js";
import { serverCast, type ServerCastHandlers } from "../serverCast.svelte";
import { streaming } from "../stream.svelte";
import { toast } from "../toast.svelte";
import type { Output } from "./output";
import type { PlayQueue } from "./queue.svelte";

// Queue edits go to the server's session a moment after they are made.
const REMOTE_QUEUE_MS = 400;
// The server takes this many songs; a longer queue is sent as a window that
// starts a bit before the current song and is moved on near its end.
const REMOTE_QUEUE_MAX = 5000;
const REMOTE_QUEUE_MARGIN = 100;
// How often the position is moved on between two readings of the session.
const REMOTE_TICK_MS = 500;

/** What the output needs of the player: the queue it sends and the state it mirrors. */
export interface ServerHost {
  queue: Readonly<Pick<PlayQueue, "tracks" | "keys" | "index" | "current">>;
  context(): string;
  duration(): number;
  position(): number;
  /** The session is at `seconds`. */
  moveTo(seconds: number): void;
  /** What was just asked of the session is shown right away. */
  intend(play: boolean): void;
  /** Something worth storing happened. */
  save(): void;
}

/** A play handed over to the server, which goes on counting it. */
export interface HandedPlay {
  startedAt: string;
  listenedMs: number;
}

export class ServerOutput implements Output {
  /** The server plays on a Chromecast and this tab controls it. */
  active = $state(false);
  /** The device the session plays on. */
  device = "";
  private status: CastSession["status"] = "paused";
  // The session played while this tab watched; only then may a radio restart it.
  private ran = false;
  // The keys of the queue the server has.
  private keys: number[] = [];
  // The position at a moment, to count on from.
  private anchored = { position: 0, at: 0 };
  private ticker: ReturnType<typeof setInterval> | undefined;
  private queueTimer: ReturnType<typeof setTimeout> | undefined;
  // The first reading of the session after signing in (or asking to join it)
  // takes it over even while something plays here.
  private joinNext = true;
  private host: ServerHost;

  constructor(host: ServerHost) {
    this.host = host;
  }

  get deviceName(): string {
    return serverCast.session?.deviceName ?? "";
  }

  /** The session as last read or answered. */
  get session(): CastSession | null {
    return serverCast.session;
  }

  /** The keys of the queue the server has, as of the last time it was sent or read. */
  get sentKeys(): number[] {
    return this.keys;
  }

  /** The last known status is "ended". */
  get ended(): boolean {
    return this.status === "ended";
  }

  /** The session ran out of songs after it had played here: more songs may start it again. */
  get ranOut(): boolean {
    return this.active && this.ran && this.ended;
  }

  // Watching the session.

  watch(handlers: ServerCastHandlers) {
    serverCast.start(handlers);
  }

  unwatch() {
    serverCast.stop();
    this.joinNext = true;
  }

  /** Read the session now and take it over, whatever plays here. */
  rejoin() {
    this.joinNext = true;
    serverCast.version = 0;
    serverCast.refresh();
  }

  /**
   * At page load (or when asked) the session wins. Later only one that is
   * playing is taken over, and only while nothing plays here (`idle`): a paused
   * one, e.g. left behind by a takeover, must not replace this device's own queue.
   */
  mayJoin(session: CastSession, idle: boolean): boolean {
    if (cast.connected) return false;
    const running = session.status === "playing" || session.status === "buffering" || session.status === "connecting";
    return this.joinNext || (running && idle);
  }

  /** A reading was handled, or the listener chose otherwise: no longer the first one. */
  joinedOrNot() {
    this.joinNext = false;
  }

  // Taking part.

  enter() {
    this.active = true;
    this.ran = false;
    this.ticker = setInterval(() => {
      if (this.status !== "playing") return;
      const { position, at } = this.anchored;
      this.host.moveTo(Math.min(this.host.duration(), position + (performance.now() - at) / 1000));
    }, REMOTE_TICK_MS);
  }

  leave() {
    this.active = false;
    clearInterval(this.ticker);
    clearTimeout(this.queueTimer);
    this.keys = [];
    serverCast.version = 0;
  }

  /** Stops the session for this tab to go on with it. */
  takeBack(): Promise<CastLast | null> {
    return serverCast.takeBack();
  }

  /** Stops the session. */
  stop() {
    serverCast.command("stop");
  }

  /** `stop`, sent right away, before the sign-in is gone. */
  stopNow() {
    api.castCommand("stop").catch(() => {});
  }

  // Following the session.

  /** Whether the session's queue is another one than the player has. */
  hasNewQueue(session: CastSession): boolean {
    return !!session.tracks?.length && session.queueVersion !== serverCast.version;
  }

  /** The player took the session's queue: it is the server's already, nothing to send. */
  adopted(keys: number[], version: number) {
    clearTimeout(this.queueTimer);
    this.keys = keys;
    serverCast.version = version;
  }

  /** Note a reading; returns where its current song is in our queue (-1 if not there). */
  observe(session: CastSession): number {
    this.device = session.deviceId;
    this.status = session.status;
    if (session.status !== "ended") this.ran = true;
    return this.host.queue.keys.indexOf(this.keys[session.index]);
  }

  /** Near the end of the window: the next part of a very long queue is to be sent. */
  needsNextWindow(session: CastSession): boolean {
    return session.index > this.keys.length - REMOTE_QUEUE_MARGIN && this.keys.at(-1) !== this.host.queue.keys.at(-1);
  }

  /** The session is at `position` right now. */
  anchor(position: number) {
    this.host.moveTo(position);
    this.anchored = { position, at: performance.now() };
  }

  // What the listener does.

  load(_track: unknown, start: number, play: boolean) {
    void this.start(start, play);
  }

  play() {
    this.setPlaying(true);
  }

  pause() {
    this.setPlaying(false);
  }

  private setPlaying(play: boolean) {
    this.host.intend(play);
    this.status = play ? "playing" : "paused";
    this.anchor(this.host.position());
    serverCast.command(play ? "play" : "pause");
    this.host.save();
  }

  seek(seconds: number) {
    this.anchor(seconds);
    serverCast.slide("seek", seconds);
  }

  setVolume(volume: number) {
    serverCast.slide("volume", volume);
  }

  /** "next" on the last song: the session shows it again, paused. */
  stopAtEnd() {
    this.status = "paused";
    this.anchor(0);
    serverCast.command("next");
  }

  /** Go to another song of the queue, which the player has made current. */
  skip(action: "next" | "previous" | "jump") {
    this.status = "buffering";
    this.anchor(0);
    // Edits still waiting go first, so both mean the same song.
    this.pushQueue();
    const at = this.keys.indexOf(this.host.queue.keys[this.host.queue.index]);
    if (at < 0) void this.start(0, true);
    else serverCast.command(action, action === "jump" ? at : undefined);
  }

  // The queue.

  /** Send an edit a moment later. */
  queueChanged() {
    if (!this.active) return;
    clearTimeout(this.queueTimer);
    this.queueTimer = setTimeout(() => this.pushQueue(), REMOTE_QUEUE_MS);
  }

  private queueWindow() {
    const { tracks, keys, index } = this.host.queue;
    const from = Math.max(0, Math.min(index - REMOTE_QUEUE_MARGIN, tracks.length - REMOTE_QUEUE_MAX));
    return {
      trackIds: tracks.slice(from, from + REMOTE_QUEUE_MAX).map((t) => t.id),
      keys: keys.slice(from, from + REMOTE_QUEUE_MAX),
      index: index - from,
    };
  }

  /**
   * Sends the queue with the current song at `position`: a new session, another
   * device or other songs. False if it failed (and says so).
   */
  async start(position: number, play: boolean, handed?: HandedPlay): Promise<boolean> {
    clearTimeout(this.queueTimer);
    const queue = this.queueWindow();
    this.keys = queue.keys;
    this.host.intend(play);
    this.status = play ? "buffering" : "paused";
    this.anchor(position);
    try {
      await serverCast.play({ ...queue, ...handed, deviceId: this.device, position, play, quality: streaming.quality, context: this.host.context() });
      this.host.save();
      return true;
    } catch (e) {
      // Whatever the server still has is read again.
      serverCast.version = 0;
      toast.show(startProblem(e));
      return false;
    }
  }

  private pushQueue() {
    clearTimeout(this.queueTimer);
    if (!this.active || !this.host.queue.current) return;
    const queue = this.queueWindow();
    if (queue.keys.join() === this.keys.join()) return;
    this.keys = queue.keys;
    serverCast.replaceQueue(queue).catch((e: unknown) => {
      // Changed elsewhere (409) or gone: take what the server has.
      serverCast.version = 0;
      if (e instanceof ApiError && e.code === "stale") toast.show(m.scast_stale());
    });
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
