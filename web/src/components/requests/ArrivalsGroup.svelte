<script lang="ts">
  // What reached the library: one row of covers, or all of them in the group's view.
  import { m } from "../../lib/paraglide/messages.js";
  import { ago } from "../../lib/format";
  import { prefs } from "../../lib/prefs.svelte";
  import { RowScroll } from "../../lib/rowScroll.svelte";
  import { fitColumns } from "../../lib/tiles";
  import Cover from "../library/Cover.svelte";
  import MoreRows from "../ui/MoreRows.svelte";
  import type { Board } from "./board.svelte";
  import RequestGroup from "./RequestGroup.svelte";

  let {
    board,
    overview,
    narrow = false,
  }: {
    board: Board;
    overview: boolean;
    /** The narrow right column: three tiles a row, two rows at most. */
    narrow?: boolean;
  } = $props();

  const list = $derived(board.arrivals);
  const scroll = new RowScroll();
  let width = $state(0);
  const cols = $derived(narrow ? 3 : Math.max(6, fitColumns(width)));
  const items = $derived(overview ? (list.items ?? []).slice(0, narrow ? 6 : cols) : (list.items ?? []));
</script>

<RequestGroup group="arrivals" title={m.req_arrivals_title()} count={list.total} {overview}>
  {#if items.length}
    <div bind:clientWidth={width}>
      <ul class={overview ? "tiles tile-row fade-row bleeds" : "tiles album-grid"} style:--cols={cols} {@attach scroll.attach}>
        {#each items as a (a.mbid)}
          <li>
            <a class="art" href={`/albums/${a.library.id}`} tabindex="-1" aria-hidden="true">
              <Cover albumId={a.library.id} hasCover={a.library.hasCover} rev={a.library.coverRev} />
            </a>
            <a class="name" href={`/albums/${a.library.id}`}>{a.title}</a>
            <span class="facts">{[a.artist, ago(a.importedAt, prefs.locale), a.source === "discovery" ? m.req_arrival_auto() : ""].filter(Boolean).join(" · ")}</span>
          </li>
        {/each}
      </ul>
    </div>
  {:else if list.items}
    <p class="muted">{m.req_empty_arrivals()}</p>
  {/if}
  {#if !overview || list.failed}<MoreRows {list} />{/if}
  {#if !overview && items.length}<p class="muted hint">{m.req_arrivals_hint()}</p>{/if}
</RequestGroup>

<style>
  .tiles {
    list-style: none;
    margin-block: 0;
  }
  ul:not(:global(.tile-row)) {
    padding: 0;
    margin-inline: 0;
  }
  ul.tile-row {
    align-items: start;
  }
  @media (min-width: 721px) {
    ul.tile-row {
      padding: 0;
    }
  }
  li {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .art {
    display: block;
    margin-bottom: 6px;
  }
  .name {
    font-size: 15px;
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .name:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .facts {
    font-size: 14px;
    color: var(--fj-muted);
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    overflow: hidden;
  }
</style>
