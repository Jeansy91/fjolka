// One tab drives the receiver, else two would answer the end of a song. Web
// Locks settle which one; without them (old browsers) every tab may.

// Only the tab that holds this lock drives the receiver.
const CAST_LOCK = "fjolka.cast";
// How long to wait for it: after a reload the old page may still be unloading.
const CAST_LOCK_WAIT_MS = 1000;

export class ReceiverLock {
  // The held lock, a request to take it over, and releases seen so far.
  private held: { release(): void } | null = null;
  private stealing = false;
  private releases = 0;
  private stolen: () => void;

  /** `stolen` is called when another tab takes the held lock. */
  constructor(stolen: () => void) {
    this.stolen = stolen;
  }

  private request(options: LockOptions): Promise<boolean> {
    if (!navigator.locks) return Promise.resolve(true);
    const releases = this.releases;
    return new Promise((resolve) => {
      let release!: () => void;
      const done = new Promise<void>((r) => (release = r));
      const lock = { release };
      navigator.locks
        .request(CAST_LOCK, options, (granted) => {
          resolve(!!granted);
          // Given up while the request was waiting.
          if (!granted || releases !== this.releases) return;
          this.held = lock;
          return done;
        })
        .catch(() => {
          resolve(false);
          // Another tab stole it.
          if (this.held !== lock) return;
          this.held = null;
          this.stolen();
        });
    });
  }

  /** Take the receiver from whoever has it: the listener chose to play here. */
  hold() {
    if (this.held || this.stealing) return;
    this.stealing = true;
    this.request({ steal: true }).finally(() => (this.stealing = false));
  }

  /** Take the receiver only if no other tab has it. */
  async claim(): Promise<boolean> {
    for (let waited = 0; ; waited += 100) {
      if (this.held || (await this.request({ ifAvailable: true }))) return true;
      if (waited >= CAST_LOCK_WAIT_MS) return false;
      await new Promise((r) => setTimeout(r, 100));
    }
  }

  release() {
    this.releases++;
    this.held?.release();
    this.held = null;
  }
}
