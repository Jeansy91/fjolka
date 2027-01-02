<script lang="ts">
  // The Home Assistant card of the apps settings. A server without casting has none.
  import { onMount, tick } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, ApiError, type HomeAssistantKey } from "../../lib/api";
  import { prefs } from "../../lib/prefs.svelte";
  import HomeAssistantWizard from "./HomeAssistantWizard.svelte";

  const dateFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium", timeStyle: "short" }));

  /** undefined until the server has answered. */
  let key = $state<HomeAssistantKey | null | undefined>(undefined);
  let error = $state("");
  let wizard = $state(false);
  let confirmRevoke = $state(false);
  let heading = $state<HTMLElement>();

  async function load() {
    try {
      ({ key } = await api.homeAssistantKey());
      error = "";
    } catch (err) {
      // 404: no casting, so the card stays away.
      if (!(err instanceof ApiError && err.status === 404)) error = m.error_generic();
    }
  }
  onMount(load);

  // The button that opened the dialog or asked may be gone by now.
  async function focusHeading() {
    await tick();
    heading?.focus();
  }

  function close() {
    wizard = false;
    focusHeading();
  }

  async function revoke() {
    try {
      await api.revokeHomeAssistantKey();
      key = null;
      confirmRevoke = false;
      error = "";
      focusHeading();
    } catch {
      error = m.error_generic();
    }
  }
</script>

{#if key !== undefined || error}
  <section class="card">
    <h2 bind:this={heading} tabindex="-1">{m.ha_title()}</h2>
    <p class="muted">{m.ha_intro()}</p>
    {#if key}
      <p class="muted small">
        {m.apps_created({ date: dateFmt.format(new Date(key.createdAt)) })} · {key.lastUsedAt ? m.apps_last_used({ date: dateFmt.format(new Date(key.lastUsedAt)) }) : m.apps_never_used()}
      </p>
      {#if !confirmRevoke}
        <div class="row">
          <button type="button" class="btn btn-secondary" onclick={() => (wizard = true)}>{m.ha_setup_again()}</button>
          <button type="button" class="btn btn-quiet" onclick={() => (confirmRevoke = true)}>{m.apps_revoke()}</button>
        </div>
      {:else}
        <p class="small">{m.ha_revoke_confirm()}</p>
        <div class="row">
          <button type="button" class="btn btn-primary" onclick={revoke}>{m.apps_revoke()}</button>
          <button type="button" class="btn btn-quiet" onclick={() => (confirmRevoke = false)}>{m.cancel()}</button>
        </div>
      {/if}
    {:else if key === null}
      <div class="row">
        <button type="button" class="btn btn-primary" onclick={() => (wizard = true)}>{m.ha_setup()}</button>
      </div>
    {/if}
    {#if error}
      <p class="muted" role="alert">{error}</p>
      {#if key === undefined}
        <div class="row">
          <button type="button" class="btn btn-secondary" onclick={load}>{m.retry()}</button>
        </div>
      {/if}
    {/if}
  </section>
{/if}

{#if wizard}
  <HomeAssistantWizard replaces={!!key} onclose={close} oncreated={(created) => (key = created)} />
{/if}
