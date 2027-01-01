<script lang="ts">
  // On the way, being searched, or (for members) failed.
  import { m } from "../../lib/paraglide/messages.js";
  import MoreRows from "../ui/MoreRows.svelte";
  import { OVERVIEW_LIMIT } from "../../lib/requestsPage";
  import type { Board } from "./board.svelte";
  import RequestGroup from "./RequestGroup.svelte";
  import WantedRow from "./WantedRow.svelte";

  let {
    board,
    group,
    title,
    overview,
    online,
  }: { board: Board; group: "loading" | "searching" | "failed"; title: string; overview: boolean; online: boolean } = $props();

  const list = $derived(board[group]);
  const empty = { loading: m.req_empty_loading, searching: m.req_empty_searching, failed: m.req_empty_failed };
</script>

<RequestGroup {group} {title} count={list.total} {overview}>
  {#if list.items?.length}
    <ul class="card rows">
      {#each list.items.slice(0, overview ? OVERVIEW_LIMIT : undefined) as w (w.mbid)}
        <WantedRow {board} wanted={w} {online} details={!overview && group === "loading" && board.admin} />
      {/each}
    </ul>
  {:else if list.items}
    <p class="muted">{empty[group]()}</p>
  {/if}
  {#if !overview || list.failed}<MoreRows {list} />{/if}
</RequestGroup>
