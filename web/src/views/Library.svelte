<script lang="ts">
  import { untrack } from "svelte";
  import { m } from "../lib/paraglide/messages.js";
  import { api, type Album, type Artist, type HistoryItem, type Stats, type Track } from "../lib/api";
  import { number } from "../lib/format";
  import { player } from "../lib/player.svelte";
  import { prefs } from "../lib/prefs.svelte";
  import type { LibraryTab } from "../lib/router.svelte";
  import AlbumCard from "../components/AlbumCard.svelte";
  import Cover from "../components/Cover.svelte";
  import Icon from "../components/Icon.svelte";
  import LoadMore from "../components/LoadMore.svelte";
  import TrackRow from "../components/TrackRow.svelte";
  import VirtualList from "../components/VirtualList.svelte";

  let { tab, sort }: { tab: LibraryTab; sort: "title" | "recent" } = $props();

  let albums = $state<Album[]>([]);
  let artists = $state<Artist[]>([]);
  let liked = $state<Track[]>([]);
  let history = $state<HistoryItem[]>([]);
  let next = $state<string | undefined>(undefined);
  let loading = $state(false);
  let done = $state(false);
  let failed = $state(false);
  let stats = $state<Stats | null>(null);
  // Incremented on every reset so late responses for an old list are dropped.
  let generation = 0;

  $effect(() => {
    api.stats().then((s) => (stats = s)).catch(() => {});
  });

  $effect(() => {
    tab;
    sort;
    generation++;
    albums = [];
    artists = [];
    liked = [];
    history = [];
    next = undefined;
    done = false;
    failed = false;
    loading = false;
    untrack(loadMore);
  });

  async function loadMore() {
    if (loading || done) return;
    loading = true;
    const gen = generation;
    try {
      let page: { next?: string };
      if (tab === "albums") {
        const p = await api.albums(sort, next);
        if (gen === generation) albums.push(...p.items);
        page = p;
      } else if (tab === "artists") {
        const p = await api.artists(next);
        if (gen === generation) artists.push(...p.items);
        page = p;
      } else if (tab === "liked") {
        const p = await api.likes(next);
        if (gen === generation) liked.push(...p.items);
        page = p;
      } else {
        const p = await api.history(next);
        if (gen === generation) history.push(...p.items);
        page = p;
      }
      if (gen !== generation) return;
      next = page.next;
      done = !next;
    } catch {
      if (gen === generation) failed = true;
    } finally {
      if (gen === generation) loading = false;
    }
  }

  const tabs = $derived([
    { id: "albums", href: "/library", label: m.library_albums() },
    { id: "artists", href: "/library/artists", label: m.library_artists() },
    { id: "liked", href: "/library/liked", label: m.liked_songs() },
    { id: "history", href: "/library/history", label: m.history() },
  ]);

  const timeFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "short", timeStyle: "short" }));
</script>

