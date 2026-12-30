<script lang="ts">
  // This device and the person's others: what they play, control, continue
  // here or send there.
  import { onMount } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import type { Device } from "../../lib/api";
  import { devices, positionAt, type KnownDevice } from "../../lib/devices.svelte";
  import { player } from "../../lib/player.svelte";
  import { prefs } from "../../lib/prefs.svelte";
  import { ago, duration } from "../../lib/format";
  import Cover from "../library/Cover.svelte";
  import Icon from "../ui/Icon.svelte";
  import BluetoothDevices from "./BluetoothDevices.svelte";

  const icons = { phone: "phone", tablet: "tablet", desktop: "laptop" } as const;

  // The positions of playing devices move on while this is open.
  let now = $state(performance.now());
  onMount(() => {
    void devices.refresh();
    const timer = setInterval(() => (now = performance.now()), 1000);
    return () => clearInterval(timer);
  });

  // The device being renamed, and the text so far.
  let editing = $state<string | null>(null);
  let draft = $state("");

  function edit(id: string, name: string) {
    editing = id;
    draft = name;
  }

  function save(e: SubmitEvent) {
    e.preventDefault();
    if (editing) void devices.rename(editing, draft);
    editing = null;
  }

  function onNameKey(e: KeyboardEvent) {
    if (e.key !== "Escape") return;
    // Only the field closes, not the panel.
    e.stopPropagation();
    editing = null;
  }

  function status(d: KnownDevice): string {
    if (!d.online) return `${m.devices_offline()} · ${ago(d.updatedAt, prefs.locale)}`;
    if (d.playing) return m.devices_playing();
    return d.track ? m.devices_paused() : m.devices_online();
  }

  function focus(node: HTMLInputElement) {
    node.focus();
    node.select();
  }
</script>

