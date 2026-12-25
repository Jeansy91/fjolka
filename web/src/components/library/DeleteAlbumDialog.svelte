<script lang="ts">
  // Admin: delete an album. Its files go to the trash, so it can be restored.
  import { onMount, tick } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, ApiError, type AlbumDeletionPreview } from "../../lib/api";
  import { deleteProblem, libraryChanged, restoreProblem } from "../../lib/albumDeletion";
  import { fileSize, number } from "../../lib/format";
  import { player } from "../../lib/player.svelte";
  import { prefs } from "../../lib/prefs.svelte";
  import { requests } from "../../lib/requests.svelte";
  import { router } from "../../lib/router.svelte";
  import { toast } from "../../lib/toast.svelte";
  import Icon from "../ui/Icon.svelte";
  import Modal from "../ui/Modal.svelte";

  let {
    album,
    onclose,
  }: {
    album: { id: number; title: string; artist: { id: number; name: string } };
    onclose: () => void;
  } = $props();

  let modal: Modal;
  let cancel = $state<HTMLButtonElement>();
  let preview = $state<AlbumDeletionPreview | null>(null);
  let previewFailed = $state(false);
  let deleting = $state(false);
  let gone = $state(false);
  let error = $state("");

  const n = (v: number) => number(v, prefs.locale);

  onMount(() => {
    const ctrl = new AbortController();
    api
      .albumDeletion(album.id, ctrl.signal)
      .then((p) => (preview = p))
      .catch((e) => {
        if (ctrl.signal.aborted) return;
        if (e instanceof ApiError && e.status === 404) isGone(e);
        else previewFailed = true;
      });
    tick().then(() => cancel?.focus());
    return () => ctrl.abort();
  });

  function isGone(e: unknown) {
    gone = true;
    error = deleteProblem(e);
  }

  // The page of the album leads nowhere now; Back must not return to it.
  function leave(id: number, path: string) {
    if (router.route.name !== "album" || router.route.id !== id) return;
    router.go(path, true);
    scrollTo({ top: 0 });
  }

  function forget(id: number) {
    player.dropAlbum(id);
    libraryChanged();
  }

  async function remove() {
    deleting = true;
    error = "";
    // The dialog may be gone when the answer is there (Back), these must not be.
    const { id, title, artist } = album;
    try {
      const done = await api.deleteAlbum(id);
      forget(id);
      toast.show(m.album_delete_done({ title }), { label: m.undo(), run: () => void undo(done.id) });
      deleting = false;
      onclose();
      leave(id, done.artistGone ? "/library" : `/artists/${artist.id}`);
    } catch (e) {
      deleting = false;
      if (e instanceof ApiError && e.status === 404) isGone(e);
      else error = deleteProblem(e);
      // The buttons were disabled, so the focus was lost.
      await tick();
      cancel?.focus();
    }
  }

  async function undo(removal: number) {
    toast.show(m.album_restoring());
    try {
      const { albumId } = await api.cleanupRestoreAlbum(removal);
      libraryChanged();
      router.go(`/albums/${albumId}`);
    } catch (e) {
      toast.show(restoreProblem(e).text);
    }
  }

  function closed() {
    // Read before closing: the prop goes with the dialog.
    const { id } = album;
    onclose();
    if (!gone) return;
    forget(id);
    leave(id, "/library");
  }
</script>

<Modal bind:this={modal} title={m.album_delete_title()} subtitle={`${album.title} · ${album.artist.name}`} width={440} locked={deleting} onclose={closed}>
  {#if !gone}
    <div class="preview" role="status">
      {#if preview}
        <p class="num">
          <strong>{preview.tracks === 1 ? m.cl_singles_songs_one() : m.cl_singles_songs({ n: n(preview.tracks) })} · {fileSize(preview.bytes, prefs.locale)}</strong>
        </p>
        {#if preview.playlists > 0}
          <p>{preview.playlists === 1 ? m.album_delete_playlists_one() : m.album_delete_playlists({ n: n(preview.playlists) })}</p>
        {/if}
        {#if preview.likes > 0}
          <p>{preview.likes === 1 ? m.album_delete_likes_one() : m.album_delete_likes({ n: n(preview.likes) })}</p>
        {/if}
      {:else if previewFailed}
        <p class="muted">{m.album_delete_preview_failed()}</p>
      {:else}
        <p class="muted">{m.album_delete_preview_loading()}</p>
      {/if}
    </div>
    <p>{m.album_delete_trash()}</p>
    <!-- Without downloads nothing could load it again. -->
    {#if requests.usable}<p class="muted">{m.album_delete_again()}</p>{/if}
  {/if}
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#snippet footer()}
    <button bind:this={cancel} type="button" class="btn btn-secondary" disabled={deleting} onclick={() => modal.close()}>{gone ? m.cover_close() : m.cancel()}</button>
    {#if !gone}
      <button type="button" class="btn btn-primary" disabled={deleting} onclick={remove}>
        <Icon name="trash" size={16} />
        {deleting ? m.album_deleting() : m.album_delete()}
      </button>
    {/if}
  {/snippet}
</Modal>

<style>
  p {
    margin: 0;
    overflow-wrap: anywhere;
  }
  .preview {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .error {
    background: var(--fj-alt-tint);
    border-radius: 14px;
    padding: 12px 16px;
    font-size: 14px;
  }
</style>
