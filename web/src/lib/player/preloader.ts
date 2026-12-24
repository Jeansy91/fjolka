// Fetches one song completely ahead of time, so it starts and plays without
// gaps. The download waits whenever the song that plays needs the bandwidth,
// and ends up as an object URL for the audio element.

// Larger songs are streamed as usual instead of being held in memory.
const MAX_BYTES = 100 * 1024 * 1024;
// How often a waiting download looks whether it may go on.
const POLL_MS = 500;
// A download the network broke is tried again after this long.
const RETRY_MS = 15_000;

interface Copy {
  url: string;
  src: string;
}

interface Download {
  url: string;
  calm: () => boolean;
  abort: AbortController;
  /** The object URL, once the song is complete. */
  src?: string;
  /** Given up: nothing is held, and nothing is asked again. */
  refused?: boolean;
  /** Broken off by the network: may start again from this time on. */
  retryAt?: number;
}

export class Preloader {
  private next: Download | null = null;
  private current: Copy | null = null;
  // Copies no longer wanted that the element may still use.
  private stale: string[] = [];

  /** The element plays a copy handed out by `take`. */
  get playing(): boolean {
    return !!this.current;
  }

  /** The song to have ready, or none; `calm` says whether there is bandwidth to spare. */
  want(url: string | null, calm: () => boolean) {
    if (url !== null && url === this.next?.url) {
      this.next.calm = calm;
      if (this.next.retryAt !== undefined && Date.now() >= this.next.retryAt) this.start(url, calm);
      return;
    }
    this.drop();
    // What plays is here already.
    if (url !== null && url !== this.current?.url) this.start(url, calm);
  }

  /**
   * The object URL of a complete copy of `url`, or null. An unfinished download
   * gives way; one that is complete stays until `want` names another song or `url` is null. Call
   * `release` once the element has its new source.
   */
  take(url: string | null): string | null {
    const next = this.next;
    if (next?.src && next.url === url) {
      this.dropCurrent();
      this.current = { url: next.url, src: next.src };
      this.next = null;
      return next.src;
    }
    // What was given up stays known, so it isn't asked for again.
    if (next && (url === null || !next.src) && !next.refused && next.retryAt === undefined) this.drop();
    if (this.current && this.current.url !== url) this.dropCurrent();
    return this.current?.src ?? null;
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
    this.drop();
    this.dropCurrent();
    this.release();
  }

  private drop() {
    if (!this.next) return;
    this.next.abort.abort();
    if (this.next.src) URL.revokeObjectURL(this.next.src);
    this.next = null;
  }

  private start(url: string, calm: () => boolean) {
    this.next = { url, calm, abort: new AbortController() };
    void this.download(this.next);
  }

  private async download(job: Download) {
    const { signal } = job.abort;
    try {
      await untilCalm(job);
      const res = await fetch(job.url, { priority: "low", signal });
      if (!res.ok || Number(res.headers.get("Content-Length")) > MAX_BYTES) return refuse(job);
      const reader = res.body!.getReader();
      const parts: BlobPart[] = [];
      let size = 0;
      for (;;) {
        await untilCalm(job);
        const { done, value } = await reader.read();
        signal.throwIfAborted();
        if (done) break;
        size += value.byteLength;
        if (size > MAX_BYTES) return refuse(job);
        parts.push(value);
      }
      job.src = URL.createObjectURL(new Blob(parts, { type: res.headers.get("Content-Type") ?? "" }));
    } catch {
      if (!signal.aborted) job.retryAt = Date.now() + RETRY_MS;
    }
  }
}

// Ends the transfer and remembers that this one isn't to be had.
function refuse(job: Download) {
  job.refused = true;
  job.abort.abort();
}

// Throws once the download is aborted.
async function untilCalm(job: Download) {
  const { signal } = job.abort;
  signal.throwIfAborted();
  while (!job.calm()) {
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
