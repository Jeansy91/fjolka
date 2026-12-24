// The results of the library search of the search page, cached so that going
// back shows them at once, with the pages that were loaded. Offline the app
// answers from the downloads, so those results are kept apart.
import { api, type Album, type Artist, type SearchResult, type Track } from "./api";
import { downloads } from "./downloads.svelte";
import { PagedItems, PAGE_SIZE } from "./paged.svelte";
import { createSearchCache } from "./searchCache.svelte";

class Overview {
  result = $state<SearchResult | null>(null);
  private loading = false;

  constructor(private fetch: () => Promise<SearchResult>) {}

  /** Loads the results, or quietly again; on failure what is there stays. */
  async load() {
    if (this.loading) return;
    this.loading = true;
    try {
      this.result = await this.fetch();
    } catch {
      /* the next visit tries again */
    } finally {
      this.loading = false;
    }
  }
}

const overviews = createSearchCache<Overview>();
const lists = createSearchCache<PagedItems<Artist | Album | Track>>();

export function openLocalSearch(text: string, limit: number) {
  const overview = overviews.get(JSON.stringify([text, limit, downloads.offline]), () => new Overview(() => api.search(text, limit)));
  overview.load();
  return overview;
}

export function openLocalPages(text: string, kind: "artists" | "albums" | "tracks") {
  const list = lists.get(JSON.stringify([text, kind, downloads.offline]), () => {
    return new PagedItems<Artist | Album | Track>(async (limit, cursor) => {
      const offset = Number(cursor) || 0;
      const r = await api.searchPage(text, kind, limit, offset);
      const items: (Artist | Album | Track)[] = kind === "artists" ? r.artists : kind === "albums" ? r.albums : r.tracks;
      const done = offset + items.length;
      return { items, total: r.total ?? done, next: items.length && done < (r.total ?? 0) ? String(done) : "" };
    }, PAGE_SIZE);
  });
  // The server answers at most one page at once, so a longer list is left as it is.
  if (list.items === null) list.more();
  else if (list.items.length <= PAGE_SIZE) list.refresh();
  return list;
}
