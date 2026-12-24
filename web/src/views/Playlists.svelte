<script lang="ts">
  // The person's playlists as cards, and the button for a new one.
  import { m } from "../lib/paraglide/messages.js";
  import { api, type Playlist } from "../lib/api";
  import { downloads } from "../lib/downloads.svelte";
  import { playPlaylist } from "../lib/playlists";
  import { router } from "../lib/router.svelte";
  import { toast } from "../lib/toast.svelte";
  import Icon from "../components/ui/Icon.svelte";
  import PlaylistCard from "../components/playlists/PlaylistCard.svelte";
  import PlaylistImportDialog from "../components/playlists/PlaylistImportDialog.svelte";
  import PlaylistNameDialog from "../components/playlists/PlaylistNameDialog.svelte";

  let items = $state<Playlist[] | null>(null);
  let failed = $state(false);
  let creating = $state(false);
  let importing = $state(false);
  let playing = $state<number | null>(null);
  let reload = $state(0);
  // Playlists of others: a failure here only hides the section.
  let shared = $state<Playlist[]>([]);

  $effect(() => {
    reload;
    const ctrl = new AbortController();
    failed = false;
    api
      .playlists(ctrl.signal)
      .then((l) => (items = l))
      .catch((e) => {
        if (e.name !== "AbortError") failed = true;
      });
    api
      .sharedPlaylists(ctrl.signal)
      .then((l) => (shared = l))
      .catch(() => {});
    return () => ctrl.abort();
  });

  async function play(p: Playlist) {
    playing = p.id;
    try {
      await playPlaylist(p, false);
    } catch {
      toast.show(m.playlist_failed());
    } finally {
      playing = null;
    }
  }

  function imported(id: number, name: string) {
    importing = false;
    toast.show(m.pimport_started({ name }));
    router.go(`/playlists/${id}`);
  }

  function importedMany(count: number) {
    importing = false;
    toast.show(m.lib_imported({ count: String(count) }));
    reload++;
  }

  function created(p: Playlist) {
    creating = false;
    toast.show(m.playlist_created({ name: p.name }));
    router.go(`/playlists/${p.id}`);
  }
</script>

<div class="page">
  <header class="head">
    <h1 class="page-title">{m.playlists_title()}</h1>
    <!-- Making and importing playlists needs the server. -->
    <div class="head-actions" hidden={downloads.offline}>
      <a class="btn btn-secondary" href="/playlists/imports">
        <Icon name="restore" size={16} />
        {m.ovw_title()}
      </a>
      <button type="button" class="btn btn-secondary" onclick={() => (importing = true)}>
        <Icon name="download" size={16} />
        {m.pimport_button()}
      </button>
      <button type="button" class="btn btn-primary" onclick={() => (creating = true)}>
        <Icon name="plus" size={16} />
        {m.playlists_new()}
      </button>
    </div>
  </header>

  {#if failed && items === null}
    <section class="card empty">
      <p class="muted">{m.playlists_failed()}</p>
      <button type="button" class="btn btn-secondary" onclick={() => reload++}>{m.retry()}</button>
    </section>
  {:else if items === null}
    <div class="grid" aria-hidden="true">
      {#each Array(4) as _, i (i)}<div class="skeleton"></div>{/each}
    </div>
  {:else if items.length === 0}
    <section class="card empty">
      <span class="spark" aria-hidden="true"><Icon name="sparkle" size={22} /></span>
      <h2>{m.playlists_empty_title()}</h2>
      <p class="muted">{m.playlists_empty_body()}</p>
      <div class="head-actions" hidden={downloads.offline}>
        <button type="button" class="btn btn-secondary" onclick={() => (creating = true)}>{m.playlists_new()}</button>
        <button type="button" class="btn btn-secondary" onclick={() => (importing = true)}>
          <Icon name="download" size={16} />
          {m.pimport_button()}
        </button>
      </div>
    </section>
  {:else}
    <div class="grid">
      {#each items as p (p.id)}
        <PlaylistCard playlist={p} busy={playing !== null} onplay={() => play(p)} />
      {/each}
    </div>
  {/if}

  {#if shared.length > 0}
    <section class="shared" aria-labelledby="shared-title">
      <h2 id="shared-title" class="section-title">{m.playlists_shared_title()}</h2>
      <div class="grid">
        {#each shared as p (p.id)}
          <PlaylistCard playlist={p} showOwner busy={playing !== null} onplay={() => play(p)} />
        {/each}
      </div>
    </section>
  {/if}
</div>

{#if creating}
  <PlaylistNameDialog onclose={() => (creating = false)} ondone={created} />
{/if}

{#if importing}
  <PlaylistImportDialog onclose={() => (importing = false)} ondone={imported} ondoneMany={importedMany} />
{/if}

<style>
  .head-actions[hidden] {
    display: none;
  }
  .head-actions {
    display: flex;
    flex-wrap: wrap;
    justify-content: flex-end;
    gap: 8px;
  }
  .head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
    margin-bottom: 24px;
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(188px, 1fr));
    gap: 16px;
  }
  .shared {
    margin-top: 36px;
  }
  .section-title {
    font-size: 22px;
    margin: 0 0 16px;
  }
  .skeleton {
    height: 280px;
    border-radius: 26px;
    background: var(--fj-track);
  }
  .empty {
    max-width: 560px;
    padding: 28px;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 10px;
  }
  .empty h2 {
    font-size: 22px;
  }
  .empty p {
    margin: 0;
  }
  .spark {
    width: 44px;
    height: 44px;
    border-radius: 22px;
    background: var(--fj-alt-tint);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  @media (max-width: 720px) {
    .grid {
      grid-template-columns: repeat(2, minmax(0, 1fr));
      gap: 12px;
    }
    .page-title {
      font-size: 30px;
    }
    .head {
      flex-wrap: wrap;
    }
  }
</style>
