<script lang="ts">
  // Asks before songs that are already in a playlist, maybe from another album, are added again.
  import { m } from "../../lib/paraglide/messages.js";
  import type { PlaylistDuplicate, Track } from "../../lib/api";
  import { PagedItems } from "../../lib/paged.svelte";
  import Cover from "../library/Cover.svelte";
  import Modal from "../ui/Modal.svelte";
  import MoreRows from "../ui/MoreRows.svelte";

  let {
    name,
    tracks,
    duplicates,
    onclose,
    onadd,
  }: {
    /** Of the playlist. */
    name: string;
    /** The songs that were to be added. */
    tracks: Track[];
    duplicates: PlaylistDuplicate[];
    onclose: () => void;
    onadd: (tracks: Track[]) => Promise<void>;
  } = $props();

  let modal: Modal;
  let busy = $state(false);

  const ids = $derived(new Set(duplicates.map((d) => d.trackId)));
  const fresh = $derived(tracks.filter((t) => !ids.has(t.id)));
  const rows = $derived(
    duplicates.flatMap(({ trackId, existing }) => {
      const track = tracks.find((t) => t.id === trackId);
      return track ? [{ track, existing, otherAlbum: existing.album.id !== track.album.id }] : [];
    }),
  );
  const single = $derived(tracks.length === 1 ? rows[0] : undefined);

  // A long list comes in pages like the other long lists, although all of it is here already.
  const list = new PagedItems(async (limit, cursor) => {
    const from = Number(cursor ?? 0);
    const to = from + limit;
    return { items: rows.slice(from, to), total: rows.length, next: to < rows.length ? String(to) : undefined };
  });
  list.reset();

  async function add(songs: Track[]) {
    if (busy) return;
    busy = true;
    try {
      await onadd(songs);
    } finally {
      busy = false;
    }
  }
</script>

{#snippet song(track: Track, label?: string, note?: string)}
  <li>
    <Cover albumId={track.album.id} hasCover={track.hasCover} rev={track.coverRev} size="48px" radius="12px" />
    <span class="t">
      {#if label}<span class="muted label">{label}</span>{/if}
      <span class="title">{track.title}</span>
      <span class="muted line">{track.artist.name}{single ? ` · ${track.album.name}` : ""}</span>
      {#if note}<span class="muted line">{note}</span>{/if}
    </span>
  </li>
{/snippet}

<Modal bind:this={modal} title={m.playlist_dup_title()} width={480} {onclose}>
  {#if single}
    <p>
      {single.otherAlbum
        ? m.playlist_dup_other_album({ title: single.track.title, name, album: single.existing.album.name })
        : m.playlist_dup_same({ title: single.track.title, name })}
    </p>
    <ul>
      {#if single.otherAlbum}
        {@render song(single.existing, m.playlist_dup_existing())}
        {@render song(single.track, m.playlist_dup_new())}
      {:else}
        {@render song(single.track)}
      {/if}
    </ul>
  {:else}
    {@const count = tracks.length - fresh.length}
    <p>
      {count === 1
        ? m.playlist_dup_some_one({ total: String(tracks.length), name })
        : m.playlist_dup_some_many({ count: String(count), total: String(tracks.length), name })}
    </p>
    <ul>
      {#each list.items ?? [] as row, i (i)}
        {@render song(row.track, undefined, row.otherAlbum ? m.playlist_dup_from_album({ album: row.existing.album.name }) : undefined)}
      {/each}
    </ul>
    <MoreRows {list} />
  {/if}
  {#snippet footer()}
    {#if single || !fresh.length}
      <button type="button" class="btn btn-secondary" disabled={busy} onclick={() => modal.close()}>{m.playlist_dup_skip()}</button>
      <button type="button" class="btn btn-primary" disabled={busy} onclick={() => add(tracks)}>{m.playlist_dup_add_anyway()}</button>
    {:else}
      <button type="button" class="btn btn-secondary" disabled={busy} onclick={() => add(tracks)}>{m.playlist_dup_add_all()}</button>
      <button type="button" class="btn btn-primary" disabled={busy} onclick={() => add(fresh)}>
        {m.playlist_dup_add_new({ count: String(fresh.length) })}
      </button>
    {/if}
  {/snippet}
</Modal>

<style>
  p {
    margin: 0;
    overflow-wrap: anywhere;
  }
  ul {
    flex-shrink: 0;
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  li {
    display: flex;
    align-items: center;
    gap: 14px;
    padding: 8px;
    border-radius: 16px;
    background: var(--fj-tint);
  }
  .t {
    display: flex;
    flex-direction: column;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .label {
    font-size: 12px;
    font-weight: 600;
  }
  .title {
    font-weight: 600;
  }
  .line {
    font-size: 13px;
  }
  /* The two buttons don't fit side by side on phones. */
  @media (max-width: 480px) {
    .btn {
      flex: 1 1 100%;
    }
  }
</style>
