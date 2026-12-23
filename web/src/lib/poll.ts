// Polling the status of a background job: ask, wait, ask again. The caller
// decides what an answer means and how long to wait, usually shorter while the
// job runs.

export interface Poller {
  /** Starts (again) with a round right away. */
  start(): void;
  /** A round right away; the waiting one is cancelled, an older one still on its way stops counting. */
  now(): Promise<void>;
  /** Pauses until the next now(), for example while settings are saved. */
  hold(): void;
  /** Ends polling; nothing more is scheduled. */
  stop(): void;
}

/**
 * @param round asks once; `current()` turns false when the poller was stopped, held or asked again
 *   meanwhile. Errors are ignored, the next round tries again.
 * @param delay ms to wait after a round
 */
export function createPoller(round: (current: () => boolean) => Promise<unknown>, delay: () => number): Poller {
  let timer: ReturnType<typeof setTimeout> | undefined;
  let stopped = false;
  let generation = 0;

  async function now() {
    clearTimeout(timer);
    if (stopped) return;
    const gen = ++generation;
    const current = () => gen === generation && !stopped;
    try {
      await round(current);
    } catch {
      /* try again later */
    }
    if (current()) timer = setTimeout(now, delay());
  }

  function hold() {
    generation++;
    clearTimeout(timer);
  }

  return {
    start() {
      stopped = false;
      now();
    },
    now,
    hold,
    stop() {
      stopped = true;
      clearTimeout(timer);
    },
  };
}

/** Polls from now on and returns how to stop, to be returned from an `$effect`. */
export function poll(round: (current: () => boolean) => Promise<unknown>, delay: () => number): () => void {
  const p = createPoller(round, delay);
  p.start();
  return p.stop;
}
