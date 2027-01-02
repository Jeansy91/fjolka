<script lang="ts">
  // The Chromecasts the server found on its network and, in the Android app,
  // those on the phone's, and Google's chooser for devices elsewhere. Admins can
  // add a device by its address. The players of Music Assistant follow in a
  // group of their own.
  import { onMount } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { ApiError, type CastDevice } from "../../lib/api";
  import { cast } from "../../lib/cast.svelte";
  import { mergeCastDevices, type ListedDevice } from "../../lib/castDevices";
  import { player } from "../../lib/player.svelte";
  import { serverCast } from "../../lib/serverCast.svelte";
  import { session } from "../../lib/session.svelte";
  import { toast } from "../../lib/toast.svelte";
  import GuideWizard, { type Step } from "../ui/GuideWizard.svelte";
  import Icon, { type IconName } from "../ui/Icon.svelte";
  import VolumeSlider from "./VolumeSlider.svelte";

  /** `onpicked` is called once a device was chosen. */
  let { onpicked }: { onpicked: () => void } = $props();

  const icons: Record<CastDevice["kind"], IconName> = { video: "tv", audio: "speaker", group: "speakers" };

  const activeId = $derived(serverCast.session && serverCast.session.status !== "error" ? serverCast.session.deviceId : "");
  // Google's chooser only works in Chromium on https, with its script loaded.
  const chooser = $derived(cast.enabled && cast.supported && cast.state !== "off" && cast.state !== "loading");

  let adding = $state(false);

  const devices = $derived(mergeCastDevices(serverCast.devices, serverCast.found, session.isAdmin));
  const chromecasts = $derived(devices.filter((d) => !d.via));
  const players = $derived(devices.filter((d) => d.via === "music-assistant"));
  // With nothing but players, theirs is the only heading.
  const heading = $derived(players.length && !chromecasts.length && !chooser ? "Music Assistant" : "Chromecast");
  // The loud way to add one: nothing finds devices here by itself.
  const helpless = $derived(!players.length && serverCast.discovery === "none" && (!player.canSearchCast || (!serverCast.searching && !serverCast.found.length)));

  onMount(() => {
    serverCast.loadDevices();
    serverCast.refresh();
  });

  function pick(d: ListedDevice) {
    // The one that already runs: take control, keep its queue.
    if (d.id === activeId) {
      if (!player.remote) player.joinSession();
    } else if (d.addAt && player.current) return void addAndCast(d);
    // Without a song it only says to pick one.
    else void player.castTo(d.id);
    onpicked();
  }

  // The server is given the address the app found, then plays there.
  async function addAndCast(d: ListedDevice) {
    if (serverCast.adding) return;
    serverCast.adding = d.id;
    // The server's list may still be on its way, and have the device.
    await serverCast.listed;
    const now = devices.find((x) => x.id === d.id) ?? devices.find((x) => x.host === d.addAt && (!x.addAt || x.addAt === x.host)) ?? d;
    let id = now.id;
    try {
      if (now.addAt) id = await serverCast.register(now, now.addAt);
      // Added anew under another ID: the entry with the old address goes.
      if (now.manual && id !== now.id) await serverCast.removeDevice(now.id).catch(() => {});
    } catch (e) {
      const full = e instanceof ApiError && e.code === "too_many_devices";
      return toast.show(full ? m.scast_list_full() : m.scast_server_unreachable({ name: d.name }));
    } finally {
      serverCast.adding = null;
    }
    onpicked();
    await player.castTo(id);
  }

  // The Chromecast can't reach an address that only this computer knows.
  function other() {
    if (!cast.connected && cast.localAddress) toast.show(m.cast_local_toast());
    onpicked();
    cast.toggleSession();
  }

  async function remove(d: CastDevice) {
    try {
      await serverCast.removeDevice(d.id);
    } catch {
      toast.show(m.scast_remove_failed());
    }
  }

  const steps: Step[] = $derived([
    { title: m.scast_w1_title(), items: [m.scast_w1_a(), m.scast_w1_b(), m.scast_w1_c()] },
    { title: m.scast_w2_title(), text: m.scast_w2_text() },
  ]);

  async function add(value: string | File): Promise<string | null> {
    try {
      await serverCast.addDevice(String(value));
    } catch (e) {
      const code = e instanceof ApiError ? e.code : "";
      if (code === "too_many_devices") return m.scast_list_full();
      return code === "address_not_allowed" ? m.scast_w_address() : m.scast_w_failed();
    }
    adding = false;
    return null;
  }
</script>

