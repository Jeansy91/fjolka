// When the player's state is stored and by which tab, and how it is found
// again after a reload. What is stored, and its format, is playbackState.ts;
// putting a state back into the player is the player's job.
import { api, type Track } from "../api";
import { clearPlayback, loadPlayback, saveProgress, saveQueue, type PlaybackState, type ProgressState, type QueueState } from "../playbackState";

// The queue is stored a moment after it changes, the position this often while playing.
const SAVE_QUEUE_MS = 300;
const SAVE_PROGRESS_MS = 5000;
// Set while this tab steers the server's session: after a reload it goes on
// telling the other devices what plays.
const STEERING = "fjolka.steering";
// How many song IDs one lookup takes.
const LOOKUP_MAX = 5000;

const tabStore = () => sessionStorage;
const browserStore = () => localStorage;

/** What the store reads from the player when it writes. */
export interface PlaybackSource {
  /** Whether there is a current song; without one nothing is stored. */
  hasSong(): boolean;
  queue(userId: number): QueueState;
  progress(): ProgressState;
  /** The progress was stored. */
  saved(): void;
}

/** A stored queue's songs that still exist. */
export interface FoundSongs {
  tracks: Track[];
  /** Stored index -> index in `tracks`; songs deleted meanwhile are missing. */
  at: Map<number, number>;
  /** The song to make current, and whether it is the stored one. */
  index: number;
  same: boolean;
}

/** Looks up the songs of a stored state. Errors are thrown. */
export async function findSongs(state: PlaybackState): Promise<FoundSongs> {
  const found = new Map<number, Track>();
  const ids = [...new Set(state.trackIds)];
  for (let i = 0; i < ids.length; i += LOOKUP_MAX) {
    for (const t of await api.lookupTracks(ids.slice(i, i + LOOKUP_MAX))) found.set(t.id, t);
  }
  // Songs deleted meanwhile drop out: old index -> new index.
  const at = new Map<number, number>();
  const tracks: Track[] = [];
  state.trackIds.forEach((id, i) => {
    const t = found.get(id);
    if (t) at.set(i, tracks.push(t) - 1);
  });
  const same = at.has(state.index);
  // The current song is gone: the next one that is left, from its start.
  const index = at.get(state.index) ?? [...at].find(([old]) => old > state.index)?.[1] ?? tracks.length - 1;
  return { tracks, at, index, same };
}

export class PlaybackStore {
  /** The signed-in person; nothing is stored without one. */
  userId: number | null = null;
  // Set once this tab played or changed something; an untouched restored state
  // must not overwrite what another tab stores for the browser.
  owns = false;
  /** The page is going away; what happens from now on is not stored. */
  unloading = false;
  private queueDirty = false;
  private queueId = "";
  private saveTimer: ReturnType<typeof setTimeout> | undefined;
  private savedProgressAt = 0;
  private restoring = false;
  private firstRestore = true;
  private source: PlaybackSource;

  constructor(source: PlaybackSource) {
    this.source = source;
  }

  /** The id the queue is stored under; empty while a change is still to be written. */
  get storedQueueId(): string {
    return this.queueDirty ? "" : this.queueId;
  }

  queueChanged() {
    this.queueDirty = true;
    clearTimeout(this.saveTimer);
    this.saveTimer = setTimeout(() => this.flush(), SAVE_QUEUE_MS);
  }

  /** Store what is not stored yet. */
  flush() {
    if (!this.source.hasSong() || this.userId === null) return;
    if (this.queueDirty) {
      this.queueDirty = false;
      clearTimeout(this.saveTimer);
      this.queueId = `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
      const queue = this.source.queue(this.userId);
      saveQueue(tabStore, this.queueId, queue);
      if (this.owns) saveQueue(browserStore, this.queueId, queue);
    }
    this.saveProgress();
  }

  /** `saveProgress`, unless that was done a moment ago. */
  saveProgressNow() {
    if (Date.now() - this.savedProgressAt >= SAVE_PROGRESS_MS) this.saveProgress();
  }

  saveProgress() {
    // A queue still to be written takes the progress along.
    if (!this.source.hasSong() || this.userId === null || this.queueDirty || this.unloading) return;
    this.savedProgressAt = Date.now();
    const progress = this.source.progress();
    for (const store of this.owns ? [tabStore, browserStore] : [tabStore]) {
      if (saveProgress(store, this.queueId, progress)) continue;
      saveQueue(store, this.queueId, this.source.queue(this.userId));
      saveProgress(store, this.queueId, progress);
    }
    this.source.saved();
  }

  /** Drop what was still to be written, e.g. when the player is emptied. */
  cancel() {
    this.owns = false;
    this.queueDirty = false;
    clearTimeout(this.saveTimer);
  }

  /** Forget what was stored, in this tab and for the browser. */
  clear() {
    clearPlayback(tabStore);
    clearPlayback(browserStore);
  }

  /** The person's stored state: the tab's own one, else the browser's. */
  load(): PlaybackState | null {
    return this.mine(loadPlayback(tabStore)) ?? this.mine(loadPlayback(browserStore));
  }

  private mine(state: PlaybackState | null): PlaybackState | null {
    return state?.userId === this.userId ? state : null;
  }

  /**
   * Hands the stored state to `apply`, if there is one and nothing is queued.
   * `apply` may throw (server away): a later `retry` tries again.
   */
  async restore(isEmpty: boolean, apply: (state: PlaybackState, autoplay: boolean) => Promise<unknown>) {
    if (this.restoring || !isEmpty) return;
    const tab = this.mine(loadPlayback(tabStore));
    const state = tab ?? this.mine(loadPlayback(browserStore));
    // Music only starts by itself when this very tab was reloaded while playing.
    const reloaded = (performance.getEntriesByType("navigation")[0] as PerformanceNavigationTiming | undefined)?.type === "reload";
    const autoplay = this.firstRestore && reloaded && !!tab?.playing;
    this.firstRestore = false;
    if (!state) return;
    this.restoring = true;
    try {
      await apply(state, autoplay);
    } catch {
      // The server is away: the stored state stays, a later try picks it up.
    } finally {
      this.restoring = false;
    }
  }

  /** Like `restore`, once signed in and a first try was made. */
  retry(isEmpty: boolean, apply: (state: PlaybackState, autoplay: boolean) => Promise<unknown>) {
    if (this.userId !== null && !this.firstRestore) this.restore(isEmpty, apply);
  }
}

/** Whether this tab steered the server's session, also before a reload. */
export function steering(): boolean {
  try {
    return tabStore().getItem(STEERING) !== null;
  } catch {
    return false;
  }
}

export function setSteering(on: boolean) {
  try {
    if (on) tabStore().setItem(STEERING, "1");
    else tabStore().removeItem(STEERING);
  } catch {
    /* private mode */
  }
}
