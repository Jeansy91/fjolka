<script lang="ts">
  // "⋯" menu for one or more songs: play next, add to the queue or to a playlist.
  import { m } from "../lib/paraglide/messages.js";
  import { api, type Playlist, type Track } from "../lib/api";
  import { player } from "../lib/player.svelte";
  import { toast } from "../lib/toast.svelte";
  import Icon from "./Icon.svelte";
  import PlaylistNameDialog from "./PlaylistNameDialog.svelte";

  // `onremove` adds "Remove from playlist" (set by the playlist page).
  let { tracks, label, onremove }: { tracks: Track[]; label: string; onremove?: () => void } = $props();
  let open = $state(false);
  let root: HTMLDivElement;

  // The playlist picker replaces the menu; the list is fetched when it opens.
  let picking = $state(false);
  let lists = $state<Playlist[] | null>(null);
  let creating = $state(false);

  $effect(() => {
    if (!open) picking = false;
  });

  // Switching views replaces the focused button; that must not close the menu.
  let switching = false;
  function swap(to: boolean) {
    switching = true;
    picking = to;
    requestAnimationFrame(() => {
      root.querySelector<HTMLElement>('[role="menuitem"]')?.focus();
      switching = false;
    });
  }

  function pick() {
    swap(true);
    lists = null;
    api
      .playlists()
      .then((l) => (lists = l))
      .catch(() => {
        lists = [];
        toast.show(m.playlists_failed());
      });
  }

  async function addTo(p: Playlist) {
    open = false;
    try {
      await api.addToPlaylist(p.id, tracks.map((t) => t.id));
      toast.show(
        tracks.length === 1
          ? m.playlist_added_one({ name: p.name, title: tracks[0].title })
          : m.playlist_added_many({ name: p.name, count: String(tracks.length) }),
      );
    } catch {
      toast.show(m.playlist_failed());
    }
  }

  function created(p: Playlist) {
    creating = false;
    toast.show(m.playlist_created({ name: p.name }));
  }

  function remove() {
    open = false;
    onremove?.();
  }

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
    if (!switching && !root.contains(e.relatedTarget as Node | null)) open = false;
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
      {#if picking}
        <button role="menuitem" type="button" class="back" onclick={() => swap(false)}>
          <Icon name="chevron" size={16} />{m.add_to_playlist()}
        </button>
        <div class="lists">
          {#if lists === null}
            <span class="muted note">{m.add_to_playlist_loading()}</span>
          {:else}
            {#each lists as p (p.id)}
              <button role="menuitem" type="button" onclick={() => addTo(p)}><span class="name">{p.name}</span></button>
            {:else}
              <span class="muted note">{m.add_to_playlist_none()}</span>
            {/each}
          {/if}
        </div>
        <button
          role="menuitem"
          type="button"
          class="new"
          onclick={() => {
            open = false;
            creating = true;
          }}><Icon name="plus" />{m.add_to_playlist_new()}</button
        >
      {:else}
        <button role="menuitem" type="button" onclick={() => act(true)}><Icon name="playnext" />{m.play_next()}</button>
        <button role="menuitem" type="button" onclick={() => act(false)}><Icon name="queue" />{m.add_to_queue()}</button>
        <button role="menuitem" type="button" onclick={pick}><Icon name="plus" />{m.add_to_playlist()}</button>
        {#if tracks.length === 1}
          <button role="menuitem" type="button" onclick={startRadio}><Icon name="radio" />{m.radio_song_start()}</button>
        {/if}
        {#if onremove}
          <button role="menuitem" type="button" onclick={remove}><Icon name="close" />{m.playlist_remove()}</button>
        {/if}
      {/if}
    </div>
  {/if}
</div>

{#if creating}
  <PlaylistNameDialog trackIds={tracks.map((t) => t.id)} onclose={() => (creating = false)} ondone={created} />
{/if}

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
  .back :global(svg) {
    transform: rotate(90deg);
  }
  .lists {
    display: flex;
    flex-direction: column;
    max-height: 244px;
    overflow-y: auto;
  }
  .lists .name {
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .note {
    padding: 10px 12px;
    font-size: 14px;
  }
  .new {
    border-top: 1px solid var(--fj-line);
    border-radius: 0 0 12px 12px;
  }
  .menu button:hover,
  .menu button:focus-visible {
    background: var(--fj-tint);
  }
</style>
