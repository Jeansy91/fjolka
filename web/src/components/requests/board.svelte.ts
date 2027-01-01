// The lists behind one page of the wishes page (a tab's overview or one group).
import { api, type AcqRequest, type Arrival, type Download, type ImportItem, type ListFilter, type MonitoredArtist, type ReleaseEvent, type WantedAlbum } from "../../lib/api";
import { PagedItems, PAGE_SIZE } from "../../lib/paged.svelte";
import { requests } from "../../lib/requests.svelte";
import { groupLists, MONITORED_LIMIT, OVERVIEW_LIMIT, tabColumns, type RequestsGroup, type RequestsTab } from "../../lib/requestsPage";
import { toast } from "../../lib/toast.svelte";

// The overview shows one row of arrivals, as many as fit.
const ARRIVALS_PAGE = 24;

export class Board {
  readonly pending: PagedItems<AcqRequest>;
  readonly imports: PagedItems<ImportItem>;
  readonly failed: PagedItems<WantedAlbum>;
  readonly loading: PagedItems<WantedAlbum>;
  readonly searching: PagedItems<WantedAlbum>;
  readonly arrivals: PagedItems<Arrival>;
  readonly upcoming: PagedItems<ReleaseEvent>;
  readonly recent: PagedItems<ReleaseEvent>;
  readonly monitored: PagedItems<MonitoredArtist>;
  readonly mine: PagedItems<AcqRequest>;
  readonly downloads: PagedItems<Download>;

  downloadFilter = $state<ListFilter>("past");
  /** The wanted album whose releases are searched by hand. */
  searchFor = $state<WantedAlbum | null>(null);

  private readonly used: PagedItems<unknown>[];

  constructor(
    page: { tab: RequestsTab; group: RequestsGroup | null },
    readonly admin: boolean,
    private changed: () => void,
  ) {
    const size = page.group ? PAGE_SIZE : OVERVIEW_LIMIT;
    const wanted = (filter: ListFilter) => new PagedItems<WantedAlbum>((limit, cursor) => api.wanted({ filter, limit, cursor }), 500, size);
    this.pending = new PagedItems((limit, cursor) => api.requests({ scope: admin ? "all" : undefined, status: "pending", limit, cursor }), 200, size);
    this.imports = new PagedItems(async () => {
      const items = await api.imports();
      return { items, total: items.length };
    });
    this.failed = wanted("failed");
    this.loading = wanted("loading");
    this.searching = wanted("searching");
    this.arrivals = new PagedItems((limit, cursor) => api.arrivals(limit, cursor), 200, page.group ? PAGE_SIZE : ARRIVALS_PAGE);
    this.upcoming = new PagedItems((limit, cursor) => api.releases("upcoming", limit, cursor), 200, size);
    this.recent = new PagedItems((limit, cursor) => api.releases("recent", limit, cursor), 200, size);
    this.monitored = new PagedItems((limit, cursor) => api.monitored(limit, cursor), 500, page.group ? PAGE_SIZE : MONITORED_LIMIT);
    this.mine = new PagedItems((limit, cursor) => api.requests({ limit, cursor }), 200, size);
    this.downloads = new PagedItems((limit, cursor) => api.downloads({ filter: this.downloadFilter, limit, cursor }), 500, size);

    const groups = page.group ? [page.group] : tabColumns(page.tab, admin).flat();
    this.used = groups.flatMap((g) => groupLists(g, admin)).map((key) => this[key] as PagedItems<unknown>);
  }

  start() {
    for (const list of this.used) list.reset();
  }

  /** Every list has answered, well or not: nothing jumps in later. */
  get ready(): boolean {
    return this.used.every((l) => l.items !== null || l.failed);
  }

  count(group: RequestsGroup): number {
    return groupLists(group, this.admin).reduce((n, key) => n + this[key].total, 0);
  }

  /** Whether the overview has something to say about a group. */
  visible(group: RequestsGroup): boolean {
    return groupLists(group, this.admin).some((key) => this[key].failed || !!this[key].items?.length);
  }

  /** Something is being downloaded or searched right now. */
  get busy(): boolean {
    return !!this.loading.items?.length || !!this.searching.items?.some((w) => w.status === "searching" || w.detail === "trying_next");
  }

  /** All lists together, as albums move from one group to the next. */
  refresh() {
    for (const list of this.used) list.refresh();
  }

  /** After an action: the lists, the badges and the quota. */
  reload = () => {
    this.refresh();
    this.changed();
    requests.loadInfo();
  };

  /** False when the action failed (the reason is shown). */
  async guarded(fn: () => Promise<unknown>): Promise<boolean> {
    let ok = true;
    try {
      await fn();
    } catch (e) {
      ok = false;
      toast.show(requests.errorText(e));
    }
    this.reload();
    return ok;
  }
}
