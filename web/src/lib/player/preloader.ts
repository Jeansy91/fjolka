// Fetches the next songs completely ahead of time, so they start and play
// without gaps, also after a skip. One download runs at a time, the nearest
// song first. It waits whenever the song that plays needs the bandwidth, and
// ends up as an object URL for the audio element.

// Larger songs are streamed as usual instead of being held in memory.
const MAX_BYTES = 100 * 1024 * 1024;
// All copies of songs still to come stay within this.
const MAX_TOTAL_BYTES = 200 * 1024 * 1024;
// How often a waiting download looks whether it may go on.
const POLL_MS = 500;
// A download the network broke is tried again after this long.
const RETRY_MS = 15_000;

interface Copy {
  url: string;
  src: string;
}

/** A song to have ready. */
interface Wanted {
  url: string;
  /** The object URL, once the song is complete. */
  src?: string;
  /** Its bytes, as far as known: of the copy, or of a song there was no room for. */
  size?: number;
  /** Given up: nothing is held, and nothing is asked again. */
  refused?: boolean;
  /** Broken off by the network: may start again from this time on. */
  retryAt?: number;
}

export class Preloader {
  // In playing order, one entry per URL.
  private wanted: Wanted[] = [];
  private running: { song: Wanted; abort: AbortController } | null = null;
  private calm = () => true;
  private current: Copy | null = null;
  // Copies no longer wanted that the element may still use.
  private stale: string[] = [];

  /** The element plays a copy handed out by `take`. */
  get playing(): boolean {
    return !!this.current;
  }

  /** The songs to have ready, the next one first; `calm` says whether there is bandwidth to spare. */
  want(urls: string[], calm: () => boolean) {
    this.calm = calm;
    const before = new Map(this.wanted.map((song) => [song.url, song]));
    // What plays is here already.
    const wanted = [...new Set(urls)].filter((url) => url !== this.current?.url);
    this.wanted = wanted.map((url) => before.get(url) ?? { url });
    for (const song of before.values()) if (!this.wanted.includes(song)) this.discard(song);
    this.pump();
  }

  /**
   * The object URL of a complete copy of `url`, or null: then the song is
   * streamed, and unfinished downloads give way, as they would occupy the
   * server it needs. null as `url` drops everything. Call `release` once the
   * element has its new source.
   */
  take(url: string | null): string | null {
    if (url !== null && url === this.current?.url) return this.current.src;
    this.dropCurrent();
    if (url === null) {
      this.dropWanted();
      return null;
    }
    const at = this.wanted.findIndex((song) => song.url === url && song.src);
    if (at < 0) {
      this.halt();
      return null;
    }
    const [{ src }] = this.wanted.splice(at, 1);
    this.current = { url, src: src! };
    return src!;
  }

  /** The copy in use won't be used again. */
  dropCurrent() {
    if (this.current) this.stale.push(this.current.src);
    this.current = null;
  }

  /** The element let go of its former source. */
  release() {
    for (const src of this.stale) URL.revokeObjectURL(src);
    this.stale = [];
  }

  /** Abort and forget everything; the element must not use a copy anymore. */
  clear() {
    this.dropWanted();
    this.dropCurrent();
    this.release();
  }

  private dropWanted() {
    for (const song of this.wanted) this.discard(song);
    this.wanted = [];
  }

  private discard(song: Wanted) {
    if (this.running?.song === song) this.halt();
    if (song.src) URL.revokeObjectURL(song.src);
  }

  private halt() {
    this.running?.abort.abort();
    this.running = null;
  }

  private room(): number {
    return this.wanted.reduce((room, song) => room - (song.src ? song.size! : 0), MAX_TOTAL_BYTES);
  }

  // Sees to it that the nearest missing song is the one being fetched.
  private pump() {
    for (const song of this.wanted) {
      if (song.src || song.refused) continue;
      if (this.running?.song === song) return;
      if (song.retryAt !== undefined) {
        // A retry doesn't cut off a download under way: a song that keeps
        // failing would never let a later one finish.
        if (this.running || Date.now() < song.retryAt) continue;
      }
      this.halt();
      // No room for it: nothing farther away goes first.
      if (song.size === undefined || song.size <= this.room()) this.start(song);
      return;
    }
  }

  private start(song: Wanted) {
    const abort = new AbortController();
    this.running = { song, abort };
    song.retryAt = undefined;
    void this.run(song, abort);
  }

  private async run(song: Wanted, abort: AbortController) {
    try {
      await this.download(song, abort.signal);
    } catch {
      if (abort.signal.aborted) return;
      song.retryAt = Date.now() + RETRY_MS;
    }
    if (this.running?.abort !== abort) return;
    // Also ends the transfer of a song that isn't taken.
    this.halt();
    this.pump();
  }

  private async download(song: Wanted, signal: AbortSignal) {
    const calm = () => this.calm();
    await untilCalm(signal, calm);
    // The Blob is the copy: in the HTTP cache the song would only push the covers out.
    const res = await fetch(song.url, { priority: "low", cache: "no-store", signal });
    const length = Number(res.headers.get("Content-Length"));
    if (!res.ok || length > MAX_BYTES) {
      song.refused = true;
      return;
    }
    if (length > this.room()) {
      song.size = length;
      return;
    }
    const reader = res.body!.getReader();
    const parts: BlobPart[] = [];
    let size = 0;
    for (;;) {
      await untilCalm(signal, calm);
      const { done, value } = await reader.read();
      signal.throwIfAborted();
      if (done) break;
      size += value.byteLength;
      if (size > MAX_BYTES) {
        song.refused = true;
        return;
      }
      if (size > this.room()) {
        song.size = size;
        return;
      }
      parts.push(value);
    }
    song.size = Math.max(size, length);
    song.src = URL.createObjectURL(new Blob(parts, { type: res.headers.get("Content-Type") ?? "" }));
  }
}

// Throws once the download is aborted.
async function untilCalm(signal: AbortSignal, calm: () => boolean) {
  signal.throwIfAborted();
  while (!calm()) {
    await new Promise<void>((resolve) => {
      const done = () => {
        clearTimeout(timer);
        signal.removeEventListener("abort", done);
        resolve();
      };
      const timer = setTimeout(done, POLL_MS);
      signal.addEventListener("abort", done);
    });
    signal.throwIfAborted();
  }
}
