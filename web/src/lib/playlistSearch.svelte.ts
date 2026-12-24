// Searching playlists: those on this server and those at other services. The functions
// set up effects, so they are called while a component is set up.
import { m } from "./paraglide/messages.js";
import { api, ApiError, type ExternalPlaylist, type Playlist } from "./api";
import { downloads } from "./downloads.svelte";
import { playPlaylist } from "./playlists";
import { toast } from "./toast.svelte";

/** Own and shared playlists matching the query. Answers for another query are never shown. */
export function localPlaylistSearch(query: () => string, limit: number, delay = 0) {
  let answer = $state.raw<{ q: string; items: Playlist[]; total: number; failed: boolean } | null>(null);

  $effect(() => {
    const q = query().trim();
    answer = null;
    if (!q) return;
    const ctrl = new AbortController();
    const timer = setTimeout(() => {
      // Offline the app has the lists but no search over them.
      const found = downloads.offline
        ? Promise.all([api.playlists(ctrl.signal), api.sharedPlaylists(ctrl.signal)]).then((lists) => {
            const items = lists.flat().filter((p) => p.name.toLocaleLowerCase().includes(q.toLocaleLowerCase()));
            return { items: items.slice(0, limit), total: items.length };
          })
        : api.searchPlaylists(q, limit, ctrl.signal);
      found
        .then((r) => {
          if (!ctrl.signal.aborted) answer = { q, items: r.items, total: r.total, failed: false };
        })
        .catch(() => {
          if (!ctrl.signal.aborted) answer = { q, items: [], total: 0, failed: true };
        });
    }, delay);
    return () => {
      clearTimeout(timer);
      ctrl.abort();
    };
  });

  // Checked here too: the effect runs only after the new query is on screen.
  const current = $derived(answer?.q === query().trim() ? answer : null);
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

export interface ServiceGroup {
  id: string;
  name: string;
  /** "account": the person has to connect their account at the service first. */
  status: "loading" | "done" | "failed" | "account";
  items: ExternalPlaylist[];
}

/** The playlists of every service that can be searched, each loading on its own. */
export function servicePlaylistSearch(query: () => string) {
  // Null until it is known which services there are.
  let groups = $state<ServiceGroup[] | null>(null);
  let text = "";
  let ctrl = new AbortController();

  function load(group: ServiceGroup) {
    const { signal } = ctrl;
    group.status = "loading";
    api
      .searchExternalPlaylists(group.id, text, signal)
      .then((items) => {
        if (signal.aborted) return;
        group.items = items;
        group.status = "done";
      })
      .catch((e) => {
        if (signal.aborted) return;
        group.status = e instanceof ApiError && e.code === "account_required" ? "account" : "failed";
      });
  }

  $effect(() => {
    text = query().trim();
    groups = null;
    ctrl = new AbortController();
    const current = ctrl;
    if (!text || downloads.offline) {
      groups = [];
      return;
    }
    api
      .importProviders(current.signal)
      .then((r) => {
        if (current.signal.aborted) return;
        groups = r.items
          .filter((p) => p.search === "ready" || p.search === "account")
          .map((p) => ({ id: p.id, name: p.name, status: p.search === "ready" ? "loading" : "account", items: [] }));
        for (const group of groups) if (group.status === "loading") load(group);
      })
      .catch(() => {
        // Import is switched off, or the server can't say: no services.
        if (!current.signal.aborted) groups = [];
      });
    return () => current.abort();
  });

  return {
    get groups() {
      return groups ?? [];
    },
    get busy() {
      return groups === null || groups.some((g) => g.status === "loading");
    },
    retry: load,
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
