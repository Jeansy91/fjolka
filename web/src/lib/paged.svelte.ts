// Lists that are loaded page by page: from a cursor API (the tabs of the wishes page, search)
// or from an offset API (the review lists of the administration).
import type { PagedList as Page } from "./api";

export const PAGE_SIZE = 50;

export class PagedItems<T> {
  /** Null until the first page is here. */
  items = $state<T[] | null>(null);
  total = $state(0);
  next = $state<string | undefined>(undefined);
  loading = $state(false);
  failed = $state(false);

  private generation = 0;

  /**
   * @param fetchPage loads `limit` items after `cursor`
   * @param maxLimit the most the API returns at once (for refresh)
   * @param pageSize how many items a page has
   */
  constructor(
    private fetchPage: (limit: number, cursor?: string) => Promise<Page<T>>,
    private maxLimit = 500,
    private pageSize = PAGE_SIZE,
  ) {}

  get hasMore() {
    return !!this.next;
  }

  /** Starts over with the first page; late answers for the old list are dropped. */
  async reset() {
    this.generation++;
    this.items = null;
    this.next = undefined;
    this.total = 0;
    this.loading = false;
    await this.more();
  }

  async more() {
    if (this.loading) return;
    this.loading = true;
    this.failed = false;
    const gen = this.generation;
    try {
      const p = await this.fetchPage(this.pageSize, this.items === null ? undefined : this.next);
      if (gen !== this.generation) return;
      this.items = [...(this.items ?? []), ...p.items];
      this.next = p.next || undefined;
      this.total = p.total;
    } catch {
      if (gen === this.generation) this.failed = true;
    } finally {
      if (gen === this.generation) this.loading = false;
    }
  }

  /** Loads what is shown again in one request (after an action or for live data). */
  async refresh() {
    if (this.loading || this.items === null) return;
    this.loading = true;
    const gen = this.generation;
    try {
      const p = await this.fetchPage(Math.min(Math.max(this.pageSize, this.items.length), this.maxLimit));
      if (gen !== this.generation) return;
      this.items = p.items;
      this.next = p.next || undefined;
      this.total = p.total;
      this.failed = false;
    } catch {
      /* the list stays as it is until the next try */
    } finally {
      if (gen === this.generation) this.loading = false;
    }
  }
}

/** A list that is loaded page by page from an offset API, until a short page or the total is reached. */
export class OffsetItems<T> {
  items = $state<T[]>([]);
  total = $state(0);
  loading = $state(false);
  failed = $state(false);
  /** No further page: the list is complete, or loading it failed. */
  ended = $state(false);

  // Bumped to drop answers of an older list request.
  private generation = 0;

  constructor(
    private fetchPage: (offset: number, limit: number) => Promise<{ items: T[]; total: number }>,
    private pageSize: number,
  ) {}

  /** Starts over with the first page, for example after a filter change. */
  reload() {
    this.generation++;
    this.items = [];
    this.total = 0;
    this.ended = false;
    this.failed = false;
    this.loading = false;
    this.more();
  }

  async more() {
    if (this.loading || this.ended) return;
    this.loading = true;
    const gen = this.generation;
    try {
      const p = await this.fetchPage(this.items.length, this.pageSize);
      if (gen !== this.generation) return;
      this.items = [...this.items, ...p.items];
      this.total = p.total;
      this.ended = p.items.length < this.pageSize || this.items.length >= p.total;
    } catch {
      if (gen === this.generation) {
        this.failed = true;
        this.ended = true;
      }
    } finally {
      if (gen === this.generation) this.loading = false;
    }
  }
}
