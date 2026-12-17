<script lang="ts">
  // "⋯" menu for one or more songs: play next or add to the queue.
  // With onchangecover (admins, on an album page) it also offers "Change cover";
  // onremovelogo and onrestorecover add "Remove logo" and "Restore original".
  import { m } from "../lib/paraglide/messages.js";
  import type { Track } from "../lib/api";
  import { player } from "../lib/player.svelte";
  import { toast } from "../lib/toast.svelte";
  import Icon from "./Icon.svelte";

  let {
    tracks,
    label,
    onchangecover,
    onremovelogo,
    onrestorecover,
  }: { tracks: Track[]; label: string; onchangecover?: () => void; onremovelogo?: () => void; onrestorecover?: () => void } = $props();
  let open = $state(false);
  let root: HTMLDivElement;

  function act(next: boolean) {
    open = false;
    if (next) player.playNext(tracks);
    else player.enqueue(tracks);
    const one = tracks.length === 1;
    toast.show(
      one
        ? next
          ? m.queued_next({ title: tracks[0].title })
          : m.queued_end({ title: tracks[0].title })
        : next
          ? m.queued_album_next({ count: String(tracks.length) })
          : m.queued_album_end({ count: String(tracks.length) }),
    );
  }

  async function startRadio() {
    open = false;
    try {
      if (!(await player.startRadio("track", tracks[0].id))) toast.show(m.radio_nothing());
    } catch {
      toast.show(m.radio_failed());
    }
  }

  function onfocusout(e: FocusEvent) {
    if (!root.contains(e.relatedTarget as Node | null)) open = false;
  }
</script>

<!-- svelte-ignore a11y_no_static_element_interactions (focus tracking only) -->
<div class="track-menu" bind:this={root} {onfocusout} onkeydown={(e) => e.key === "Escape" && (open = false)}>
  <button
    type="button"
    class="dots"
    aria-label={m.more_actions({ name: label })}
    aria-haspopup="menu"
    aria-expanded={open}
    onclick={() => (open = !open)}
  >
    <Icon name="dots" />
  </button>
  {#if open}
    <div class="menu card" role="menu">
      <button role="menuitem" type="button" onclick={() => act(true)}><Icon name="playnext" />{m.play_next()}</button>
      <button role="menuitem" type="button" onclick={() => act(false)}><Icon name="queue" />{m.add_to_queue()}</button>
      {#if tracks.length === 1}
        <button role="menuitem" type="button" onclick={startRadio}><Icon name="radio" />{m.radio_song_start()}</button>
      {/if}
      {#if onchangecover}
        <button
          role="menuitem"
          type="button"
          onclick={() => {
            open = false;
            onchangecover();
          }}><Icon name="image" />{m.cover_change()}</button
        >
      {/if}
      {#if onremovelogo}
        <button
          role="menuitem"
          type="button"
          onclick={() => {
            open = false;
            onremovelogo();
          }}><Icon name="wand" />{m.retouch_remove_logo()}</button
        >
      {/if}
      {#if onrestorecover}
        <button
          role="menuitem"
          type="button"
          onclick={() => {
            open = false;
            onrestorecover();
          }}><Icon name="restore" />{m.retouch_restore()}</button
        >
      {/if}
    </div>
  {/if}
</div>

<style>
  .track-menu {
    position: relative;
    flex-shrink: 0;
  }
  .dots {
    width: 44px;
    height: 44px;
    border: 0;
    border-radius: 22px;
    background: transparent;
    color: var(--fj-muted);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .dots:hover,
  .dots[aria-expanded="true"] {
    background: var(--fj-bg);
    color: var(--fj-text);
  }
  .menu {
    position: absolute;
    right: 0;
    top: 46px;
    min-width: 250px;
    padding: 6px;
    display: flex;
    flex-direction: column;
    z-index: 20;
    box-shadow: 0 16px 40px -16px rgb(0 0 0 / 0.35);
  }
  .menu button {
    height: 44px;
    padding: 0 12px;
    border: 0;
    border-radius: 12px;
    background: transparent;
    text-align: left;
    font-size: 15px;
    display: flex;
    align-items: center;
    gap: 12px;
    white-space: nowrap;
  }
  .menu button:hover,
  .menu button:focus-visible {
    background: var(--fj-tint);
  }
</style>
