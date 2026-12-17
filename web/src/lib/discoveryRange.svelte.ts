// The discovery range (0 favourites .. 4 uncharted) shared by the Discover
// page, the radio page and the radio itself. Stored per device.
const KEY = "fjolka.discoveryRange";

function read(): number {
  try {
    const n = Number(localStorage.getItem(KEY) ?? 2);
    return Number.isInteger(n) && n >= 0 && n <= 4 ? n : 2;
  } catch {
    return 2;
  }
}

class DiscoveryRange {
  value = $state(read());

  set(v: number) {
    this.value = Math.min(Math.max(Math.round(v), 0), 4);
    try {
      localStorage.setItem(KEY, String(this.value));
    } catch {
      /* private mode */
    }
  }

  /** The stored value right now; other tabs may have changed it. */
  current(): number {
    this.value = read();
    return this.value;
  }
}

export const discoveryRange = new DiscoveryRange();
