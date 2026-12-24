// Images (URL and shown size) that have loaded in this page session: they are
// in the browser's cache, so they can be shown again without placeholder and
// fade. The URL carries the revision, so a new picture is a new entry.

// The oldest entries are dropped above this.
export const MAX_SHOWN = 5000;

// A Set keeps the order of insertion: the first one is the oldest.
const shown = new Set<string>();

export const wasShown = (key: string) => shown.has(key);

export function rememberShown(key: string) {
  shown.delete(key);
  shown.add(key);
  if (shown.size > MAX_SHOWN) shown.delete(shown.values().next().value!);
}

/** The image failed to load. */
export function forgetShown(key: string) {
  shown.delete(key);
}
