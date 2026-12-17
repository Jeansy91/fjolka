<script lang="ts">
  // Tab "Beobachtet": the monitored artists.
  import { untrack } from "svelte";
  import { m } from "../lib/paraglide/messages.js";
  import { api, type MonitoredArtist } from "../lib/api";
  import { PagedItems } from "../lib/paged.svelte";
  import { requests } from "../lib/requests.svelte";
  import { toast } from "../lib/toast.svelte";
  import MoreRows from "./MoreRows.svelte";
  import NameTile from "./NameTile.svelte";
  import StatusChip from "./StatusChip.svelte";

  let { admin, onchange }: { admin: boolean; onchange: () => void } = $props();

  const list = new PagedItems<MonitoredArtist>((limit, cursor) => api.monitored(limit, cursor));
  $effect(() => {
    untrack(() => list.reset());
  });

  async function guarded(fn: () => Promise<unknown>) {
    try {
      await fn();
    } catch (e) {
      toast.show(requests.errorText(e));
    }
    list.refresh();
    onchange();
  }
  const remove = (a: MonitoredArtist) => guarded(() => api.removeMonitored(a.mbid));
  const toggleNew = (a: MonitoredArtist) => guarded(() => api.setMonitorNew(a.mbid, !a.monitorNew));
</script>

<div class="panel">
  <section aria-labelledby="req-monitored">
    <h2 class="section-title" id="req-monitored">{m.req_monitored()}</h2>
    {#if list.items?.length}
      <ul class="card rows">
        {#each list.items as a (a.mbid)}
          <li class="row">
            <NameTile name={a.name} size="48px" />
            <div class="main">
              <a class="title" href={a.libraryId !== null ? `/artists/${a.libraryId}` : `/requests/artist/${a.mbid}`}>{a.name}</a>
              {#if a.addedBy}<span class="meta">{m.req_by({ name: a.addedBy.name })}</span>{/if}
            </div>
            <div class="side">
              {#if admin}
                <button type="button" class="btn btn-toggle" aria-pressed={a.monitorNew} aria-label={m.req_monitored_new_aria({ name: a.name })} onclick={() => toggleNew(a)}>{m.req_monitored_new()}</button>
                <button type="button" class="btn btn-quiet" aria-label={m.req_remove_aria({ name: a.name })} onclick={() => remove(a)}>{m.req_remove()}</button>
              {:else if a.monitorNew}
                <StatusChip tone="info" label={m.req_monitored_new()} />
              {/if}
            </div>
          </li>
        {/each}
      </ul>
      <MoreRows {list} />
      <p class="muted hint">{m.req_monitored_hint()}</p>
    {:else if list.items}
      <p class="muted">{m.req_monitored_empty()}</p>
    {:else if list.failed}
      <MoreRows {list} />
    {/if}
  </section>
</div>
