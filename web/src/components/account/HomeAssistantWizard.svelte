<script lang="ts">
  // Setting up the Home Assistant sensor: device, sensor block, card block. The key lives only in
  // this component and is gone when it closes.
  import { onMount } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, type CastDevice, type HomeAssistantKey } from "../../lib/api";
  import { cardYaml, sensorYaml } from "../../lib/homeAssistant";
  import Icon from "../ui/Icon.svelte";
  import WizardFrame from "../ui/WizardFrame.svelte";
  import CopyButton from "./CopyButton.svelte";

  let {
    replaces,
    onclose,
    oncreated,
  }: {
    /** There is a key already, which the new one replaces. */
    replaces: boolean;
    onclose: () => void;
    oncreated: (key: HomeAssistantKey) => void;
  } = $props();

  let step = $state(1);
  let devices = $state<CastDevice[]>([]);
  let loading = $state(true);
  let loadFailed = $state(false);
  /** Null: all of them. */
  let device = $state<CastDevice | null>(null);
  let secret = $state("");
  let busy = $state(false);
  let error = $state("");

  const titles = $derived([m.ha_device_title(), m.ha_sensor_title(), m.ha_card_title()]);
  const sensor = $derived(sensorYaml({ origin: window.location.origin, key: secret, device }));
  const card = $derived(cardYaml({ device, nothing: m.ha_card_nothing() }));
  const local = ["localhost", "127.0.0.1", "[::1]"].includes(window.location.hostname);

  onMount(async () => {
    try {
      // Each device once.
      devices = [...new Map((await api.castDevices()).items.map((d) => [d.id, d])).values()];
    } catch {
      loadFailed = true;
    }
    loading = false;
  });

  async function create() {
    busy = true;
    error = "";
    try {
      const created = await api.createHomeAssistantKey();
      secret = created.secret;
      step = 2;
      oncreated(created.key);
    } catch {
      error = m.error_generic();
    }
    busy = false;
  }

  const focus = (el: HTMLElement) => el.focus();
</script>

{#snippet yaml(text: string, label: string)}
  <!-- svelte-ignore a11y_no_noninteractive_tabindex (it scrolls, so the keyboard has to get there) -->
  <pre role="region" aria-label={label} tabindex="0" {@attach focus}>{text}</pre>
  <div class="copy"><CopyButton {text} /></div>
{/snippet}

<!-- A click beside step 2 would lose the key. -->
<WizardFrame title={m.ha_title()} {step} total={3} heading={titles[step - 1]} {onclose} locked={busy || step === 2}>
  {#if step === 1}
    <p class="text">{m.ha_device_text()}</p>
    <fieldset>
      <legend class="visually-hidden">{m.ha_device_title()}</legend>
      <div class="choices">
        <button type="button" class="choice" aria-pressed={device === null} disabled={busy} onclick={() => (device = null)} {@attach focus}>{m.ha_device_all()}</button>
        {#each devices as d (d.id)}
          <button type="button" class="choice" aria-pressed={device?.id === d.id} disabled={busy} onclick={() => (device = d)}>{d.name}</button>
        {/each}
      </div>
    </fieldset>
    {#if loading}
      <p class="muted note" role="status">{m.scast_loading()}</p>
    {:else if loadFailed}
      <p class="error" role="alert">{m.scast_load_failed()}</p>
    {:else if !devices.length}
      <p class="muted note">{m.scast_empty()}</p>
    {/if}
    {#if replaces}<p class="expect"><Icon name="info" size={20} /><span>{m.ha_replace_note()}</span></p>{/if}
  {:else if step === 2}
    <p class="text">{m.ha_sensor_text()}</p>
    {#if local}<p class="expect"><Icon name="info" size={20} /><span>{m.ha_localhost()}</span></p>{/if}
    {@render yaml(sensor, m.ha_sensor_yaml())}
    <p class="note">{m.ha_sensor_once()}</p>
    <p class="note">{m.ha_sensor_rest()}</p>
  {:else}
    <p class="text">{m.ha_card_text()}</p>
    {@render yaml(card, m.ha_card_yaml())}
    <p class="note">{m.ha_card_note()}</p>
  {/if}
  {#if error}<p class="error" role="alert">{error}</p>{/if}

  {#snippet footer()}
    {#if step === 1}
      <button type="button" class="btn btn-secondary" disabled={busy} onclick={onclose}>{m.cancel()}</button>
      <button type="button" class="btn btn-primary" disabled={busy} onclick={create}>{m.ha_create_key()}</button>
    {:else if step === 2}
      <button type="button" class="btn btn-primary" onclick={() => (step = 3)}>{m.next()}</button>
    {:else}
      <button type="button" class="btn btn-secondary" onclick={() => (step = 2)}>{m.sp_w_back()}</button>
      <button type="button" class="btn btn-primary" onclick={onclose}>{m.sp_w_done()}</button>
    {/if}
  {/snippet}
</WizardFrame>

<style>
  fieldset {
    border: 0;
    margin: 0;
    padding: 0;
    min-width: 0;
    flex-shrink: 0;
  }
  .choices {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    /* Room for the rings around the choices. */
    padding: 2px;
  }
  .choices .choice {
    height: auto;
    min-height: 44px;
    max-width: 100%;
    padding: 8px 18px;
    border-radius: 22px;
    border: 0;
    background: var(--fj-bg);
    box-shadow: 0 0 0 1px var(--fj-line);
    font-size: 15px;
    overflow-wrap: anywhere;
  }
  .choices .choice[aria-pressed="true"] {
    box-shadow: 0 0 0 2px var(--fj-text);
    font-weight: 600;
  }
  pre {
    margin: 0;
    flex-shrink: 0;
    max-height: 240px;
    overflow: auto;
    padding: 14px 16px;
    border-radius: 18px;
    background: var(--fj-bg);
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    font-size: 13px;
    line-height: 1.5;
  }
  .copy {
    display: flex;
    justify-content: flex-end;
    flex-shrink: 0;
  }
</style>
