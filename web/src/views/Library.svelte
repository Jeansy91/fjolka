<script lang="ts">
  import { untrack } from "svelte";
  import { m } from "../lib/paraglide/messages.js";
  import { api, type Album, type Artist, type HistoryItem, type Stats, type Track } from "../lib/api";
  import { downloads } from "../lib/downloads.svelte";
  import { findNativeApp } from "../lib/player/nativeBridge";
  import DownloadButton from "../components/library/DownloadButton.svelte";
  import DownloadsView from "./DownloadsView.svelte";
  import { number } from "../lib/format";
  import { player } from "../lib/player.svelte";
  import { prefs } from "../lib/prefs.svelte";
  import type { LibraryTab } from "../lib/router.svelte";
  import AlbumCard from "../components/library/AlbumCard.svelte";
  import ArtistAvatar from "../components/library/ArtistAvatar.svelte";
  import Icon from "../components/ui/Icon.svelte";
  import LoadMore from "../components/ui/LoadMore.svelte";
  import TrackRow from "../components/library/TrackRow.svelte";
  import VirtualList from "../components/ui/VirtualList.svelte";

  let { tab: asked, sort }: { tab: LibraryTab; sort: "title" | "recent" } = $props();
  // A browser has no downloads; the app says in a moment that it has.
  const tab = $derived(asked === "downloads" && !findNativeApp() ? "albums" : asked);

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
    if (loading || done || tab === "downloads") return;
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
    ...(downloads.available ? [{ id: "downloads", href: "/library/downloads", label: m.off_tab() }] : []),
  ]);

  // On phones the tabs scroll sideways: keep the active one in sight.
  let tabRow = $state<HTMLElement>();
  $effect(() => {
    tab;
    tabs.length;
    const el = tabRow?.querySelector<HTMLElement>("a.active");
    if (tabRow && el) tabRow.scrollLeft = el.offsetLeft - tabRow.offsetLeft - (tabRow.clientWidth - el.offsetWidth) / 2;
  });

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
    <nav class="tabs" bind:this={tabRow} aria-label={m.nav_library()}>
      {#each tabs as t (t.id)}
        <a href={t.href} class:active={tab === t.id} aria-current={tab === t.id ? "page" : undefined}>{t.label}</a>
      {/each}
    </nav>
    {#if tab === "albums"}
      <div class="sort">
        <a href="/library" class:on={sort === "title"} aria-current={sort === "title" ? "true" : undefined}>{m.sort_title()}</a>
        <a href="/library?sort=recent" class:on={sort === "recent"} aria-current={sort === "recent" ? "true" : undefined}>{m.sort_recent()}</a>
      </div>
    {:else if tab === "liked"}
      <div class="liked-actions">
        {#if liked.length}
          <button type="button" class="btn btn-primary" onclick={() => player.playTracks(liked, 0, "liked")}>
            <Icon name="play" size={16} />{m.play_all()}
          </button>
        {/if}
        <DownloadButton kind="liked" id={0} name={m.liked_songs()} disabled={!liked.length} />
      </div>
    {/if}
  </div>

  {#if tab === "downloads"}
    {#if downloads.available}<DownloadsView />{/if}
  {:else if tab === "albums"}
    <VirtualList items={albums} key={(a) => a.id} class="album-grid">
      {#snippet item(album)}
        <AlbumCard {album} />
      {/snippet}
    </VirtualList>
  {:else if tab === "artists"}
    <VirtualList items={artists} key={(a) => a.id} class="album-grid">
      {#snippet item(artist)}
        <a class="artist" href={`/artists/${artist.id}`}>
          <ArtistAvatar {artist} />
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

  {#if tab === "downloads"}
    <!-- Nothing is paged here. -->
  {:else if failed}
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
  .liked-actions {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 1px 1px 8px;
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
