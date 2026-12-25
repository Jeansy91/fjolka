// Keeps the last searches in memory, so that going back to a result list shows
// it at once instead of searching again. Any search can use it:
//
//   const results = createSearchCache<MySearch>();          // once, at module level
//   const search = results.get(key, () => new MySearch());  // cached, or created now
//
// `key` must name everything that changes the answer (text, filter, page).
// The value is whatever the caller creates, usually an object with $state
// fields: it is handed out again as it is, so what was changed in it (a wish
// marked on a hit) is still there. The least recently used entries are dropped
// beyond 20, entries older than 30 minutes are created anew, and everything is
// forgotten when the signed-in person changes or signs out. `dispose` is called
// for every value that is dropped, e.g. to abort its requests.
import { untrack } from "svelte";
import { session } from "./session.svelte";

export interface SearchCache<T> {
  /** The value for `key`, made by `create` when there is none that is still usable. */
  get(key: string, create: () => T): T;
  values(): T[];
  clear(): void;
}

// The `clear` of every cache there is.
const caches = new Set<() => void>();

/** Forget all results, e.g. after music was deleted or restored. */
export function clearSearchCaches() {
  for (const clear of caches) clear();
}

export function createSearchCache<T>({ max = 20, ttl = 30 * 60_000, dispose }: { max?: number; ttl?: number; dispose?: (value: T) => void } = {}): SearchCache<T> {
  // In the order of use: the first entry is the one to drop next.
  const entries = new Map<string, { value: T; created: number }>();
  let owner: number | undefined;

  function drop(key: string) {
    const entry = entries.get(key);
    if (!entry) return;
    entries.delete(key);
    dispose?.(entry.value);
  }

  function clear() {
    for (const key of [...entries.keys()]) drop(key);
  }

  function checkOwner() {
    const id = untrack(() => session.user?.id);
    if (id !== owner) clear();
    owner = id;
  }

  caches.add(clear);

  // Forget at once on sign-out, not only at the next search.
  $effect.root(() => {
    $effect(() => {
      session.user?.id;
      untrack(checkOwner);
    });
  });

  return {
    get(key, create) {
      checkOwner();
      let entry = entries.get(key);
      if (entry && Date.now() - entry.created > ttl) {
        drop(key);
        entry = undefined;
      }
      entry ??= { value: create(), created: Date.now() };
      entries.delete(key);
      entries.set(key, entry);
      while (entries.size > max) drop(entries.keys().next().value!);
      return entry.value;
    },
    values: () => [...entries.values()].map((e) => e.value),
    clear,
  };
}
