<script lang="ts">
  // Administration card "Music Assistant": what it is for, or the state of the connection.
  import { m } from "../../lib/paraglide/messages.js";
  import { api, ApiError, type MusicAssistantState } from "../../lib/api";
  import MusicAssistantWizard, { errorText } from "./MusicAssistantWizard.svelte";

  let setup = $state<MusicAssistantState | null>(null);
  // 404: the server can't cast at all.
  let failed = $state<"" | "unavailable" | "error">("");
  let guide = $state(false);
  let busy = $state<"reconnect" | "remove" | null>(null);
  let confirming = $state(false);
  let error = $state("");

  const load = () =>
    api
      .musicAssistant()
      .then((s) => (setup = s))
      .catch((e) => (failed = e instanceof ApiError && e.status === 404 ? "unavailable" : "error"));
  $effect(() => {
    load();
  });

  const statusText = $derived(
    setup?.status === "ok" ? m.ma_ok() : setup?.status === "token" ? m.ma_status_token() : setup?.status === "source" ? m.ma_status_source() : m.ma_status_unreachable(),
  );

  function saved(s: MusicAssistantState) {
    setup = s;
    error = "";
  }

  async function reconnect() {
    if (!setup || busy) return;
    busy = "reconnect";
    error = "";
    try {
      saved(await api.setMusicAssistant({ url: setup.url, token: "", fjolkaUrl: setup.fjolkaUrl }));
    } catch (e) {
      error = errorText(e);
    } finally {
      busy = null;
    }
  }

  async function disconnect() {
    if (busy) return;
    busy = "remove";
    error = "";
    try {
      await api.removeMusicAssistant();
      confirming = false;
      // The guide starts empty again, with the suggested address.
      await load();
    } catch {
      error = m.ma_disconnect_failed();
    } finally {
      busy = null;
    }
  }
</script>

<section class="card">
  <h2>Music Assistant</h2>
  {#if failed === "unavailable"}
    <p class="muted">{m.ma_unavailable()}</p>
  {:else if failed}
    <p class="note" role="alert">{m.ma_load_failed()}</p>
  {:else if !setup}
    <p class="muted" role="status">{m.ma_loading()}</p>
  {:else if !setup.configured}
    <p class="muted">{m.ma_intro()}</p>
    <div class="row">
      <button type="button" class="btn btn-secondary" onclick={() => (guide = true)}>{m.ma_setup()}</button>
    </div>
  {:else}
    <p class="state" role="status">
      <span class="dot" class:on={setup.status === "ok"} aria-hidden="true"></span>
      <span>{statusText}</span>
    </p>
    <dl>
      <dt class="muted">{m.ma_address()}</dt>
      <dd>{setup.url}</dd>
    </dl>
    {#if setup.players.length}
      <p class="muted names">{m.ma_players({ n: String(setup.players.length), names: setup.players.join(", ") })}</p>
    {:else if setup.status === "ok"}
      <p class="muted">{m.ma_no_players()}</p>
    {/if}
    {#if error}<p class="note" role="alert">{error}</p>{/if}
    <div class="row">
      {#if confirming}
        <button type="button" class="btn btn-secondary" disabled={busy !== null} onclick={disconnect}>{m.ma_disconnect_confirm()}</button>
        <button type="button" class="btn btn-quiet" disabled={busy !== null} onclick={() => (confirming = false)}>{m.cancel()}</button>
      {:else}
        {#if setup.status === "source"}
          <button type="button" class="btn btn-primary" disabled={busy !== null} onclick={reconnect}>{busy === "reconnect" ? m.ma_reconnecting() : m.ma_reconnect()}</button>
        {/if}
        <button type="button" class="btn btn-secondary" disabled={busy !== null} onclick={() => (guide = true)}>{m.ma_change()}</button>
        <button type="button" class="btn btn-quiet" disabled={busy !== null} onclick={() => (confirming = true)}>{m.ma_disconnect()}</button>
      {/if}
    </div>
  {/if}
</section>

{#if guide && setup}
  <MusicAssistantWizard current={setup} onsaved={saved} onclose={() => (guide = false)} />
{/if}

<style>
  section {
    padding: 28px 32px;
    display: flex;
    flex-direction: column;
    gap: 20px;
  }
  h2 {
    font-size: 20px;
    font-weight: 600;
    letter-spacing: -0.01em;
  }
  p {
    margin: 0;
    line-height: 1.5;
  }
  .state {
    display: flex;
    align-items: baseline;
    gap: 8px;
  }
  .dot {
    flex-shrink: 0;
    width: 10px;
    height: 10px;
    border-radius: 5px;
    background: var(--fj-track);
    box-shadow: 0 0 0 1px var(--fj-line);
  }
  .dot.on {
    background: var(--fj-block);
  }
  dl {
    margin: 0;
    display: flex;
    flex-wrap: wrap;
    gap: 4px 12px;
  }
  dd {
    margin: 0;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .names {
    overflow-wrap: anywhere;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  }
  .note {
    background: var(--fj-tint);
    padding: 10px 14px;
    border-radius: 12px;
    font-size: 14px;
  }
  .btn-quiet {
    background: transparent;
    color: var(--fj-text);
  }
  .btn-quiet:hover:not(:disabled) {
    background: var(--fj-bg);
  }
  @media (max-width: 720px) {
    section {
      padding: 22px 18px;
    }
  }
</style>
