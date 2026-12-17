// The discovery range (0 favourites .. 4 uncharted) shared by the Discover
// page, the radio page and the radio itself. It lives on the server with the
// person's profile; local storage only holds the last value, which serves
// until the profile is loaded and is migrated once from older versions that
// stored the range per device.
import { api } from "./api";

const KEY = "fjolka.discoveryRange";
const MIGRATED = "fjolka.discoveryRange.migrated";
const SAVE_DELAY = 400;

function stored(): number | null {
  try {
    const raw = localStorage.getItem(KEY);
    if (raw === null) return null;
    const n = Number(raw);
    return Number.isInteger(n) && n >= 0 && n <= 4 ? n : null;
  } catch {
    return null;
  }
}

function remember(v: number) {
  try {
    localStorage.setItem(KEY, String(v));
  } catch {
    /* private mode */
  }
}

class DiscoveryRange {
  value = $state(stored() ?? 2);
  /** True from a change until the server has it. */
  pending = $state(false);
  /** Grows whenever a change reached the server, so views can reload what depends on it. */
  saved = $state(0);
  private timer: ReturnType<typeof setTimeout> | undefined;

  set(v: number) {
    this.value = Math.min(Math.max(Math.round(v), 0), 4);
    remember(this.value);
    this.pending = true;
    clearTimeout(this.timer);
    this.timer = setTimeout(() => this.save(), SAVE_DELAY);
  }

  private async save() {
    const v = this.value;
    try {
      await api.setDiscoveryRange(v);
      this.saved++;
    } catch {
      /* the next change tries again */
    }
    if (this.value === v) this.pending = false;
  }

  /**
   * Takes over the value of the profile after sign-in. A value an older
   * version kept on this device moves to the server once, if the server is
   * still at its default.
   */
  adopt(server: number) {
    let migrate: number | null = null;
    try {
      if (localStorage.getItem(MIGRATED) === null) {
        localStorage.setItem(MIGRATED, "1");
        const local = stored();
        if (server === 2 && local !== null && local !== 2) migrate = local;
      }
    } catch {
      /* private mode */
    }
    if (migrate !== null) {
      this.set(migrate);
      return;
    }
    this.value = server;
    remember(server);
  }

  /** The range right now. */
  current(): number {
    return this.value;
  }
}

export const discoveryRange = new DiscoveryRange();
