// A Cast session that comes back, after a reload or a network dropout: whether
// one is still expected, and what to do with what its receiver is doing. The
// decisions are pure; the player carries them out.
import type { CastRunning } from "../cast.svelte";

// How long a restored player waits for a Cast session to come back.
const CAST_RESUME_MS = 8000;

/** What was stored before the reload that a session may return from. */
export interface Expected {
  playing: boolean;
  savedAt: number;
}

/** Set after a reload while the Cast session may still come back. */
export class ReturningSession {
  private waiting: (Expected & { timer: ReturnType<typeof setTimeout> }) | null = null;

  get expected(): Expected | null {
    return this.waiting;
  }

  /** Wait for it; `gaveUp` is called if it doesn't come. */
  expect({ playing, savedAt }: Expected, gaveUp: () => void) {
    const timer = setTimeout(() => (this.cancel(), gaveUp()), CAST_RESUME_MS);
    this.waiting = { playing, savedAt, timer };
  }

  cancel() {
    clearTimeout(this.waiting?.timer);
    this.waiting = null;
  }
}

export type ResumeStep =
  /** Load our song at the receiver. */
  | { do: "load" }
  /** Take over the media it plays. */
  | { do: "adopt" }
  /** It plays another song of our queue: move there and take that over. */
  | { do: "move"; index: number }
  /** Our song ended: go on with the next one. */
  | { do: "end" };

/** Where the player is in its song. */
export interface SongPosition {
  trackId: number;
  position: number;
  duration: number;
}

// Whether the song had time to end since it was at its position.
function ranOut({ position, duration }: SongPosition, since: number): boolean {
  return position + (Date.now() - since) / 1000 >= duration - 3;
}

/**
 * What to do with a returned session whose media is not ours yet. `chosen`:
 * the listener chose something else meanwhile.
 */
export function resumeStep(
  info: CastRunning | null,
  song: SongPosition,
  queue: { trackIds: number[]; index: number },
  expected: Expected | null,
  chosen: boolean,
): ResumeStep {
  // Their choice wins.
  if (chosen) return { do: "load" };
  const current = info && info.trackId === song.trackId;
  if (info && info.trackId !== null && !current) {
    // Another song of our queue: move there, looking ahead first.
    let i = queue.trackIds.findIndex((id, j) => j > queue.index && id === info.trackId);
    if (i < 0) i = queue.trackIds.indexOf(info.trackId);
    if (i >= 0) return { do: "move", index: i };
  } else if (current) {
    return { do: info.ended ? "end" : "adopt" };
  } else if (!info && expected?.playing && ranOut(song, expected.savedAt)) {
    return { do: "end" };
  }
  return { do: "load" };
}

/**
 * What to do when only the connection was gone and the media is ours. `keep`:
 * leave the receiver alone. `gone`: it has nothing of ours any more.
 */
export function reconnectStep(info: CastRunning | null, song: SongPosition, wantPlay: boolean, lastReportAt: number): "end" | "adopt" | "keep" | "gone" {
  const current = info && info.trackId === song.trackId;
  if (current && info.ended) return "end";
  if (current && info.state !== "IDLE") return "adopt";
  if (info && !current) return "keep";
  // The receiver has nothing any more: did the song end while we were away?
  if (wantPlay && ranOut(song, lastReportAt)) return "end";
  return "gone";
}
