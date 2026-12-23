// Radio mode: which radio feeds the queue, and fetching its next songs before
// the queue runs out.
import { api, type RadioBatch, type RadioKind } from "../api";
import { discoveryRange } from "../discoveryRange.svelte";

// A radio fetches its next batch when this many songs or fewer are left.
const RADIO_REFILL_AT = 5;
// How many song IDs a radio request excludes (the server accepts 500).
const RADIO_EXCLUDE_MAX = 500;

/** The radio that is feeding the queue. */
export interface ActiveRadio {
  kind: RadioKind;
  id: number;
  /** Shown as "Radio: <label>": the artist's name or the song's title. */
  label: string;
}

/** What a radio needs of the queue it fills. */
export interface RadioQueue {
  /** How many songs are left after the current one. */
  ahead(): number;
  /** The queued songs, in order. */
  trackIds(): number[];
  /** Take the next songs. */
  append(items: RadioBatch["items"]): void;
}

export class Radio {
  /** Set while a radio keeps the queue filled; null otherwise. */
  active = $state<ActiveRadio | null>(null);
  // Songs this radio already queued or played, oldest first.
  private seen: number[] = [];
  private loading = false;
  private done = false;
  // Bumped whenever a radio starts or ends, so late answers are dropped.
  private gen = 0;
  private queue: RadioQueue;

  constructor(queue: RadioQueue) {
    this.queue = queue;
  }

  /** Ask for a radio's first batch. Null if another playback or radio took over meanwhile. */
  async request(kind: RadioKind, id: number): Promise<RadioBatch | null> {
    const gen = ++this.gen;
    const batch = await api.radio({ kind, id }, { range: discoveryRange.current(), limit: 20 });
    return gen === this.gen ? batch : null;
  }

  /** The first batch is queued: the radio is on. */
  begin(kind: RadioKind, id: number, batch: RadioBatch) {
    this.active = { kind, id, label: (kind === "track" ? batch.seed.title : batch.seed.name) ?? batch.seed.artistName };
    this.seen = batch.items.map((i) => i.track.id);
    this.done = false;
    this.loading = false;
  }

  /** Bring back a stored radio; call `stop` first. */
  restore(radio: ActiveRadio | null, seen: number[]) {
    this.active = radio;
    this.seen = [...seen];
  }

  /** Leave radio mode. */
  stop() {
    this.gen++;
    this.active = null;
    this.seen = [];
    this.loading = false;
    this.done = false;
  }

  /** The songs to store with the queue. */
  lastSeen(): number[] {
    return this.seen.slice(-RADIO_EXCLUDE_MAX);
  }

  /** Append the next batch when the queue of a radio runs low. */
  async refill() {
    const radio = this.active;
    if (!radio || this.loading || this.done) return;
    if (this.queue.ahead() > RADIO_REFILL_AT) return;
    const gen = this.gen;
    this.loading = true;
    try {
      // Everything played or queued so far, newest last, without duplicates.
      const queued = this.queue.trackIds();
      const all = [...this.seen, ...queued];
      const exclude = [...new Set(all.reverse())].reverse().slice(-RADIO_EXCLUDE_MAX);
      const batch = await api.radio(
        { kind: radio.kind, id: radio.id },
        { range: discoveryRange.current(), limit: 20, exclude, after: queued.at(-1) },
      );
      if (gen !== this.gen) return;
      if (batch.items.length === 0) {
        this.done = true;
        return;
      }
      this.seen.push(...batch.items.map((i) => i.track.id));
      if (this.seen.length > RADIO_EXCLUDE_MAX * 2) this.seen.splice(0, this.seen.length - RADIO_EXCLUDE_MAX);
      this.queue.append(batch.items);
    } catch {
      // The next song change tries again.
    } finally {
      if (gen === this.gen) this.loading = false;
    }
  }
}
