<script lang="ts">
  // "Übernahmen": everything taken over from other services, also the lists that only like songs and have no
  // playlist page. Each row shows what came of it and has the switches; a list without a playlist opens its detail.
  import { m } from "../lib/paraglide/messages.js";
  import { api, type PlaylistImport } from "../lib/api";
  import { importErrorText } from "../lib/playlistImport";
  import { toast } from "../lib/toast.svelte";
  import ImportRow from "../components/playlists/ImportRow.svelte";

  let items = $state<PlaylistImport[] | null>(null);
  let failed = $state(false);

  async function load() {
    try {
      items = await api.importList();
      failed = false;
    } catch {
      failed = items === null;
    }
  }

  $effect(() => {
    load();
  });

  // While something is going on the numbers move.
  $effect(() => {
    if (!items?.some((i) => i.working)) return;
    const timer = setInterval(load, 3000);
    return () => clearInterval(timer);
  });

  async function change(i: PlaylistImport, on: boolean) {
    try {
      const now = await api.updateImport(i.id, { sync: on });
      items = items!.map((x) => (x.id === i.id ? now : x));
    } catch (e) {
      toast.show(importErrorText(e));
    }
  }

  async function now(i: PlaylistImport) {
    try {
      const upd = await api.syncImport(i.id);
      items = items!.map((x) => (x.id === i.id ? upd : x));
      toast.show(m.pimport_now_started());
    } catch (e) {
      toast.show(importErrorText(e));
    }
  }
</script>

<div class="page">
  <header class="head">
    <div>
      <h1 class="page-title">{m.ovw_title()}</h1>
      <p class="muted sub"><a href="/playlists">{m.ovw_back()}</a></p>
    </div>
  </header>
  {#if failed}
    <section class="card empty"><p class="muted">{m.error_generic()}</p></section>
  {:else if items === null}
    <p class="muted" role="status">{m.sp_loading()}</p>
  {:else if items.length === 0}
    <section class="card empty"><p class="muted">{m.ovw_empty()}</p></section>
  {:else}
    <ul class="list">
      {#each items as i (i.id)}
        <ImportRow imp={i} onsync={(on) => change(i, on)} onnow={() => now(i)} />
      {/each}
    </ul>
  {/if}
</div>

<style>
  .head {
    margin-bottom: 20px;
  }
  .sub {
    margin: 4px 0 0;
  }
  .list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 10px;
    max-width: 760px;
  }
  .empty {
    padding: 28px;
    max-width: 760px;
  }
  .empty p {
    margin: 0;
  }
</style>
