<script lang="ts">
  // The "Playlists" chip of the search: those on this server, then a group per service.
  import { m } from "../../lib/paraglide/messages.js";
  import { cardPlayer, localPlaylistSearch, servicePlaylistSearch } from "../../lib/playlistSearch.svelte";
  import ExternalImportDialog from "./ExternalImportDialog.svelte";
  import ExternalPlaylistCard from "./ExternalPlaylistCard.svelte";
  import PlaylistCard from "./PlaylistCard.svelte";
  import PlaylistCardSkeleton from "./PlaylistCardSkeleton.svelte";

  let { q }: { q: string } = $props();

  const local = localPlaylistSearch(() => q, 100);
  const services = servicePlaylistSearch(() => q);
  const player = cardPlayer();

  // Services that found nothing have no group; those waiting for an account get a line at the end.
  const groups = $derived(services.groups.filter((g) => g.status === "loading" || g.status === "failed" || (g.status === "done" && g.items.length)));
  const needsSpotify = $derived(services.groups.some((g) => g.status === "account"));
  const nothing = $derived(!local.busy && !local.failed && !services.busy && !local.items.length && !groups.length);

  let importUrl = $state("");
</script>

{#snippet skeletons()}
  <div class="grid">
    {#each Array(4) as _, i (i)}<PlaylistCardSkeleton />{/each}
  </div>
{/snippet}

{#if local.busy || local.items.length || local.failed}
  <section aria-busy={local.busy}>
    <h2 class="visually-hidden">{m.playlists_title()}</h2>
    {#if local.busy}
      {@render skeletons()}
    {:else if local.failed}
      <p class="muted">{m.load_error()}</p>
    {:else}
      <div class="grid">
        {#each local.items as p (p.id)}
          <PlaylistCard playlist={p} showOwner={!p.own} busy={player.busy} onplay={() => player.play(p)} />
        {/each}
      </div>
    {/if}
  </section>
{/if}

{#each groups as group (group.id)}
  <section aria-busy={group.status === "loading"}>
    <h2 class="section-title">{group.name}</h2>
    {#if group.status === "loading"}
      {@render skeletons()}
    {:else if group.status === "failed"}
      <div class="quiet" role="status">
        <p class="muted">{m.search_provider_failed({ name: group.name })}</p>
        <button type="button" class="btn btn-secondary" onclick={() => services.retry(group)}>{m.retry()}</button>
      </div>
    {:else}
      <div class="grid">
        {#each group.items as p (p.ref)}
          <ExternalPlaylistCard playlist={p} showService={false} onimport={() => (importUrl = p.url)} />
        {/each}
      </div>
    {/if}
  </section>
{/each}

{#if needsSpotify}
  <p class="account"><a class="muted" href="/settings/spotify">{m.search_spotify_connect()}</a></p>
{/if}

{#if nothing}
  <p class="muted none">{m.search_playlists_empty({ query: q })}</p>
{/if}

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
  /* The measurements of the playlists page. */
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(188px, 1fr));
    gap: 16px;
  }
  .quiet {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 16px;
  }
  .quiet p {
    margin: 0;
  }
  .account,
  .none {
    margin: 32px 0 0;
  }
  .account a {
    display: inline-block;
    padding: 10px 0;
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  @media (max-width: 720px) {
    .grid {
      grid-template-columns: repeat(2, minmax(0, 1fr));
      gap: 12px;
    }
  }
</style>
