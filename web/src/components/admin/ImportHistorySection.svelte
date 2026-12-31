<script lang="ts">
  // Admin: the covers of freshly imported albums, to go through at a large size,
  // tick off and replace where they are bad.
  import { m } from "../../lib/paraglide/messages.js";
  import { api, coverSrcset, coverUrl, type ImportCounts, type ImportHistoryItem, type ImportHistoryQuery, type ImportReviewItem } from "../../lib/api";
  import { issueText, knownIssues } from "../../lib/coverIssues";
  import { covers } from "../../lib/covers.svelte";
  import { number } from "../../lib/format";
  import { groupByDay, nextOpen, sendReview, setReviewed, settleReview, worstIssue, type DayGroup } from "../../lib/importHistory";
  import { PagedItems } from "../../lib/paged.svelte";
  import { prefs } from "../../lib/prefs.svelte";
  import { toast } from "../../lib/toast.svelte";
  import Icon from "../ui/Icon.svelte";
  import LoadMore from "../ui/LoadMore.svelte";
  import Select from "../ui/Select.svelte";
  import Switch from "../ui/Switch.svelte";
  import ImportReviewDialog from "./ImportReviewDialog.svelte";

  const PERIODS = [7, 30, 90, 0];

  let tab = $state<ImportHistoryQuery["state"]>("open");
  let days = $state("30");
  let added = $state(false);
  let counts = $state<ImportCounts | null>(null);
  /** Size of the filtered list when its first page was loaded. */
  let firstTotal = $state(0);
  let reviewing = $state<number | null>(null);
  let ticked = $state<ImportReviewItem[]>([]);
  /** Albums whose cover changed meanwhile, so that the tick didn't take. */
  let missed = $state<number[]>([]);
  let marking = $state(false);

  // Ticks are sent one after another, and pages are fetched after them, so
  // that a page never brings counts from before a tick.
  let queue: Promise<unknown> = Promise.resolve();
  let version = 0;
  let edits = 0;
  let loading: Promise<void> | null = null;

  const list = new PagedItems<ImportHistoryItem>(async (limit, cursor) => {
    const mine = version;
    await queue;
    const before = edits;
    const p = await api.importHistory({ state: tab, days: Number(days), added }, limit, cursor);
    if (mine === version) {
      // Ticks made while the page was on its way are newer than its counts.
      if (before === edits) counts = p.counts;
      if (cursor === undefined) firstTotal = p.total;
    }
    return p;
  });

  /** The next page; callers that ask while one is on its way wait for that one. */
  function loadMore(): Promise<void> {
    if (loading) return loading;
    const p: Promise<void> = list.more().finally(() => {
      if (loading === p) loading = null;
    });
    return (loading = p);
  }

  function reload() {
    version++;
    loading = null;
    ticked = [];
    missed = [];
    const p: Promise<void> = list.reset().finally(() => {
      if (loading === p) loading = null;
    });
    loading = p;
  }
  reload();

  function setTab(t: ImportHistoryQuery["state"]) {
    if (tab === t) return;
    tab = t;
    reload();
  }

  /** Ticks or unticks at once and takes back what the server doesn't accept. */
  async function review(targets: ImportReviewItem[], reviewed: boolean) {
    const items = list.items;
    const c = counts;
    if (!items || !c || targets.length === 0) return null;
    edits++;
    const changed = setReviewed(items, c, targets.map((t) => t.albumId), reviewed);
    const sent = queue.then(async () => {
      const result = await sendReview(targets, reviewed, api.reviewImports);
      settleReview(items, c, changed, reviewed, result);
      return result;
    });
    queue = sent;
    const result = await sent;
    if (result.failed) toast.show(m.ih_save_failed());
    if (reviewed) missed = [...new Set([...missed.filter((id) => !result.applied.some((a) => a.albumId === id)), ...result.missed])];
    return result;
  }

  const target = (i: ImportHistoryItem): ImportReviewItem => ({ albumId: i.albumId, rev: covers.rev(i.albumId, i.rev) ?? i.rev });

  const openLoaded = $derived((list.items ?? []).filter((i) => !i.reviewed));

  async function tickAll() {
    marking = true;
    ticked = [];
    missed = [];
    const result = await review(openLoaded.map(target), true);
    ticked = result?.applied ?? [];
    marking = false;
  }

  async function undoAll() {
    const targets = ticked;
    ticked = [];
    await review(targets, false);
  }

  /** A new cover is open again until it is ticked off. */
  function reopen(albumId: number) {
    if (list.items && counts) setReviewed(list.items, counts, [albumId], false);
  }

  async function walk() {
    while (list.items && nextOpen(list.items) < 0 && list.hasMore && !list.failed) await loadMore();
    const i = list.items ? nextOpen(list.items) : -1;
    if (i >= 0) reviewing = list.items![i].albumId;
  }

  const n = (v: number) => number(v, prefs.locale);
  const dayFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "full" }));
  const dayLabel = (g: DayGroup<ImportHistoryItem>) =>
    g.when === "today" ? m.ih_today() : g.when === "yesterday" ? m.ih_yesterday() : dayFmt.format(new Date(g.date));
  const kindText = { download: m.ih_kind_download, upgrade: m.ih_kind_upgrade, folder: m.ih_kind_folder, added: m.ih_kind_added };

  const groups = $derived(groupByDay(list.items ?? []));
  const emptyText = $derived(
    !counts || counts.open + counts.done === 0 ? m.ih_empty_none() : tab === "done" ? m.ih_empty_done() : m.ih_empty_checked(),
  );
  const periods = $derived(PERIODS.map((d) => ({ value: String(d), label: d ? m.ih_days({ days: n(d) }) : m.ih_everything() })));
