<script lang="ts">
  // The detail of one taken-over list, for lists that only like songs (a playlist has its own page): what is
  // here, what is missing (with the wish button), the switches and "forget".
  import { m } from "../lib/paraglide/messages.js";
  import { api, type PlaylistImport } from "../lib/api";
  import { importErrorText } from "../lib/playlistImport";
  import { router } from "../lib/router.svelte";
  import { toast } from "../lib/toast.svelte";
  import Icon from "../components/ui/Icon.svelte";
  import ImportMissing from "../components/playlists/ImportMissing.svelte";
  import ImportSource from "../components/playlists/ImportSource.svelte";
  import Switch from "../components/ui/Switch.svelte";

  let { id }: { id: number } = $props();

  let imp = $state<PlaylistImport | null>(null);
  let status = $state<"loading" | "ok" | "missing">("loading");

  async function load() {
    try {
      imp = (await api.playlistImport(id, { limit: 1 })).import;
      status = "ok";
    } catch {
      if (status === "loading") status = "missing";
    }
  }

  $effect(() => {
    id;
    status = "loading";
    load();
  });

  $effect(() => {
    if (!imp || !(imp.working || imp.counts.queued > 0)) return;
    const timer = setInterval(load, imp.working ? 3000 : 30000);
    return () => clearInterval(timer);
  });

  const name = $derived(imp ? (imp.favorites ? m.lib_fav_name({ service: imp.providerName }) : imp.sourceName || imp.providerName) : "");

  async function change(changes: { sync?: boolean; fetchMissing?: boolean }) {
    if (!imp) return;
    try {
      imp = await api.updateImport(imp.id, changes);
    } catch (e) {
      toast.show(importErrorText(e));
    }
  }

  async function now() {
    if (!imp) return;
    try {
      imp = await api.syncImport(imp.id);
      toast.show(m.pimport_now_started());
    } catch (e) {
      toast.show(importErrorText(e));
    }
  }

  // The import whose missing songs were asked for again: the button stays while that search runs, even
  // if no song counts as missing in the meantime.
  let searchedAgain = $state(0);
  const canSearchAgain = $derived(
    !!imp && (imp.counts.missing + imp.counts.notFound + imp.counts.queued > 0 || (imp.working && searchedAgain === imp.id)),
  );

  async function searchAgain() {
    if (!imp) return;
    try {
      searchedAgain = imp.id;
      imp = await api.searchImportAgain(imp.id);
      toast.show(m.pimport_search_again_started());
    } catch (e) {
      toast.show(importErrorText(e));
    }
  }

  async function forget() {
    if (!imp) return;
    try {
      await api.forgetImport(imp.id);
      toast.show(m.pimport_forgotten());
      router.go("/playlists/imports");
    } catch (e) {
      toast.show(importErrorText(e));
    }
  }
</script>

<div class="page">
  {#if status === "missing"}
    <section class="card empty"><p class="muted">{m.ovw_gone()}</p><a class="btn btn-secondary" href="/playlists/imports">{m.ovw_back_list()}</a></section>
  {:else if imp}
    <header class="head">
      <p class="muted back"><a href="/playlists/imports">{m.ovw_back_list()}</a></p>
      <h1 class="page-title">{name}</h1>
      <ImportSource {imp} />
      {#if imp.likeSongs}
        <p class="likes"><Icon name="heart" size={18} /><span>{m.ovw_likes_long({ count: String(imp.liked) })}</span></p>
      {/if}
    </header>
    <div class="opts">
      {#if imp.refreshable}
        <div class="opt">
          <span class="opt-title" id="imp-sync">{m.pimport_sync()}</span>
          <Switch checked={imp.sync} labelledby="imp-sync" onchange={(on) => change({ sync: on })} />
        </div>
      {/if}
      {#if imp.canFetch}
        <div class="opt">
          <span class="opt-title" id="imp-fetch">{m.pimport_fetch()}</span>
          <Switch checked={imp.fetchMissing} labelledby="imp-fetch" onchange={(on) => change({ fetchMissing: on })} />
        </div>
      {/if}
      <div class="btns">
        {#if imp.refreshable}<button type="button" class="btn btn-secondary" disabled={imp.working} onclick={now}><Icon name="restore" size={16} />{m.pimport_menu_now()}</button>{/if}
        <button type="button" class="btn btn-secondary" onclick={forget}><Icon name="close" size={16} />{m.pimport_menu_forget()}</button>
        {#if canSearchAgain}<button type="button" class="btn btn-flat search-again" disabled={imp.working} onclick={searchAgain}><Icon name="search" size={16} />{m.pimport_search_again()}</button>{/if}
      </div>
      <p class="muted note">{m.ovw_forget_hint()}</p>
    </div>
    <ImportMissing {imp} />
  {:else}
    <p class="muted" role="status">{m.sp_loading()}</p>
  {/if}
</div>

<style>
  .head {
    display: flex;
    flex-direction: column;
    gap: 10px;
    margin-bottom: 20px;
  }
  .back {
    margin: 0;
  }
  .likes {
    margin: 0;
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 15px;
  }
  .opts {
    display: flex;
    flex-direction: column;
    gap: 8px;
    max-width: 560px;
  }
  .opt {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 14px;
    padding: 10px 14px;
    border-radius: 18px;
    background: var(--fj-surface);
  }
  .opt-title {
    font-weight: 600;
  }
  .btns {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .note {
    margin: 0;
    font-size: 13.5px;
  }
  .empty {
    padding: 28px;
    display: flex;
    flex-direction: column;
    gap: 12px;
    align-items: flex-start;
    max-width: 560px;
  }
  .empty p {
    margin: 0;
  }
</style>
