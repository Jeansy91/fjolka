<script lang="ts">
  // The Spotify card of the settings: connect your own Spotify account (a guide walks you through it),
  // see who you are connected as, disconnect, and open the list of your playlists to import.
  import { onMount } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, type SpotifyConnection } from "../../lib/api";
  import { router } from "../../lib/router.svelte";
  import { toast } from "../../lib/toast.svelte";
  import Icon from "../ui/Icon.svelte";
  import PlaylistImportDialog from "./PlaylistImportDialog.svelte";
  import SpotifyWizard from "./SpotifyWizard.svelte";

  let conn = $state<SpotifyConnection | null>(null);
  let failed = $state(false);
  let wizard = $state(false);
  let importing = $state(false);
  let busy = $state(false);

  function load() {
    return api
      .spotifyConnection()
      .then((c) => (conn = c))
      .catch(() => (failed = true));
  }

  onMount(() => {
    load();
    // Back from Spotify when the redirect address points at Fjolka itself.
    const q = new URLSearchParams(location.search);
    const result = q.get("spotify");
    if (result) {
      toast.show(result === "connected" ? m.sp_toast_connected() : q.get("reason") === "denied" ? m.sp_toast_denied() : m.sp_toast_failed());
      history.replaceState(null, "", location.pathname);
    }
  });

  async function disconnect() {
    busy = true;
    try {
      await api.spotifyDisconnect();
      toast.show(m.sp_disconnected());
      await load();
    } catch {
      toast.show(m.error_generic());
    } finally {
      busy = false;
    }
  }

  function pick() {
    wizard = false;
    importing = true;
  }
</script>

<section class="card">
  <div class="title">
    <span class="logo" aria-hidden="true"><Icon name="link" size={22} /></span>
    <h2>{m.sp_section()}</h2>
  </div>
  {#if failed}
    <p class="muted">{m.error_generic()}</p>
  {:else if conn}
    {#if conn.connected}
      <p class="who">
        <Icon name="check" size={20} />
        <span>{m.sp_connected_as({ name: conn.displayName })}</span>
      </p>
      <p class="muted">{m.sp_hint_docs()}</p>
      <div class="row">
        <button type="button" class="btn btn-primary" onclick={() => (importing = true)}>{m.sp_pick()}</button>
        <button type="button" class="btn btn-secondary" disabled={busy} onclick={disconnect}>{m.sp_disconnect()}</button>
      </div>
    {:else}
      <p>{m.sp_card_intro()}</p>
      <p class="muted">{m.sp_card_need()}</p>
      <div class="row">
        <button type="button" class="btn btn-primary" onclick={() => (wizard = true)}>{conn.configured ? m.sp_continue() : m.sp_connect()}</button>
        {#if conn.configured}<span class="chip">{m.sp_client_saved()}</span>{/if}
      </div>
    {/if}
  {/if}
</section>

{#if wizard}
  <SpotifyWizard onclose={() => { wizard = false; load(); }} onpick={pick} ondone={load} />
{/if}
{#if importing}
  <PlaylistImportDialog
    initialTab="mine"
    initialSource="spotify"
    onclose={() => (importing = false)}
    ondone={(id, name) => {
      importing = false;
      toast.show(m.pimport_started({ name }));
      router.go(`/playlists/${id}`);
    }}
    ondoneMany={(count) => {
      importing = false;
      toast.show(m.lib_imported({ count: String(count) }));
      router.go("/playlists");
    }}
  />
{/if}

<style>
  section {
    padding: 28px 32px;
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  p {
    margin: 0;
    line-height: 1.45;
  }
  h2 {
    font-size: 20px;
    font-weight: 600;
    letter-spacing: -0.01em;
  }
  .title {
    display: flex;
    align-items: center;
    gap: 12px;
  }
  .logo {
    width: 40px;
    height: 40px;
    border-radius: 20px;
    background: var(--fj-block);
    color: var(--fj-on-block);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .who {
    display: flex;
    align-items: center;
    gap: 10px;
    font-weight: 600;
    font-size: 17px;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  }
  .chip {
    display: inline-flex;
    align-items: center;
    height: 26px;
    padding: 0 11px;
    border-radius: 13px;
    font-size: 13px;
    font-weight: 600;
    background: var(--fj-tint);
  }
  @media (max-width: 720px) {
    section {
      padding: 22px 18px;
    }
  }
</style>