<div class="page">
  <div class="head">
    <h1 class="page-title">{m.nav_library()}</h1>
    {#if stats}
      <p class="muted stats num">
        {m.library_stats({
          artists: number(stats.artists, prefs.locale),
          albums: number(stats.albums, prefs.locale),
          tracks: number(stats.tracks, prefs.locale),
        })}
      </p>
    {/if}
  </div>

  <div class="bar">
    <nav class="tabs" aria-label={m.nav_library()}>
      {#each tabs as t (t.id)}
        <a href={t.href} class:active={tab === t.id} aria-current={tab === t.id ? "page" : undefined}>{t.label}</a>
      {/each}
    </nav>
    {#if tab === "albums"}
      <div class="sort">
        <a href="/library" class:on={sort === "title"} aria-current={sort === "title" ? "true" : undefined}>{m.sort_title()}</a>
        <a href="/library?sort=recent" class:on={sort === "recent"} aria-current={sort === "recent" ? "true" : undefined}>{m.sort_recent()}</a>
      </div>
    {:else if tab === "liked" && liked.length}
      <button type="button" class="btn btn-primary play-all" onclick={() => player.playTracks(liked, 0, "liked")}>
        <Icon name="play" size={16} />{m.play_all()}
      </button>
    {/if}
  </div>

  {#if tab === "albums"}
    <VirtualList items={albums} key={(a) => a.id} class="album-grid">
      {#snippet item(album)}
        <AlbumCard {album} />
      {/snippet}
    </VirtualList>
  {:else if tab === "artists"}
    <VirtualList items={artists} key={(a) => a.id} class="album-grid">
      {#snippet item(artist)}
        <a class="artist" href={`/artists/${artist.id}`}>
          <Cover albumId={artist.coverAlbumId ?? artist.id} hasCover={artist.coverAlbumId !== null} rev={artist.coverRev} radius="50%" />
          <span class="name">{artist.name}</span>
          <span class="muted small">{m.album_count({ count: String(artist.albumCount) })}</span>
        </a>
      {/snippet}
    </VirtualList>
  {:else if tab === "liked"}
    {#if done && !liked.length}
      <p class="muted empty">{m.liked_empty()}</p>
    {:else}
      <VirtualList items={liked} key={(t) => t.id} tag="ol" frame="card" class="library-list">
        {#snippet item(t, i)}
          <TrackRow track={t} onplay={() => player.playTracks(liked, i, "liked")} />
        {/snippet}
      </VirtualList>
    {/if}
  {:else}
    {#if done && !history.length}
      <p class="muted empty">{m.history_empty()}</p>
    {:else}
      <VirtualList items={history} key={(_, i) => i} tag="ol" frame="card" class="library-list">
        {#snippet item(h)}
          <TrackRow
            track={h.track}
            meta={timeFmt.format(new Date(h.startedAt))}
            onplay={() => player.playTracks([h.track], 0, "history")}
          />
        {/snippet}
      </VirtualList>
    {/if}
  {/if}

  {#if failed}
    <p class="muted">
      {m.load_error()}
      <button
        type="button"
        class="btn btn-secondary"
        onclick={() => {
          failed = false;
          loadMore();
        }}>{m.retry()}</button
      >
    </p>
  {:else if !done}
    <LoadMore onvisible={loadMore} />
  {/if}
</div>

<style>
  .head {
    margin-bottom: 20px;
  }
  .stats {
    margin: 6px 0 0;
  }
  .bar {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 16px;
    border-bottom: 1px solid var(--fj-line);
    margin-bottom: 24px;
    flex-wrap: wrap;
  }
  .tabs {
    display: flex;
    gap: 28px;
    overflow-x: auto;
    scrollbar-width: none;
  }
  .tabs a {
    height: 48px;
    display: flex;
    align-items: center;
    font-size: 16px;
    white-space: nowrap;
    color: var(--fj-muted);
    border-bottom: 3px solid transparent;
    margin-bottom: -1px;
  }
  .tabs a.active {
    color: var(--fj-text);
    font-weight: 600;
    border-bottom-color: var(--fj-text);
  }
  .sort {
    display: flex;
    gap: 4px;
    padding-bottom: 6px;
  }
  .sort a {
    height: 36px;
    padding: 0 14px;
    border-radius: 18px;
    display: flex;
    align-items: center;
    font-size: 14px;
    color: var(--fj-muted);
  }
  .sort a.on {
    background: var(--fj-tint);
    color: var(--fj-text);
    font-weight: 600;
  }
  .play-all {
    margin-bottom: 8px;
  }
  .artist {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }
  .name {
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .small {
    font-size: 14px;
    margin-top: -6px;
  }
  .artist:hover .name {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  :global(.library-list) {
    list-style: none;
    margin: 0;
    padding: 8px;
  }
  .empty {
    font-size: 16px;
  }
  @media (max-width: 720px) {
    .tabs {
      gap: 20px;
    }
  }
</style>
