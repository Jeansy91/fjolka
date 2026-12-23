// What the player is doing, as plain JSON: kept in the browser so playback
// survives a reload, and meant to be handed to another device later. Stored in
// two parts so that a queue of thousands of songs isn't rewritten all the time.
// Pure apart from the Storage passed in.
import type { RadioKind, RadioReason } from "./api";

export const PLAYBACK_VERSION = 1;

/** The part that only changes when the queue does. Queue positions are indices into `trackIds`. */
export interface QueueState {
  userId: number;
  trackIds: number[];
  context: string;
  radio: { kind: RadioKind; id: number; label: string } | null;
  radioSeen: number[];
  /** Why radio songs are in the queue, and which songs are playlist suggestions. */
  reasons: Record<number, RadioReason>;
  suggestions: Record<number, RadioReason>;
  shuffled: boolean;
  /** While shuffled: the queue indices in their original order. */
  original: number[];
  /** Songs put in with "play next". */
  next: number[];
}

/** The small part that changes while playing. */
export interface ProgressState {
  index: number;
  /** Seconds into the current song. */
  position: number;
  playing: boolean;
  /** Played on a Chromecast, so a resumed session may take over. */
  casting: boolean;
  /** Queue indices in the order they were played. */
  played: number[];
  /** The play report of the current song: when it began (the exact string sent) and how much was heard. */
  startedAt: string;
  listenedMs: number;
  savedAt: number;
}

export type PlaybackState = { v: typeof PLAYBACK_VERSION } & QueueState & ProgressState;

type Json = Record<string, unknown>;

const isObject = (v: unknown): v is Json => typeof v === "object" && v !== null && !Array.isArray(v);
const isId = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) > 0;
const isAmount = (v: unknown): v is number => typeof v === "number" && Number.isFinite(v) && v >= 0;

/** Validates a state from storage (or elsewhere); null if it can't be used. */
export function parsePlaybackState(value: unknown): PlaybackState | null {
  if (!isObject(value) || value.v !== PLAYBACK_VERSION || !isId(value.userId)) return null;
  const { trackIds, index } = value;
  if (!Array.isArray(trackIds) || trackIds.length === 0 || !trackIds.every(isId)) return null;
  const n = trackIds.length;
  const isIndex = (v: unknown): v is number => Number.isInteger(v) && (v as number) >= 0 && (v as number) < n;
  if (!isIndex(index)) return null;
  const indices = (v: unknown): number[] => (Array.isArray(v) ? [...new Set(v.filter(isIndex))] : []);
  const reasons = (v: unknown): Record<number, RadioReason> => {
    const out: Record<number, RadioReason> = {};
    if (!isObject(v)) return out;
    for (const [k, r] of Object.entries(v)) if (isIndex(Number(k)) && isObject(r) && typeof r.code === "string") out[Number(k)] = r as unknown as RadioReason;
    return out;
  };
  const radio = value.radio;
  const original = indices(value.original);
  // An incomplete original order can't be gone back to.
  const shuffled = value.shuffled === true && original.length === n;
  return {
    v: PLAYBACK_VERSION,
    userId: value.userId,
    trackIds,
    context: typeof value.context === "string" ? value.context : "",
    radio:
      isObject(radio) && (radio.kind === "track" || radio.kind === "artist") && isId(radio.id) && typeof radio.label === "string"
        ? { kind: radio.kind, id: radio.id, label: radio.label }
        : null,
    radioSeen: Array.isArray(value.radioSeen) ? value.radioSeen.filter(isId) : [],
    reasons: reasons(value.reasons),
    suggestions: reasons(value.suggestions),
    shuffled,
    original: shuffled ? original : [],
    next: indices(value.next),
    index,
    position: isAmount(value.position) ? value.position : 0,
    playing: value.playing === true,
    casting: value.casting === true,
    played: indices(value.played),
    startedAt: typeof value.startedAt === "string" && !Number.isNaN(Date.parse(value.startedAt)) ? value.startedAt : new Date().toISOString(),
    listenedMs: isAmount(value.listenedMs) ? value.listenedMs : 0,
    savedAt: isAmount(value.savedAt) ? value.savedAt : 0,
  };
}

const QUEUE = "fjolka.playback.queue";
const PROGRESS = "fjolka.playback.progress";
// Which queue is stored, readable without parsing the big part.
const ID = "fjolka.playback.id";

// Getting the storage itself can throw (blocked site data).
type Store = () => Storage;

/** Stores the queue under `id`, which the progress written for it has to carry. */
export function saveQueue(store: Store, id: string, queue: QueueState) {
  try {
    const s = store();
    s.removeItem(ID);
    s.setItem(QUEUE, JSON.stringify({ ...queue, v: PLAYBACK_VERSION, id }));
    s.setItem(ID, id);
  } catch {
    /* quota, private mode */
  }
}

/** Stores the progress. False if another queue is stored there (another tab): save the queue first. */
export function saveProgress(store: Store, id: string, progress: ProgressState): boolean {
  try {
    const s = store();
    if (s.getItem(ID) !== id) return false;
    s.setItem(PROGRESS, JSON.stringify({ ...progress, id }));
  } catch {
    /* quota, private mode */
  }
  return true;
}

export function loadPlayback(store: Store): PlaybackState | null {
  try {
    const s = store();
    const queue: unknown = JSON.parse(s.getItem(QUEUE) ?? "null");
    const progress: unknown = JSON.parse(s.getItem(PROGRESS) ?? "null");
    if (!isObject(queue) || !isObject(progress) || queue.id !== progress.id) return null;
    return parsePlaybackState({ ...progress, ...queue });
  } catch {
    return null;
  }
}

export function clearPlayback(store: Store) {
  try {
    const s = store();
    for (const key of [ID, QUEUE, PROGRESS]) s.removeItem(key);
  } catch {
    /* private mode */
  }
}
