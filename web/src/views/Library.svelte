<script lang="ts">
  import { untrack } from "svelte";
  import { m } from "../lib/paraglide/messages.js";
  import { api, type Album, type Artist, type Stats } from "../lib/api";
  import { number } from "../lib/format";
  import { prefs } from "../lib/prefs.svelte";
  import AlbumCard from "../components/AlbumCard.svelte";
  import Cover from "../components/Cover.svelte";
  import LoadMore from "../components/LoadMore.svelte";

  let { tab, sort }: { tab: "albums" | "artists"; sort: "title" | "recent" } = $props();

  let albums = $state<Album[]>([]);
  let artists = $state<Artist[]>([]);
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
      if (tab === "albums") {
        const page = await api.albums(sort, next);
        if (gen !== generation) return;
        albums.push(...page.items);
        next = page.next;
      } else {
        const page = await api.artists(next);
        if (gen !== generation) return;
        artists.push(...page.items);
        next = page.next;
      }
      done = !next;
    } catch {
      if (gen === generation) failed = true;
    } finally {
      if (gen === generation) loading = false;
    }
  }
</script>

<div class="page">
  <div class="head">
    <div>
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
  </div>

  <div class="bar">
    <nav class="tabs" aria-label={m.nav_library()}>
      <a href="/library" class:active={tab === "albums"} aria-current={tab === "albums" ? "page" : undefined}>{m.library_albums()}</a>
      <a href="/library/artists" class:active={tab === "artists"} aria-current={tab === "artists" ? "page" : undefined}>{m.library_artists()}</a>
    </nav>
    {#if tab === "albums"}
      <div class="sort">
        <a href="/library" class:on={sort === "title"} aria-current={sort === "title" ? "true" : undefined}>{m.sort_title()}</a>
        <a href="/library?sort=recent" class:on={sort === "recent"} aria-current={sort === "recent" ? "true" : undefined}>{m.sort_recent()}</a>
      </div>
    {/if}
  </div>

  {#if tab === "albums"}
    <div class="album-grid">
      {#each albums as album (album.id)}
        <AlbumCard {album} />
      {/each}
    </div>
  {:else}
    <div class="album-grid">
      {#each artists as artist (artist.id)}
        <a class="artist" href={`/artists/${artist.id}`}>
          <Cover albumId={artist.coverAlbumId ?? artist.id} hasCover={artist.coverAlbumId !== null} radius="50%" />
          <span class="name">{artist.name}</span>
          <span class="muted small">{m.album_count({ count: String(artist.albumCount) })}</span>
        </a>
      {/each}
    </div>
  {/if}

  {#if failed}
    <p class="muted">{m.load_error()} <button type="button" class="btn btn-secondary" onclick={() => { failed = false; loadMore(); }}>{m.retry()}</button></p>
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
  }
  .tabs a {
    height: 48px;
    display: flex;
    align-items: center;
    font-size: 16px;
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
</style>
