<script lang="ts">
  // The playlists on the "All" chip of the search: a row of those on this server, and a row
  // that mixes what the other services have. Errors of the services stay silent here.
  import { m } from "../../lib/paraglide/messages.js";
  import { cardPlayer, localPlaylistSearch, servicePlaylistSearch } from "../../lib/playlistSearch.svelte";
  import { roundRobin } from "../../lib/roundRobin";
  import { searchPath } from "../../lib/router.svelte";
  import { fitColumns } from "../../lib/tiles";
  import ExternalImportDialog from "./ExternalImportDialog.svelte";
  import ExternalPlaylistCard from "./ExternalPlaylistCard.svelte";
  import PlaylistCard from "./PlaylistCard.svelte";
  import PlaylistCardSkeleton from "./PlaylistCardSkeleton.svelte";

  let {
    q,
    busy = $bindable(true),
    count = $bindable(0),
  }: {
    q: string;
    /** True until it is clear whether there is something to show. */
    busy?: boolean;
    /** Number of hits. */
    count?: number;
  } = $props();

  const PHONE_TILES = 12;
  const local = localPlaylistSearch(() => q, 20);
  const services = servicePlaylistSearch(() => q);
  const player = cardPlayer();

  let rowWidth = $state(0);
  let windowWidth = $state(window.innerWidth);
  // Cards have a frame of their own, so fewer than six of them on narrow windows.
  const cols = $derived(Math.max(4, fitColumns(rowWidth)));
  const shown = $derived(windowWidth <= 720 ? PHONE_TILES : cols);

  const external = $derived(services.busy ? [] : roundRobin(services.groups.map((g) => g.items)));
  // No skeleton before it is known that there is a service to ask.
  const asking = $derived(services.busy && services.groups.length > 0);

  $effect(() => {
    busy = local.busy || services.busy;
    count = local.items.length + external.length;
  });

  let importUrl = $state("");
</script>

<svelte:window bind:innerWidth={windowWidth} />

{#snippet heading(title: string, more: boolean)}
  <div class="head">
    <h2 class="section-title">{title}</h2>
    {#if more}
      <a class="all-link" href={searchPath(q, "playlists")} aria-label={m.search_show_all_aria({ kind: title })}>{m.search_show_all()}</a>
    {/if}
  </div>
{/snippet}

<div class="measure" bind:clientWidth={rowWidth}>
  {#if local.items.length}
    <section>
      {@render heading(m.playlists_title(), local.total > shown)}
      <div class="tile-row cards" style:--cols={cols}>
        {#each local.items.slice(0, shown) as p (p.id)}
          <PlaylistCard playlist={p} showOwner={!p.own} busy={player.busy} onplay={() => player.play(p)} />
        {/each}
      </div>
    </section>
  {/if}

  {#if asking || external.length}
    <section aria-busy={asking}>
      {@render heading(m.search_services_title(), !asking)}
      <div class="tile-row cards" style:--cols={cols}>
        {#if asking}
          {#each Array(Math.min(cols, 6)) as _, i (i)}<PlaylistCardSkeleton />{/each}
        {:else}
          {#each external.slice(0, shown) as p (`${p.provider}:${p.ref}`)}
            <ExternalPlaylistCard playlist={p} onimport={() => (importUrl = p.url)} />
          {/each}
        {/if}
      </div>
    </section>
  {/if}
</div>

{#if importUrl}
  <ExternalImportDialog url={importUrl} onclose={() => (importUrl = "")} />
{/if}

<style>
  section {
    margin-top: 32px;
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .head {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 16px;
  }
  .all-link {
    font-size: 14px;
    font-weight: 600;
    color: var(--fj-muted);
    white-space: nowrap;
  }
  .all-link:hover {
    color: var(--fj-text);
    text-decoration: underline;
  }
  /* Room for the outline of the cards where the row scrolls. */
  .cards {
    padding-top: 3px;
    padding-bottom: 3px;
    margin-top: -3px;
    margin-bottom: -3px;
  }
</style>
