<script lang="ts">
  // Picks the playlist songs are added to, or starts a new one with them.
  import { onMount } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, type Playlist, type Track } from "../../lib/api";
  import { toast } from "../../lib/toast.svelte";
  import Icon from "../ui/Icon.svelte";
  import MixCover from "../discover/MixCover.svelte";
  import Modal from "../ui/Modal.svelte";

  let {
    tracks,
    label,
    onclose,
    onnew,
  }: {
    tracks: Track[];
    /** Song title or album label. */
    label: string;
    onclose: () => void;
    onnew: () => void;
  } = $props();

  // Own playlists only: nobody else can add songs to them.
  let lists = $state<Playlist[] | null>(null);
  let failed = $state(false);
  let filter = $state("");
  const shown = $derived(lists?.filter((p) => p.name.toLocaleLowerCase().includes(filter.trim().toLocaleLowerCase())) ?? []);

  function load() {
    failed = false;
    lists = null;
    api
      .playlists()
      .then((l) => (lists = l))
      .catch(() => (failed = true));
  }
  onMount(load);

  async function addTo(p: Playlist) {
    const songs = tracks;
    onclose();
    try {
      await api.addToPlaylist(p.id, songs.map((t) => t.id));
      toast.show(
        songs.length === 1
          ? m.playlist_added_one({ name: p.name, title: songs[0].title })
          : m.playlist_added_many({ name: p.name, count: String(songs.length) }),
      );
    } catch {
      toast.show(m.playlist_failed());
    }
  }
</script>

<Modal title={m.add_to_playlist()} subtitle={label} width={480} {onclose}>
  {#if lists && lists.length > 8}
    <input type="text" bind:value={filter} autocomplete="off" aria-label={m.add_to_playlist_filter()} placeholder={m.add_to_playlist_filter()} />
  {/if}
  <ul>
    <li>
      <button type="button" class="row" onclick={onnew}>
        <span class="plus"><Icon name="plus" size={22} /></span>
        <span class="name">{m.add_to_playlist_new()}</span>
      </button>
    </li>
    {#each shown as p (p.id)}
      <li>
        <button type="button" class="row" onclick={() => addTo(p)}>
          <MixCover mix={p} size="48px" radius="12px" />
          <span class="t">
            <span class="name">{p.name}</span>
            <span class="muted count num">{m.track_count({ count: String(p.songCount) })}</span>
          </span>
        </button>
      </li>
    {/each}
  </ul>
  {#if failed}
    <div class="state" role="alert">
      <span class="muted">{m.playlists_failed()}</span>
      <button type="button" class="btn btn-secondary" onclick={load}>{m.retry()}</button>
    </div>
  {:else if lists === null}
    <p class="state muted" role="status">{m.add_to_playlist_loading()}</p>
  {:else if !lists.length}
    <p class="state muted">{m.add_to_playlist_none()}</p>
  {:else if !shown.length}
    <p class="state muted" role="status">{m.add_to_playlist_no_match()}</p>
  {/if}
</Modal>

<style>
  input,
  ul,
  .state {
    flex-shrink: 0;
  }
  ul {
    list-style: none;
    margin: 0 -8px;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .row {
    width: 100%;
    min-height: 64px;
    display: flex;
    align-items: center;
    gap: 14px;
    padding: 8px;
    border: 0;
    border-radius: 16px;
    background: transparent;
    text-align: left;
  }
  .row:hover,
  .row:focus-visible {
    background: var(--fj-tint);
  }
  .plus {
    flex-shrink: 0;
    width: 48px;
    height: 48px;
    border-radius: 12px;
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--fj-tint);
  }
  .row:hover .plus,
  .row:focus-visible .plus {
    background: var(--fj-surface);
  }
  .t {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .name {
    font-size: 16px;
    font-weight: 600;
    overflow: hidden;
    overflow-wrap: anywhere;
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
  }
  .count {
    font-size: 13px;
  }
  .state {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 12px;
    margin: 0;
    padding: 12px 0;
    text-align: center;
  }
</style>