{#snippet nameRow(id: string, name: string, kind: Device["kind"], text: string, forgettable: boolean)}
  <div class="who">
    <span class="kind"><Icon name={icons[kind] ?? "laptop"} size={22} /></span>
    {#if editing === id}
      <form onsubmit={save}>
        <input type="text" bind:value={draft} maxlength="60" aria-label={m.devices_name()} onkeydown={onNameKey} use:focus />
        <button type="submit" class="small-btn" aria-label={m.save()} title={m.save()}><Icon name="check" /></button>
        <button type="button" class="small-btn" aria-label={m.cancel()} title={m.cancel()} onclick={() => (editing = null)}><Icon name="close" /></button>
      </form>
    {:else}
      <span class="label">
        <strong title={name}>{name}</strong>
        {#if text}<span class="muted state">{text}</span>{/if}
      </span>
      <button type="button" class="small-btn" aria-label={m.devices_rename({ device: name })} title={m.devices_rename({ device: name })} onclick={() => edit(id, name)}>
        <Icon name="pencil" size={16} />
      </button>
      {#if forgettable}
        <button type="button" class="small-btn" aria-label={m.devices_forget({ device: name })} title={m.devices_forget({ device: name })} onclick={() => devices.forget(id)}>
          <Icon name="trash" size={16} />
        </button>
      {/if}
    {/if}
  </div>
{/snippet}

<section aria-label={m.devices_this()}>
  <h3>{m.devices_this()}</h3>
  <div class="device">
    {@render nameRow(devices.id, devices.name, devices.kind, "", false)}
    {#if player.current}
      <div class="song">
        <Cover albumId={player.current.album.id} hasCover={player.current.hasCover} rev={player.current.coverRev} size="44px" radius="10px" />
        <span class="label">
          <span class="title">{player.current.title}</span>
          <span class="muted by">{player.current.artist.name}</span>
        </span>
      </div>
    {/if}
  </div>
</section>

<!-- Where this device's sound goes, so right below it. -->
{#if player.bluetooth}
  <BluetoothDevices />
{/if}

<section aria-label={m.devices_others()}>
  <h3>{m.devices_others()}</h3>
  {#if !devices.loaded}
    <p class="muted note">{devices.failed ? m.load_error() : m.devices_loading()}</p>
  {:else if devices.others.length === 0}
    <p class="muted note">{m.devices_empty()}</p>
  {:else}
    <ul>
      {#each devices.others as d (d.id)}
        {@const live = d.online && d.playing}
        {@const track = d.track}
        <li class="device" class:live>
          {@render nameRow(d.id, d.name, d.kind, status(d), !d.online)}
          {#if track}
            <div class="song">
              <Cover albumId={track.album.id} hasCover={track.hasCover} rev={track.coverRev} size="44px" radius="10px" />
              <span class="label">
                <span class="title">{track.title}</span>
                <span class="muted by">{track.artist.name}</span>
              </span>
            </div>
            {#if live}
              {@const pos = positionAt(d, now)}
              <div class="progress">
                <span class="muted num">{duration(pos)}</span>
                <span class="bar" aria-hidden="true"><span style:width={`${track.durationMs ? (pos / track.durationMs) * 100 : 0}%`}></span></span>
                <span class="muted num">{duration(track.durationMs)}</span>
              </div>
            {/if}
          {/if}
          {#if d.online && track}
            <div class="controls">
              <button type="button" class="ctl" aria-label={m.previous()} onclick={() => devices.control(d, "previous")}><Icon name="prev" size={16} /></button>
              <button type="button" class="ctl main" aria-label={d.playing ? m.pause() : m.play()} onclick={() => devices.control(d, d.playing ? "pause" : "play")}>
                <Icon name={d.playing ? "pause" : "play"} size={16} />
              </button>
              <button type="button" class="ctl" aria-label={m.next()} onclick={() => devices.control(d, "next")}><Icon name="next" size={16} /></button>
            </div>
          {/if}
          {#if track || (d.online && player.current)}
            <div class="actions">
              {#if track}
                <button type="button" class="btn btn-primary" disabled={devices.busy} onclick={() => devices.continueHere(d)}>{m.devices_continue()}</button>
              {/if}
              {#if d.online && player.current}
                <button type="button" class="btn soft" onclick={() => devices.sendTo(d)}>{m.devices_send()}</button>
              {/if}
            </div>
          {/if}
        </li>
      {/each}
    </ul>
  {/if}
</section>

<style>
  section {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  h3 {
    font-size: 13px;
    font-weight: 600;
    color: var(--fj-muted);
    letter-spacing: 0;
    padding-left: 4px;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  /* Flat tints, no outlines; the playing device takes the theme's tint. */
  .device {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding: 8px 8px 8px 14px;
    border-radius: 16px;
    background: color-mix(in srgb, var(--fj-text) 5%, transparent);
  }
  .device.live {
    background: var(--fj-tint);
  }
  .device.live .muted {
    color: color-mix(in srgb, var(--fj-text) 75%, transparent);
  }
  .who,
  .song,
  form {
    display: flex;
    align-items: center;
    gap: 12px;
    min-width: 0;
  }
  .who {
    min-height: 44px;
  }
  form {
    flex: 1;
    gap: 2px;
  }
  form input {
    flex: 1;
    min-width: 0;
  }
  .kind {
    display: flex;
    flex-shrink: 0;
  }
  .label {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .label > * {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .state,
  .by {
    font-size: 13px;
  }
  .title {
    font-weight: 600;
  }
  .small-btn,
  .ctl {
    width: 44px;
    height: 44px;
    flex-shrink: 0;
    border: 0;
    border-radius: 22px;
    background: transparent;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 0;
  }
  .small-btn + .small-btn {
    margin-left: -12px;
  }
  .small-btn:hover,
  .ctl:hover {
    background: color-mix(in srgb, var(--fj-text) 8%, transparent);
  }
  .progress {
    display: flex;
    align-items: center;
    gap: 8px;
    padding-right: 6px;
    font-size: 12px;
  }
  .bar {
    flex: 1;
    height: 4px;
    border-radius: 2px;
    overflow: hidden;
    background: color-mix(in srgb, var(--fj-text) 14%, transparent);
  }
  .bar span {
    display: block;
    height: 100%;
    background: var(--fj-text);
  }
  .controls {
    display: flex;
    justify-content: center;
    gap: 12px;
  }
  .ctl.main,
  .ctl.main:hover {
    background: var(--fj-text);
    color: var(--fj-bg);
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    padding: 0 6px 6px 0;
  }
  .actions .btn {
    flex: 1 1 auto;
    padding: 0 16px;
  }
  .soft {
    background: color-mix(in srgb, var(--fj-text) 10%, transparent);
  }
  .note {
    margin: 0;
    padding: 0 4px;
  }
</style>
