// Searching playlists: those on this server and those at other services. The functions
// set up effects, so they are called while a component is set up. The searches of the
// results page are cached: going back shows them at once and asks again quietly.
import { untrack } from "svelte";
import { m } from "./paraglide/messages.js";
import { api, ApiError, type ExternalPlaylist, type Playlist } from "./api";
import { downloads } from "./downloads.svelte";
import { playPlaylist } from "./playlists";
import { createSearchCache } from "./searchCache.svelte";
import { toast } from "./toast.svelte";

/** Offline the app has the lists but no search over them. */
async function searchLists(q: string, limit: number, signal: AbortSignal) {
  const lists = await Promise.all([api.playlists(signal), api.sharedPlaylists(signal)]);
  const text = q.toLocaleLowerCase();
  const items = lists.flat().filter((p) => p.name.toLocaleLowerCase().includes(text));
  return { items: items.slice(0, limit), total: items.length };
}

interface LocalAnswer {
  items: Playlist[];
  total: number;
  failed: boolean;
}

class LocalSearch {
  answer = $state.raw<LocalAnswer | null>(null);
  private ctrl: AbortController | null = null;
  readonly q: string;
  private limit: number;

  constructor(q: string, limit: number) {
    this.q = q;
    this.limit = limit;
  }

  /** Asks, or asks again; an answer that is there stays when that fails. */
  load() {
    if (this.ctrl) return;
    const ctrl = (this.ctrl = new AbortController());
    const found = downloads.offline
      ? searchLists(this.q, this.limit, ctrl.signal)
      : api.searchPlaylists(this.q, this.limit, ctrl.signal);
    found
      .then((r) => {
        if (!ctrl.signal.aborted) this.answer = { items: r.items, total: r.total, failed: false };
      })
      .catch(() => {
        if (!ctrl.signal.aborted && !this.answer) this.answer = { items: [], total: 0, failed: true };
      })
      .finally(() => {
        if (this.ctrl === ctrl) this.ctrl = null;
      });
  }

  abort() {
    this.ctrl?.abort();
    this.ctrl = null;
  }
}

export interface ServiceGroup {
  id: string;
  name: string;
  /** "account": the person has to connect their account at the service first. */
  status: "loading" | "done" | "failed" | "account";
  items: ExternalPlaylist[];
}

class ServiceSearch {
  // Null until it is known which services there are.
  groups = $state<ServiceGroup[] | null>(null);
  readonly q: string;
  private listing: AbortController | null = null;
  private running = new Map<string, AbortController>();

  constructor(q: string) {
    this.q = q;
  }

  /** Asks every service, or asks again: what is shown stays until the new answer is there. */
  load() {
    if (this.listing) return;
    const ctrl = (this.listing = new AbortController());
    api
      .importProviders(ctrl.signal)
      .then((r) => {
        if (ctrl.signal.aborted) return;
        const shown = this.groups ?? [];
        this.groups = r.items
          .filter((p) => p.search === "ready" || p.search === "account")
          .map((p) => {
            const group: ServiceGroup = shown.find((g) => g.id === p.id) ?? {
              id: p.id,
              name: p.name,
              status: p.search === "ready" ? "loading" : "account",
              items: [],
            };
            if (p.search === "account") {
              this.stop(p.id);
              group.status = "account";
              group.items = [];
            }
            return group;
          });
        for (const group of this.groups) {
          if (r.items.some((p) => p.id === group.id && p.search === "ready")) this.ask(group);
        }
      })
      .catch(() => {
        // Import is switched off, or the server can't say: no services.
        if (!ctrl.signal.aborted) this.groups ??= [];
      })
      .finally(() => {
        if (this.listing === ctrl) this.listing = null;
      });
  }

  /** The person asks for a failed service again, so this one shows that it loads. */
  retry(group: ServiceGroup) {
    group.status = "loading";
    this.ask(group);
  }

  // The status stays as it is while asking, so that asking again is not seen.
  private ask(group: ServiceGroup) {
    if (this.running.has(group.id)) return;
    const ctrl = new AbortController();
    this.running.set(group.id, ctrl);
    api
      .searchExternalPlaylists(group.id, this.q, ctrl.signal)
      .then((items) => {
        if (ctrl.signal.aborted) return;
        group.items = items;
        group.status = "done";
      })
      .catch((e) => {
        if (ctrl.signal.aborted) return;
        if (e instanceof ApiError && e.code === "account_required") {
          group.status = "account";
          group.items = [];
        } else if (group.status !== "done") group.status = "failed";
      })
      .finally(() => {
        if (this.running.get(group.id) === ctrl) this.running.delete(group.id);
      });
  }

  private stop(id: string) {
    this.running.get(id)?.abort();
    this.running.delete(id);
  }

  abort() {
    this.listing?.abort();
    this.listing = null;
    for (const id of [...this.running.keys()]) this.stop(id);
  }
}

const localSearches = createSearchCache<LocalSearch>({ dispose: (s) => s.abort() });
const serviceSearches = createSearchCache<ServiceSearch>({ dispose: (s) => s.abort() });

// Only a different search text ends requests that are still running.
function abortOthers(q: string) {
  for (const s of [...localSearches.values(), ...serviceSearches.values()]) if (s.q !== q) s.abort();
}

/**
 * Own and shared playlists matching the query. Answers for another query are never shown.
 * With a `delay` (while the person types) the search is not cached.
 */
export function localPlaylistSearch(query: () => string, limit: number, delay = 0) {
  let search = $state.raw<LocalSearch | null>(null);

  $effect(() => {
    const q = query().trim();
    // Searched anew when the connection comes or goes.
    const { offline } = downloads;
    search = null;
    if (!q) return;
    if (delay) {
      const own = new LocalSearch(q, limit);
      search = own;
      const timer = setTimeout(() => own.load(), delay);
      return () => {
        clearTimeout(timer);
        own.abort();
      };
    }
    untrack(() => {
      const cached = localSearches.get(JSON.stringify([q, limit, offline]), () => new LocalSearch(q, limit));
      abortOthers(q);
      cached.load();
      search = cached;
    });
  });

  // Checked here too: the effect runs only after the new query is on screen.
  const current = $derived(search?.q === query().trim() ? search.answer : null);
  return {
    get items() {
      return current?.items ?? [];
    },
    get total() {
      return current?.total ?? 0;
    },
    get failed() {
      return current?.failed ?? false;
    },
    get busy() {
      return !!query().trim() && !current;
    },
  };
}

/** The playlists of every service that can be searched, each loading on its own. */
export function servicePlaylistSearch(query: () => string) {
  let search = $state.raw<ServiceSearch | null>(null);

  $effect(() => {
    const q = query().trim();
    const { offline } = downloads;
    untrack(() => {
      if (!q || offline) {
        search = null;
        return;
      }
      const cached = serviceSearches.get(q, () => new ServiceSearch(q));
      abortOthers(q);
      cached.load();
      search = cached;
    });
  });

  const current = $derived(search?.q === query().trim() ? search : null);
  return {
    get groups() {
      return current?.groups ?? [];
    },
    get busy() {
      return !!query().trim() && !downloads.offline && (!current?.groups || current.groups.some((g) => g.status === "loading"));
    },
    retry: (group: ServiceGroup) => current?.retry(group),
  };
}

/** Plays a playlist from its card. */
export function cardPlayer() {
  let playing = $state<number | null>(null);
  return {
    get busy() {
      return playing !== null;
    },
    async play(p: Playlist) {
      playing = p.id;
      try {
        await playPlaylist(p, false);
      } catch {
        toast.show(m.playlist_failed());
      } finally {
        playing = null;
      }
    },
  };
}
