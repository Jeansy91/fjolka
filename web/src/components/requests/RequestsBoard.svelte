<script lang="ts">
  // The groups of a tab in up to two columns, or one group in its own view.
  import { untrack } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { groupTab, tabColumns, tabPath, type RequestsGroup, type RequestsTab } from "../../lib/requestsPage";
  import { router } from "../../lib/router.svelte";
  import ArrivalsGroup from "./ArrivalsGroup.svelte";
  import { Board } from "./board.svelte";
  import DownloadsGroup from "./DownloadsGroup.svelte";
  import MineGroup from "./MineGroup.svelte";
  import MonitoredGroup from "./MonitoredGroup.svelte";
  import ReleaseSearchDialog from "./ReleaseSearchDialog.svelte";
  import ReleasesGroup from "./ReleasesGroup.svelte";
  import WaitingGroup from "./WaitingGroup.svelte";
  import WantedGroup from "./WantedGroup.svelte";

  // The page keys this component, so tab, group and admin don't change.
  let {
    tab,
    group,
    admin,
    online,
    importId,
    stamp,
    onchange,
  }: {
    tab: RequestsTab;
    group: RequestsGroup | null;
    admin: boolean;
    online: boolean;
    importId: number | null;
    /** The counts as text: when they change, something has moved. */
    stamp: string;
    onchange: () => void;
  } = $props();

  const board = untrack(() => new Board({ tab, group }, admin, () => onchange()));
  untrack(() => board.start());

  // While something is on its way, look again every few seconds.
  $effect(() => {
    if (!board.busy) return;
    const timer = setInterval(() => {
      if (!document.hidden) board.refresh();
    }, 4000);
    return () => clearInterval(timer);
  });
  let seen = untrack(() => stamp);
  $effect(() => {
    if (stamp === seen) return;
    const first = !seen;
    seen = stamp;
    if (!first) untrack(() => board.refresh());
  });

  const titles: Record<RequestsGroup, () => string> = {
    waiting: () => (admin ? m.req_group_waiting() : m.req_s_pending()),
    failed: () => m.req_filter_failed(),
    loading: () => m.req_group_loading(),
    searching: () => m.req_group_searching(),
    arrivals: () => m.req_arrivals_title(),
    upcoming: () => m.req_upcoming_title(),
    new: () => m.req_new_title(),
    monitored: () => m.req_monitored(),
    mine: () => m.req_mine(),
    downloads: () => m.req_group_downloads(),
  };
  const backText: Record<RequestsTab, () => string> = {
    albums: () => m.req_albums(),
    artists: () => m.req_artists(),
    history: () => m.req_tab_history(),
  };
  const emptyText: Record<RequestsTab, () => string> = {
    albums: () => m.req_empty_albums(),
    artists: () => m.req_monitored_empty(),
    history: () => m.req_empty_history(),
  };

  const columns = $derived(group ? null : tabColumns(tab, admin).map((c) => c.filter((g) => board.visible(g))));

  let width = $state(0);
  const wide = $derived(width >= 1100);
  const two = $derived(wide && !!columns?.[0].length && !!columns[1].length);
</script>

{#snippet content(g: RequestsGroup, overview: boolean)}
  {#if g === "waiting"}
    <WaitingGroup {board} {overview} {online} {importId} />
  {:else if g === "loading" || g === "searching" || g === "failed"}
    <WantedGroup {board} group={g} title={titles[g]()} {overview} {online} />
  {:else if g === "arrivals"}
    <ArrivalsGroup {board} {overview} narrow={two} />
  {:else if g === "upcoming" || g === "new"}
    <ReleasesGroup {board} group={g} {overview} {online} />
  {:else if g === "monitored"}
    <MonitoredGroup {board} {overview} {wide} />
  {:else if g === "mine"}
    <MineGroup {board} {overview} {online} />
  {:else}
    <DownloadsGroup {board} {overview} />
  {/if}
{/snippet}

<div class="board" bind:clientWidth={width}>
  {#if group}
    <a class="back muted" href={tabPath(groupTab[group])}>← {backText[groupTab[group]]()}</a>
    <h1 class="page-title">
      {titles[group]()}
      {#if board.count(group)}<span class="count num">{board.count(group)}</span>{/if}
    </h1>
  {/if}
  {#if !board.ready}
    <div class="card rows skeleton" aria-busy="true">
      {#each Array(3) as _, i (i)}
        <div class="row" aria-hidden="true"><span class="sk-cover"></span><span class="sk-line"></span></div>
      {/each}
    </div>
  {:else if group}
    {@render content(group, false)}
  {:else if columns}
    {#if columns.flat().length}
      <div class="columns" class:two class:even={tab === "history"}>
        {#each columns as column, i (i)}
          {#if column.length}
            <div class="col">
              {#each column as g (g)}
                {@render content(g, true)}
              {/each}
            </div>
          {/if}
        {/each}
      </div>
    {:else}
      <p class="muted nothing">{emptyText[tab]()}</p>
    {/if}
  {/if}
</div>

{#if board.searchFor}
  <ReleaseSearchDialog
    mbid={board.searchFor.mbid}
    title={board.searchFor.title}
    artist={board.searchFor.artist}
    profileId={board.searchFor.profileId}
    onclose={() => (board.searchFor = null)}
    ongrabbed={() => {
      board.searchFor = null;
      board.reload();
    }}
  />
{/if}

<style>
  .back {
    display: inline-flex;
    align-items: center;
    min-height: 44px;
    font-size: 14px;
    font-weight: 600;
  }
  .back:hover {
    color: var(--fj-text);
  }
  h1 {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 12px;
  }
  .columns {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    column-gap: 40px;
    align-items: start;
  }
  .columns.two {
    grid-template-columns: minmax(0, 1.9fr) minmax(0, 1fr);
  }
  .columns.two.even {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .col {
    min-width: 0;
  }
  .skeleton {
    margin-top: 28px;
  }
  .sk-cover {
    width: 48px;
    height: 48px;
    border-radius: 12px;
    background: var(--fj-track);
  }
  .nothing {
    margin: 28px 0 0;
  }
</style>
