// The pure parts of playback across devices: what this device tells the server
// and when, and the state another device's queue is continued from.
import { parsePlaybackState, PLAYBACK_VERSION, type PlaybackState, type ProgressState, type QueueState } from "./playbackState.ts";

// While nothing else happens, the position is sent this often.
const HEARTBEAT_MS = 10_000;
// A position this far from where it should be by now is a seek.
const SEEK_MS = 3000;
const RETRY_MS = 2000;
const RETRY_MAX_MS = 60_000;
// A request sent while the page closes is limited to 64 KiB.
const FINAL_PLAYED_MAX = 1000;

/** What the player has to tell. */
export interface Shared {
  /** Changes with the queue; empty while a change is not stored yet. */
  queueId: string;
  trackId: number;
  queueLength: number;
  progress: ProgressState;
  queue: () => QueueState;
}

export interface Report {
  queue?: QueueState;
  state: { progress: ProgressState; trackId: number; playing: boolean; positionMs: number; queueLength: number };
}

export interface PublisherOptions {
  read(): Shared | null;
  /** Whether this tab is still the one that plays; asked before a retry. */
  owns(): boolean;
  send(report: Report, signal: AbortSignal): Promise<void>;
  now?: () => number;
  /** Calls `fn` later; returns what cancels that. */
  wait?: (fn: () => void, ms: number) => () => void;
}

interface Sent {
  queueId: string;
  trackId: number;
  index: number;
  playing: boolean;
  positionMs: number;
  at: number;
  server: boolean;
}

// Steering the server's cast session (see player.share); not part of the stored state.
const onServer = (p: ProgressState & { server?: boolean }) => p.server === true;

interface Waiter {
  resolve(): void;
  reject(reason: unknown): void;
}

function stateOf(s: Shared): Report["state"] {
  return {
    progress: s.progress,
    trackId: s.trackId,
    playing: s.progress.playing,
    positionMs: Math.round(s.progress.position * 1000),
    queueLength: s.queueLength,
  };
}

/** Sends one report at a time, always the newest state, and tries again after a failure. */
export function createPublisher(options: PublisherOptions) {
  const now = options.now ?? (() => performance.now());
  const wait =
    options.wait ??
    ((fn: () => void, ms: number) => {
      const t = setTimeout(fn, ms);
      return () => clearTimeout(t);
    });

  let sentQueueId = "";
  let attempted: Sent | null = null;
  let dirty = false;
  let withQueue = false;
  let busy: AbortController | null = null;
  let cancelRetry: (() => void) | null = null;
  let delay = RETRY_MS;
  let closed = false;
  let waiters: Waiter[] = [];

  function due(s: Shared): boolean {
    const last = attempted;
    if (!last || !s.queueId || s.queueId !== last.queueId) return true;
    const p = s.progress;
    if (s.trackId !== last.trackId || p.index !== last.index || p.playing !== last.playing || onServer(p) !== last.server) return true;
    const passed = now() - last.at;
    const expected = last.positionMs + (last.playing ? passed : 0);
    if (Math.abs(p.position * 1000 - expected) > SEEK_MS) return true;
    return p.playing && passed >= HEARTBEAT_MS;
  }

  function stopRetry() {
    cancelRetry?.();
    cancelRetry = null;
  }

  async function pump() {
    if (busy || cancelRetry || !dirty || closed) return;
    const s = options.read();
    dirty = false;
    const mine = waiters;
    waiters = [];
    if (!s) return mine.forEach((w) => w.reject(new Error("nothing to publish")));
    const report: Report = { state: stateOf(s) };
    if (withQueue || !s.queueId || s.queueId !== sentQueueId) report.queue = s.queue();
    withQueue = false;
    attempted = { queueId: s.queueId, trackId: s.trackId, index: s.progress.index, playing: s.progress.playing, positionMs: report.state.positionMs, at: now(), server: onServer(s.progress) };
    const request = (busy = new AbortController());
    try {
      await options.send(report, request.signal);
      if (report.queue) sentQueueId = s.queueId;
      delay = RETRY_MS;
      mine.forEach((w) => w.resolve());
    } catch (e) {
      mine.forEach((w) => w.reject(e));
      // The server said no: sending the same again won't help.
      const status = (e as { status?: number }).status ?? 0;
      const refused = status >= 400 && status < 500 && status !== 408 && status !== 429;
      if (!closed && !refused) {
        if (report.queue) sentQueueId = "";
        cancelRetry = wait(() => {
          cancelRetry = null;
          if (options.owns()) dirty = true;
          void pump();
        }, delay);
        delay = Math.min(delay * 2, RETRY_MAX_MS);
      }
    } finally {
      if (busy === request) busy = null;
      void pump();
    }
  }

  return {
    /** The player saved its progress: send it if it says something new. */
    changed() {
      if (closed) return;
      const s = options.read();
      if (!s || !due(s)) return;
      dirty = true;
      // Something happened (play, pause, another song): don't sit out a retry delay.
      stopRetry();
      void pump();
    },

    /** Send the current state now, with the queue if asked; resolves once it arrived. */
    flush(queue: boolean): Promise<void> {
      if (closed) return Promise.reject(new Error("closed"));
      const done = new Promise<void>((resolve, reject) => waiters.push({ resolve, reject }));
      dirty = true;
      withQueue ||= queue;
      stopRetry();
      void pump();
      return done;
    },

    /**
     * The page is closing or the person signs out: drops what is still to be
     * sent and returns the last word, or null if the server doesn't think this
     * tab is playing.
     */
    close(): Report | null {
      const wasPlaying = attempted?.playing === true;
      closed = true;
      dirty = false;
      stopRetry();
      busy?.abort();
      waiters.forEach((w) => w.reject(new Error("closed")));
      waiters = [];
      const s = options.read();
      if (!s || !(wasPlaying || (s.progress.playing && options.owns()))) return null;
      const progress = { ...s.progress, playing: false, played: s.progress.played.slice(-FINAL_PLAYED_MAX) };
      return { state: { ...stateOf(s), progress, playing: false } };
    },

    /** The page came back from the back/forward cache. */
    reopen() {
      closed = false;
      attempted = null;
    },
  };
}

/** The state to continue another device's queue from; null if it can't be used. */
export function takeoverState(remote: { queue?: unknown; progress?: unknown; positionMs?: number }): PlaybackState | null {
  const { queue, progress, positionMs } = remote;
  if (!queue || !progress || typeof queue !== "object" || typeof progress !== "object") return null;
  return parsePlaybackState({
    v: PLAYBACK_VERSION,
    ...queue,
    ...progress,
    position: (positionMs ?? 0) / 1000,
    casting: false,
  });
}
