<script lang="ts">
  // The monitored artists, in two columns on wide screens.
  import { m } from "../../lib/paraglide/messages.js";
  import { api, type MonitoredArtist } from "../../lib/api";
  import { MONITORED_LIMIT } from "../../lib/requestsPage";
  import { toast } from "../../lib/toast.svelte";
  import NameTile from "../library/NameTile.svelte";
  import MoreRows from "../ui/MoreRows.svelte";
  import StatusChip from "../ui/StatusChip.svelte";
  import Switch from "../ui/Switch.svelte";
  import type { Board } from "./board.svelte";
  import RequestGroup from "./RequestGroup.svelte";
  import RowMenu from "./RowMenu.svelte";

  let { board, overview, wide }: { board: Board; overview: boolean; wide: boolean } = $props();

  const list = $derived(board.monitored);
  const remove = (a: MonitoredArtist) => board.guarded(() => api.removeMonitored(a.mbid));
  const setNew = (a: MonitoredArtist, on: boolean) => board.guarded(() => api.setMonitorNew(a.mbid, on));
  const setPast = (a: MonitoredArtist, on: boolean) =>
    board.guarded(async () => {
      await api.setMonitorPast(a.mbid, on);
      toast.show(on ? m.req_past_on({ name: a.name }) : m.req_past_off({ name: a.name }));
    });

  // While older albums are still being looked up, look again every few seconds.
  const pending = $derived(!!list.items?.some((a) => a.pastPending));
  $effect(() => {
    if (!pending) return;
    const timer = setInterval(() => {
      if (!document.hidden) list.refresh();
    }, 5000);
    return () => clearInterval(timer);
  });
</script>

<RequestGroup group="monitored" title={m.req_monitored()} count={list.total} {overview}>
  {#if list.items?.length}
    <ul class="card rows" class:two-up={wide}>
      {#each list.items.slice(0, overview ? MONITORED_LIMIT : undefined) as a (a.mbid)}
        <li class="row">
          <NameTile name={a.name} size="48px" />
          <div class="main">
            <a class="title" href={a.libraryId !== null ? `/artists/${a.libraryId}` : `/requests/artist/${a.mbid}`}>{a.name}</a>
            {#if a.addedBy}<span class="meta">{m.req_by({ name: a.addedBy.name })}</span>{/if}
            {#if a.pastPending}<span class="meta small wrap">{m.req_past_pending()}</span>{/if}
          </div>
          <div class="side" class:flags={!board.admin} class:switches={board.admin}>
            {#if board.admin}
              <span class="flag">
                <span aria-hidden="true">{m.req_switch_new()}</span>
                <span class="visually-hidden" id={`new-${a.mbid}`}>{m.req_monitored_new_aria({ name: a.name })}</span>
                <Switch checked={a.monitorNew} labelledby={`new-${a.mbid}`} onchange={(on) => setNew(a, on)} />
              </span>
              <span class="flag">
                <span aria-hidden="true">{m.req_past()}</span>
                <span class="visually-hidden" id={`past-${a.mbid}`}>{m.req_past_aria({ name: a.name })}</span>
                <Switch checked={a.monitorPast} labelledby={`past-${a.mbid}`} onchange={(on) => setPast(a, on)} />
              </span>
              <RowMenu name={a.name} items={[{ label: m.req_remove(), aria: m.req_remove_aria({ name: a.name }), onpick: () => remove(a) }]} />
            {:else}
              {#if a.monitorNew}<StatusChip tone="info" label={m.req_monitored_new()} />{/if}
              {#if a.monitorPast}<StatusChip tone="info" label={m.req_past()} />{/if}
            {/if}
          </div>
        </li>
      {/each}
    </ul>
  {:else if list.items}
    <p class="muted">{m.req_monitored_empty()}</p>
  {/if}
  {#if !overview || list.failed}<MoreRows {list} />{/if}
  {#if !overview && list.items?.length}<p class="muted hint">{m.req_monitored_hint()}</p>{/if}
</RequestGroup>

<style>
  .flag {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-size: 14px;
    white-space: nowrap;
  }
</style>