{#snippet row(d: ListedDevice)}
  {@const active = d.id === activeId}
  <li class:active>
    <button type="button" class="device" aria-current={active ? "true" : undefined} disabled={serverCast.adding !== null} onclick={() => pick(d)}>
      <Icon name={icons[d.kind] ?? "tv"} size={22} />
      <span class="text">
        <span class="name">{d.name}</span>
        {#if d.model}<span class="muted model">{d.model}</span>{/if}
      </span>
      {#if d.inUse && !active}<span class="muted used">{m.scast_in_use()}</span>{/if}
    </button>
    {#if active}
      <button type="button" class="quiet" onclick={() => player.stopCasting()}>{m.devices_cast_end()}</button>
    {/if}
    {#if d.manual && session.isAdmin}
      <button type="button" class="remove" aria-label={m.scast_remove({ name: d.name })} title={m.scast_remove({ name: d.name })} onclick={() => remove(d)}>
        <Icon name="close" size={16} />
      </button>
    {/if}
    {#if active && serverCast.session}
      {@const s = serverCast.session}
      <div class="volume">
        {#if s.volumeFixed}
          <p class="muted note">{m.cast_volume_fixed()}</p>
        {:else}
          <!-- A tab that doesn't follow the session keeps player.volume for this device. -->
          <VolumeSlider
            thumb
            label={m.cast_volume({ device: d.name })}
            value={s.status === "connecting" ? null : player.remote ? player.volume : s.muted ? 0 : s.volume}
            disabled={s.status === "connecting"}
            onchange={(v) => (player.remote ? player.setVolume(v) : serverCast.setVolume(v))}
          />
        {/if}
      </div>
    {/if}
  </li>
{/snippet}

<section aria-label={heading}>
  <div class="head">
    <h3>{heading}</h3>
    <button type="button" class="quiet" disabled={serverCast.loading} onclick={() => serverCast.loadDevices(true)}>{m.scast_refresh()}</button>
  </div>

  {#if serverCast.loading && !devices.length}
    <p class="muted note" role="status">{m.scast_loading()}</p>
  {:else if serverCast.loadFailed}
    <p class="muted note" role="alert">{m.scast_load_failed()}</p>
  {:else if !devices.length}
    <p class="muted note">{m.scast_empty()}</p>
  {/if}

  <ul>
    {#each heading === "Chromecast" ? chromecasts : players as d (d.id)}
      {@render row(d)}
    {/each}
    {#if chooser}
      <li class:active={cast.connected}>
        <button type="button" class="device" onclick={other}>
          <Icon name="cast" size={22} />
          <span class="text">
            <span class="name">{cast.connected ? cast.deviceName || m.scast_other() : m.scast_other()}</span>
            <span class="muted model">{cast.connected ? m.devices_cast_end() : m.scast_other_hint()}</span>
          </span>
        </button>
        {#if cast.connected}
          <div class="volume">
            <VolumeSlider thumb label={m.cast_volume({ device: cast.deviceName || m.scast_other() })} value={player.volume} onchange={(v) => player.setVolume(v)} />
          </div>
        {/if}
      </li>
    {/if}
  </ul>

  {#if session.isAdmin}
    {#if helpless}<p class="muted note">{m.scast_none_hint()}</p>{/if}
    <button type="button" class="quiet add" class:loud={helpless} onclick={() => (adding = true)}>
      <Icon name="plus" size={16} />{m.scast_add()}
    </button>
  {/if}

  {#if heading === "Chromecast" && players.length}
    <h3 class="group" id="cast-players">Music Assistant</h3>
    <ul aria-labelledby="cast-players">
      {#each players as d (d.id)}
        {@render row(d)}
      {/each}
    </ul>
  {/if}
</section>

{#if adding}
  <GuideWizard
    title={m.scast_w_title()}
    {steps}
    field={{ kind: "text", label: m.scast_w_label(), placeholder: "192.168.1.50", submit: m.scast_w_submit(), busy: m.scast_w_busy() }}
    onsubmit={add}
    onclose={() => (adding = false)}
  />
{/if}

<style>
  section {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
  }
  h3 {
    margin: 0;
    padding-left: 4px;
    font-size: 13px;
    font-weight: 600;
    color: var(--fj-muted);
    letter-spacing: 0;
  }
  .group {
    margin-top: 8px;
  }
  .note {
    margin: 0;
    line-height: 1.45;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  /* Flat fills only, no outlines. */
  li {
    display: flex;
    align-items: center;
    gap: 4px;
    border-radius: 16px;
  }
  li.active {
    background: var(--fj-tint);
    padding-right: 6px;
    flex-wrap: wrap;
    /* --fj-track is hardly visible on the tint. */
    --fj-range-rest: color-mix(in srgb, var(--fj-text) 20%, transparent);
  }
  /* A line of its own below the device. */
  .volume {
    flex: 0 0 100%;
    margin-top: -8px;
    padding: 0 6px 4px 12px;
  }
  .volume .note {
    padding-top: 8px;
    padding-bottom: 8px;
    font-size: 13px;
  }
  li:not(.active) .device:hover {
    background: var(--fj-bg);
  }
  .device {
    flex: 1;
    min-width: 0;
    min-height: 56px;
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 8px 12px;
    border: 0;
    border-radius: 16px;
    background: transparent;
    text-align: left;
  }
  .device:disabled {
    opacity: 0.5;
    cursor: default;
  }
  .device :global(svg) {
    flex-shrink: 0;
  }
  .text {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .name {
    font-weight: 600;
    overflow-wrap: anywhere;
  }
  .model,
  .used {
    font-size: 13px;
  }
  .used {
    flex-shrink: 0;
  }
  .quiet {
    min-height: 40px;
    padding: 0 14px;
    border: 0;
    border-radius: 20px;
    background: transparent;
    font-size: 14px;
    font-weight: 600;
    flex-shrink: 0;
  }
  .quiet:hover {
    background: var(--fj-bg);
  }
  .quiet:disabled {
    opacity: 0.5;
    cursor: default;
  }
  .add {
    align-self: flex-start;
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }
  .add.loud,
  .add.loud:hover {
    background: var(--fj-tint);
  }
  .remove {
    width: 40px;
    height: 40px;
    border: 0;
    border-radius: 20px;
    background: transparent;
    display: flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }
  .remove:hover {
    background: var(--fj-bg);
  }
</style>