</script>

<section class="card">
  <h2>{m.ih_section()}</h2>
  <p class="muted">{m.ih_intro()}</p>

  <div class="filters">
    <div class="seg" role="group" aria-label={m.ih_filter_state()}>
      <button type="button" aria-pressed={tab === "open"} onclick={() => setTab("open")}>{m.ih_tab_open()} {#if counts}<span class="num">{n(counts.open)}</span>{/if}</button>
      <button type="button" aria-pressed={tab === "done"} onclick={() => setTab("done")}>{m.ih_tab_done()} {#if counts}<span class="num">{n(counts.done)}</span>{/if}</button>
      <button type="button" aria-pressed={tab === "all"} onclick={() => setTab("all")}>{m.ih_tab_all()} {#if counts}<span class="num">{n(counts.open + counts.done)}</span>{/if}</button>
    </div>
    <div class="period">
      <Select bind:value={days} onchange={reload} label={m.ih_period()} options={periods} />
    </div>
  </div>

  <div class="toggle">
    <span id="ih-added">{m.ih_added()}</span>
    <Switch
      checked={added}
      labelledby="ih-added"
      onchange={(on) => {
        added = on;
        reload();
      }}
    />
  </div>

  <div class="actions">
    <button type="button" class="btn btn-primary" disabled={!list.items || (openLoaded.length === 0 && (tab === "done" || !list.hasMore))} onclick={walk}>{m.ih_walk()}</button>
    {#if openLoaded.length > 0}
      <button type="button" class="btn btn-secondary" disabled={marking} onclick={tickAll}>{m.ih_tick_all({ count: n(openLoaded.length) })}</button>
    {/if}
  </div>

  {#if ticked.length > 0}
    <div class="note" role="status">
      <span>{ticked.length === 1 ? m.ih_ticked_one() : m.ih_ticked_other({ count: n(ticked.length) })}</span>
      <button type="button" class="link" onclick={undoAll}>{m.ih_undo()}</button>
    </div>
  {/if}
  {#if missed.length > 0}
    <div class="note" role="alert">
      <span>{missed.length === 1 ? m.ih_missed_one() : m.ih_missed_other({ count: n(missed.length) })}</span>
      <button type="button" class="link" onclick={reload}>{m.ih_reload()}</button>
    </div>
  {/if}
</section>

<section class="card">
  {#if list.items === null}
    {#if list.failed}
      <div class="note" role="alert">
        <span>{m.ih_load_failed()}</span>
        <button type="button" class="link" onclick={reload}>{m.ih_retry()}</button>
      </div>
    {:else}
      <p class="muted" role="status">{m.ih_loading()}</p>
    {/if}
  {:else if list.items.length === 0 && !list.hasMore}
    <p class="muted">{emptyText}</p>
  {/if}

  {#each groups as g (g.key)}
    <div class="day">
      <h3>{dayLabel(g)}</h3>
      <ul class="grid">
        {#each g.items as item (item.albumId)}
          {@const rev = covers.rev(item.albumId, item.rev)}
          {@const worst = worstIssue(knownIssues(item.issues))}
          <li class:reviewed={item.reviewed}>
            <div class="art">
              <button type="button" class="cover" aria-label={m.ih_open_cover({ title: item.title })} onclick={() => (reviewing = item.albumId)}>
                {#if item.hasCover}
                  <img src={coverUrl(item.albumId, 256, rev)} srcset={coverSrcset(item.albumId, rev)} sizes="(max-width: 720px) 50vw, 240px" alt="" loading="lazy" decoding="async" />
                {:else}
                  <span class="none muted">{m.ih_no_cover()}</span>
                {/if}
              </button>
              <button type="button" class="tick" aria-pressed={item.reviewed} aria-label={m.ih_tick({ title: item.title })} onclick={() => review([target(item)], !item.reviewed)}>
                <Icon name="check" size={22} />
              </button>
            </div>
            <div class="info">
              <strong>{item.title}</strong>
              <span class="muted">{item.artist}</span>
              <span class="muted kind">{kindText[item.kind]?.()}</span>
              {#if worst}<span class="chip">{issueText(worst)}</span>{/if}
            </div>
          </li>
        {/each}
      </ul>
    </div>
  {/each}

  {#if list.items !== null && list.failed}
    <div class="note" role="alert">
      <span>{m.ih_load_failed()}</span>
      <button type="button" class="link" onclick={loadMore}>{m.ih_retry()}</button>
    </div>
  {:else if list.hasMore}
    <LoadMore onvisible={loadMore} loading={list.loading} />
  {/if}
</section>

{#if reviewing !== null}
  <ImportReviewDialog
    {list}
    start={reviewing}
    total={list.hasMore ? Math.max(firstTotal, list.items?.length ?? 0) : (list.items?.length ?? 0)}
    missed={missed.length}
    {loadMore}
    {review}
    {reopen}
    {reload}
    onclose={() => (reviewing = null)}
  />
{/if}

<style>
  section {
    padding: 28px 32px;
    display: flex;
    flex-direction: column;
    gap: 20px;
  }
  h2 {
    font-size: 20px;
    font-weight: 600;
    letter-spacing: -0.01em;
  }
  h3 {
    font-size: 15px;
    font-weight: 600;
  }
  p {
    margin: 0;
  }
  .filters {
    display: flex;
    flex-wrap: wrap;
    gap: 12px;
    align-items: center;
    justify-content: space-between;
  }
  .seg {
    display: inline-flex;
    padding: 4px;
    gap: 2px;
    border-radius: 22px;
    background: var(--fj-bg);
    max-width: 100%;
    flex-wrap: wrap;
  }
  .seg button {
    height: 36px;
    padding: 0 16px;
    border: 0;
    border-radius: 18px;
    background: transparent;
    color: var(--fj-muted);
    font-size: 14px;
    white-space: nowrap;
  }
  .seg button:hover {
    color: var(--fj-text);
  }
  .seg button[aria-pressed="true"] {
    background: var(--fj-surface);
    color: var(--fj-text);
    font-weight: 600;
    box-shadow: 0 0 0 1px var(--fj-line);
  }
  .period {
    width: 160px;
  }
  .toggle {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
    font-size: 14px;
    font-weight: 600;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 12px;
  }
  .actions .btn {
    white-space: normal;
  }
  .note {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 4px 12px;
    background: var(--fj-tint);
    padding: 4px 14px;
    min-height: 44px;
    border-radius: 12px;
    font-size: 14px;
  }
  .link {
    min-height: 40px;
    padding: 0 4px;
    border: 0;
    background: transparent;
    font-weight: 700;
    text-decoration: underline;
  }
  .day {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 20px 16px;
    list-style: none;
    margin: 0;
    padding: 0;
  }
  li {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }
  .art {
    position: relative;
  }
  .cover {
    display: block;
    width: 100%;
    aspect-ratio: 1;
    padding: 0;
    border: 0;
    border-radius: var(--fj-radius-cover);
    background: var(--fj-track);
    overflow: hidden;
  }
  .cover img {
    display: block;
    width: 100%;
    height: 100%;
    object-fit: contain;
  }
  .none {
    display: flex;
    height: 100%;
    align-items: center;
    justify-content: center;
    font-size: 14px;
    font-weight: 600;
  }
  .tick {
    position: absolute;
    right: 8px;
    bottom: 8px;
    width: 44px;
    height: 44px;
    padding: 0;
    border: 0;
    border-radius: 22px;
    background: var(--fj-surface);
    color: var(--fj-muted);
    box-shadow: 0 2px 8px rgb(0 0 0 / 0.35);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .tick[aria-pressed="true"] {
    background: var(--fj-block);
    color: var(--fj-on-block);
  }
  .reviewed .cover,
  .reviewed .info {
    opacity: 0.5;
  }
  .info {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    font-size: 13px;
    line-height: 1.35;
    overflow-wrap: anywhere;
  }
  .info strong {
    font-size: 14px;
  }
  .kind {
    font-size: 12px;
  }
  .chip {
    margin-top: 6px;
    padding: 3px 10px;
    border-radius: 12px;
    background: var(--fj-tint);
    font-size: 12px;
    font-weight: 600;
  }
  @media (max-width: 720px) {
    section {
      padding: 20px 16px;
    }
    .grid {
      grid-template-columns: repeat(2, minmax(0, 1fr));
      gap: 16px 10px;
    }
    .period {
      width: 100%;
    }
    .seg {
      display: flex;
      width: 100%;
    }
    .seg button {
      flex: 1 1 auto;
      padding: 0 8px;
    }
  }
</style>
