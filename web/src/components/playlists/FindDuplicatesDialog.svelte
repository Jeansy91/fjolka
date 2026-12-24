<script lang="ts">
  // The songs a playlist has more than once, also from other albums; the ticked entries get removed.
  import { onMount } from "svelte";
  import { SvelteSet } from "svelte/reactivity";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, ApiError, type DuplicateGroup, type Playlist, type PlaylistEntry, type Track } from "../../lib/api";
  import { duration } from "../../lib/format";
  import { PagedItems } from "../../lib/paged.svelte";
  import { initialSelection, removesSong, selectedEntries } from "../../lib/playlistDuplicates";
  import { toast } from "../../lib/toast.svelte";
  import Cover from "../library/Cover.svelte";
  import Modal from "../ui/Modal.svelte";
  import MoreRows from "../ui/MoreRows.svelte";

  let {
    playlistId,
    name,
    onclose,
    onremoved,
    onchanged,
  }: {
    playlistId: number;
    name: string;
    onclose: () => void;
    onremoved: (playlist: Playlist, entries: PlaylistEntry[]) => void;
    /** The list changed meanwhile, nothing was removed. */
    onchanged: () => void;
  } = $props();

  let modal: Modal;
  let busy = $state(false);
  let failed = $state(false);
  /** Null while loading. */
  let groups = $state.raw<DuplicateGroup[] | null>(null);
  // Positions, also of groups that are not shown yet.
  const selected = new SvelteSet<number>();
  const count = $derived(groups ? selectedEntries(groups, selected).length : 0);
  let ctrl: AbortController | undefined;

  // A long list comes in pages like the other long lists, although all of it is here already.
  const list = new PagedItems(async (limit, cursor) => {
    const all = groups ?? [];
    const from = Number(cursor ?? 0);
    const to = from + limit;
    return { items: all.slice(from, to), total: all.length, next: to < all.length ? String(to) : undefined };
  });

  async function load() {
    ctrl?.abort();
    const mine = (ctrl = new AbortController());
    groups = null;
    failed = false;
    try {
      const found = await api.playlistDuplicates(playlistId, mine.signal);
      if (mine.signal.aborted) return;
      selected.clear();
      for (const p of initialSelection(found)) selected.add(p);
      groups = found;
      list.reset();
    } catch {
      if (!mine.signal.aborted) failed = true;
    }
  }

  onMount(() => {
    load();
    return () => ctrl?.abort();
  });

  function toggle(position: number) {
    if (selected.has(position)) selected.delete(position);
    else selected.add(position);
  }

  async function remove() {
    if (busy || !groups) return;
    const entries = selectedEntries(groups, selected);
    if (!entries.length) return;
    busy = true;
    try {
      const playlist = await api.removeEntries(playlistId, entries);
      onremoved(playlist, entries);
      toast.show(
        entries.length === 1 ? m.playlist_find_dup_removed_one() : m.playlist_find_dup_removed_many({ count: String(entries.length) }),
      );
      modal.close();
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        toast.show(m.playlist_changed());
        onchanged();
        await load();
      } else toast.show(m.playlist_failed());
    } finally {
      busy = false;
    }
  }

  function details(position: number, t: Track): string {
    return [
      m.playlist_find_dup_place({ place: String(position + 1) }),
      duration(t.durationMs),
      t.format.toUpperCase(),
      t.bitrate ? `${t.bitrate} kbit/s` : "",
    ]
      .filter(Boolean)
      .join(" · ");
  }
</script>

<Modal bind:this={modal} title={m.playlist_find_dup_title()} width={480} {onclose}>
  {#if failed}
    <p class="muted">{m.playlist_find_dup_failed()}</p>
    <button type="button" class="btn btn-secondary retry" onclick={load}>{m.retry()}</button>
  {:else if !groups}
    <p class="muted" role="status">{m.playlist_find_dup_loading()}</p>
  {:else if !groups.length}
    <div>
      <h3>{m.playlist_find_dup_none_title()}</h3>
      <p class="muted">{m.playlist_find_dup_none_body()}</p>
    </div>
  {:else}
    <p>
      {groups.length === 1
        ? m.playlist_find_dup_intro_one({ name })
        : m.playlist_find_dup_intro_many({ count: String(groups.length), name })}
    </p>
    {#each list.items ?? [] as group (group.entries[0].position)}
      <section>
        <h3 class="muted">{m.playlist_find_dup_group({ count: String(group.entries.length) })}</h3>
        <ul>
          {#each group.entries as { position, track } (position)}
            {@const ticked = selected.has(position)}
            <li>
              <label>
                <input type="checkbox" checked={ticked} disabled={busy} onchange={() => toggle(position)} />
                <span class="visually-hidden">{m.playlist_find_dup_tick()}</span>
                <Cover albumId={track.album.id} hasCover={track.hasCover} rev={track.coverRev} size="48px" radius="12px" />
                <span class="t" class:ticked>
                  <span class="title">{track.title}</span>
                  <span class="line">{track.artist.name} · {track.album.name}</span>
                  <span class="muted line num">{details(position, track)}</span>
                </span>
                <span class="chip">{ticked ? m.playlist_find_dup_goes() : m.playlist_find_dup_stays()}</span>
              </label>
            </li>
          {/each}
        </ul>
        {#if removesSong(group, selected)}
          <p class="note">{m.playlist_find_dup_all()}</p>
        {/if}
      </section>
    {/each}
    <MoreRows {list} />
  {/if}
  {#snippet footer()}
    <button type="button" class="btn btn-secondary" disabled={busy} onclick={() => modal.close()}>{groups && !groups.length ? m.cover_close() : m.cancel()}</button>
    {#if groups?.length}
      <button type="button" class="btn btn-primary" disabled={busy || count === 0} onclick={remove}>
        {m.playlist_find_dup_remove({ count: String(count) })}
      </button>
    {/if}
  {/snippet}
</Modal>

<style>
  p,
  h3 {
    margin: 0;
    overflow-wrap: anywhere;
  }
  h3 {
    font-size: 16px;
  }
  .retry {
    align-self: flex-start;
  }
  section {
    flex-shrink: 0;
    padding: 12px;
    border-radius: 20px;
    background: var(--fj-tint);
  }
  /* 14px between the cards, the modal body's gap is 16px. */
  section + section {
    margin-top: -2px;
  }
  section h3 {
    font-size: 13px;
    font-weight: 600;
  }
  ul {
    list-style: none;
    margin: 10px 0 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  label {
    display: grid;
    grid-template-columns: auto auto minmax(0, 1fr) auto;
    align-items: center;
    column-gap: 12px;
    cursor: pointer;
  }
  input {
    width: 20px;
    height: 20px;
    margin: 0;
    accent-color: var(--fj-text);
  }
  .t {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    overflow-wrap: anywhere;
  }
  .ticked {
    opacity: 0.65;
  }
  /* Faded muted text would be too faint, so it starts from the text colour. */
  .ticked .muted {
    color: var(--fj-text);
  }
  .title {
    font-weight: 600;
  }
  .line {
    font-size: 13px;
  }
  .chip {
    white-space: nowrap;
    padding: 2px 10px;
    border-radius: 12px;
    background: var(--fj-surface);
    font-size: 12px;
    font-weight: 600;
  }
  .note {
    margin-top: 8px;
    font-size: 13px;
    font-weight: 600;
  }
  @media (max-width: 480px) {
    label {
      grid-template-columns: auto auto minmax(0, 1fr);
    }
    .chip {
      grid-column: 3;
      justify-self: start;
      margin-top: 4px;
    }
  }
</style>
