<script lang="ts">
  // Asks for a playlist name: for a new playlist (optionally with songs to start with) or to rename one.
  import { m } from "../../lib/paraglide/messages.js";
  import { api, type Playlist } from "../../lib/api";
  import { playlistChanges } from "../../lib/playlistChanges.svelte";
  import Modal from "../ui/Modal.svelte";

  let {
    playlist = null,
    trackIds,
    onclose,
    ondone,
  }: {
    /** Set to rename this playlist; otherwise a new one is made. */
    playlist?: Playlist | null;
    /** Songs the new playlist starts with. */
    trackIds?: number[];
    onclose: () => void;
    ondone: (p: Playlist) => void;
  } = $props();

  // svelte-ignore state_referenced_locally
  let name = $state(playlist?.name ?? "");
  let busy = $state(false);
  let error = $state("");

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    const n = name.trim();
    if (!n) return;
    busy = true;
    error = "";
    try {
      const songs = playlist ? undefined : trackIds;
      ondone(playlist ? await api.updatePlaylist(playlist.id, { name: n }) : await api.createPlaylist(n, songs));
      if (songs?.length) playlistChanges.added(songs);
    } catch {
      error = m.playlists_create_failed();
      busy = false;
    }
  }
</script>

<Modal title={playlist ? m.playlist_rename_title() : m.playlists_new()} width={440} {onclose}>
  <form id="playlist-name-form" onsubmit={submit}>
    <label>
      <span>{m.playlists_new_name()}</span>
      <!-- svelte-ignore a11y_autofocus (the dialog asks for exactly this one thing) -->
      <input bind:value={name} required maxlength="200" autocomplete="off" autofocus placeholder={m.playlists_new_placeholder()} />
    </label>
    {#if error}<p class="error" role="alert">{error}</p>{/if}
  </form>
  {#snippet footer()}
    <button type="button" class="btn btn-secondary" onclick={onclose}>{m.cancel()}</button>
    <button type="submit" form="playlist-name-form" class="btn btn-primary" disabled={busy || !name.trim()}>
      {playlist ? m.save() : m.playlists_create()}
    </button>
  {/snippet}
</Modal>

<style>
  form {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  label {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-weight: 600;
    font-size: 14px;
  }
  .error {
    margin: 0;
    color: var(--fj-text);
    font-size: 14px;
  }
</style>
