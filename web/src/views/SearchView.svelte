<script lang="ts">
  import { untrack } from "svelte";
  import { m } from "../lib/paraglide/messages.js";
  import { api, type SearchResult, type Album, type Artist, type Track } from "../lib/api";
  import { duration } from "../lib/format";
  import { downloads } from "../lib/downloads.svelte";
  import { matchesTitle } from "../lib/match";
  import { player } from "../lib/player.svelte";
  import { PagedItems } from "../lib/paged.svelte";
  import { searchPath, type SearchType } from "../lib/router.svelte";
  import AlbumCard from "../components/library/AlbumCard.svelte";
  import ArtistAvatar from "../components/library/ArtistAvatar.svelte";
  import Cover from "../components/library/Cover.svelte";
  import MoreRows from "../components/ui/MoreRows.svelte";
  import SearchBeyond from "../components/requests/SearchBeyond.svelte";
  import SearchPlaylists from "../components/playlists/SearchPlaylists.svelte";
  import SearchPlaylistsOverview from "../components/playlists/SearchPlaylistsOverview.svelte";
  import { fitColumns } from "../lib/tiles";

  let { q, type = "all" }: { q: string; type?: SearchType } = $props();

  // "All" is an overview: a row of artists, a row of albums, a few songs.
  // Enough to fill a row on wide screens; phones scroll through fewer.
  const OVERVIEW = 20;
  const PHONE_TILES = 12;
  const SONGS_SHOWN = 5;
  const ROW_SHOWN = 6;
  let result = $state<SearchResult | null>(null);
  let rowWidth = $state(0);
  let windowWidth = $state(window.innerWidth);
  const cols = $derived(Math.max(6, fitColumns(rowWidth)));
  const shown = $derived(windowWidth <= 720 ? PHONE_TILES : cols);

  // A single kind is paged with "Mehr laden".
  const apiType = { artists: "artists", albums: "albums", songs: "tracks" } as const;
  let paged = $state<PagedItems<Artist | Album | Track> | null>(null);

  // Hits at MusicBrainz that the library doesn't have, shown below the local ones.
  let beyondBusy = $state(false);
  let beyondCount = $state(0);
  // The same for the playlists of the overview, own and at other services.
  let playlistsBusy = $state(true);
  let playlistsCount = $state(0);

  $effect(() => {
    const text = q;
    const kind = type;
    if (kind === "all") {
      paged = null;
      const ctrl = new AbortController();
      result = null;
      api.search(text, OVERVIEW, ctrl.signal).then((r) => (result = r)).catch(() => {});
      return () => ctrl.abort();
    }
    result = null;
    if (kind === "playlists") {
      paged = null;
      return;
    }
    const list = new PagedItems<Artist | Album | Track>(async (limit, cursor) => {
      const offset = Number(cursor) || 0;
      const r = await api.searchPage(text, apiType[kind], limit, offset);
      const items: (Artist | Album | Track)[] = kind === "artists" ? r.artists : kind === "albums" ? r.albums : r.tracks;
      const done = offset + items.length;
      return { items, total: r.total ?? done, next: items.length && done < (r.total ?? 0) ? String(done) : "" };
    });
    paged = list;
    untrack(() => list.reset());
  });

  const chips: { id: SearchType; label: () => string }[] = [
    { id: "all", label: () => m.search_all() },
    { id: "artists", label: () => m.search_artists() },
    { id: "albums", label: () => m.search_albums() },
    { id: "songs", label: () => m.search_tracks() },
    { id: "playlists", label: () => m.playlists_title() },
  ];
  // On phones the row of chips scrolls: keep the active one in sight.
  let chipRow = $state<HTMLElement>();
  $effect(() => {
    type;
    const chip = chipRow?.querySelector<HTMLElement>(".active");
    if (chipRow && chip) chipRow.scrollLeft = chip.offsetLeft - chipRow.offsetLeft - (chipRow.clientWidth - chip.offsetWidth) / 2;
  });
  const kindLabel = (t: SearchType) => (t === "artists" ? m.search_artists() : t === "albums" ? m.search_albums() : m.search_tracks());

  const pagedItems = $derived(paged?.items ?? null);
  const localEmpty = $derived(type === "all" ? !!result && !result.artists.length && !result.albums.length && !result.tracks.length : pagedItems !== null && !pagedItems.length);
  const beyondDone = $derived(!beyondBusy && !beyondCount);

  // The albums and songs chips only match titles, so "Show all" needs more
  // title matches than the overview shows.
  const titleMatches = (list: { title: string }[]) => list.filter((x) => matchesTitle(q, x.title)).length;
</script>

{#snippet artistTile(a: Artist)}
  <a class="artist" href={`/artists/${a.id}`}>
    <ArtistAvatar artist={a} />
    <span class="name">{a.name}</span>
  </a>
{/snippet}

{#snippet trackList(tracks: Track[])}
  <ol class="card tracks">
    {#each tracks as t, i (t.id)}
      <li>
        <button type="button" onclick={() => player.playTracks(tracks, i, "search")}>
          <Cover albumId={t.album.id} hasCover={t.hasCover} rev={t.coverRev} size="44px" radius="10px" />
          <span class="t">
            <span class="name">{t.title}</span>
            <span class="muted small">{t.artist.name} · {t.album.name}</span>
          </span>
          <span class="muted small num">{duration(t.durationMs)}</span>
        </button>
      </li>
    {/each}
  </ol>
{/snippet}

{#snippet heading(kind: SearchType, title: string, more: boolean)}
  <div class="head">
    <h2 class="section-title">{title}</h2>
    {#if more}
      <a class="all-link" href={searchPath(q, kind)} aria-label={m.search_show_all_aria({ kind: title })}>{m.search_show_all()}</a>
    {/if}
  </div>
{/snippet}

<svelte:window bind:innerWidth={windowWidth} />

<div class="page">
  <h1 class="page-title">{m.search_title({ query: q })}</h1>

  <nav class="chips" bind:this={chipRow} aria-label={m.search_filter_label()}>
    {#each chips as c (c.id)}
      <a class="chip" class:active={type === c.id} href={searchPath(q, c.id)} aria-current={type === c.id ? "page" : undefined}>{c.label()}</a>
    {/each}
  </nav>

  {#if type === "all"}
    {#if result}
      {#if localEmpty && beyondDone && !playlistsBusy && !playlistsCount}
        <p class="muted">{m.search_empty({ query: q })}</p>
      {/if}
      {#if result.artists.length}
        <section>
          {@render heading("artists", m.search_artists(), result.artists.length > ROW_SHOWN)}
          <div class="tile-row" bind:clientWidth={rowWidth} style:--cols={cols}>
            {#each result.artists.slice(0, shown) as a (a.id)}
              {@render artistTile(a)}
            {/each}
          </div>
        </section>
      {/if}
      {#if result.albums.length}
        <section>
          {@render heading("albums", m.search_albums(), titleMatches(result.albums) > ROW_SHOWN)}
          <div class="tile-row" bind:clientWidth={rowWidth} style:--cols={cols}>
            {#each result.albums.slice(0, shown) as album (album.id)}
              <AlbumCard {album} />
            {/each}
          </div>
        </section>
      {/if}
      {#if result.tracks.length}
        <section>
          {@render heading("songs", m.search_tracks(), titleMatches(result.tracks) > SONGS_SHOWN)}
          {@render trackList(result.tracks.slice(0, SONGS_SHOWN))}
        </section>
      {/if}
    {/if}
    <SearchPlaylistsOverview {q} bind:busy={playlistsBusy} bind:count={playlistsCount} />
  {:else if type === "playlists"}
    <SearchPlaylists {q} />
  {:else if paged}
    {#if pagedItems === null}
      {#if paged.failed}
        <p class="muted">{m.load_error()}</p>
      {/if}
    {:else if !pagedItems.length}
      {#if beyondDone}
        <p class="muted">{(type === "artists" ? m.search_empty_artists : type === "albums" ? m.search_empty_albums : m.search_empty_tracks)({ query: q })}</p>
      {:else}
        <p class="muted">{(type === "artists" ? m.search_none_local_artists : type === "albums" ? m.search_none_local_albums : m.search_none_local_tracks)()}</p>
      {/if}
    {:else}
      <section>
        <h2 class="visually-hidden">{kindLabel(type)}</h2>
        {#if type === "artists"}
          <div class="album-grid">
            {#each pagedItems as a (a.id)}
              {@render artistTile(a as Artist)}
            {/each}
          </div>
        {:else if type === "albums"}
          <div class="album-grid">
            {#each pagedItems as album (album.id)}
              <AlbumCard album={album as Album} />
            {/each}
          </div>
        {:else}
          {@render trackList(pagedItems as Track[])}
        {/if}
        <MoreRows list={paged} />
      </section>
    {/if}
  {/if}
  {#if type !== "playlists" && !downloads.offline}
    <SearchBeyond {q} {type} bind:busy={beyondBusy} bind:count={beyondCount} />
  {/if}
</div>

<style>
  .chips {
    display: flex;
    gap: 8px;
    margin-top: 20px;
    overflow-x: auto;
    scrollbar-width: none;
    /* room for the focus ring */
    padding: 3px;
    margin-left: -3px;
  }
  .chips::-webkit-scrollbar {
    display: none;
  }
  .chip {
    flex-shrink: 0;
    height: 40px;
    padding: 0 18px;
    display: inline-flex;
    align-items: center;
    border-radius: 20px;
    font-weight: 600;
    background: var(--fj-surface);
    box-shadow: 0 0 0 1px var(--fj-line);
  }
  .chip:hover {
    box-shadow: 0 0 0 1px var(--fj-text);
  }
  .chip.active {
    background: var(--fj-text);
    color: var(--fj-bg);
    box-shadow: none;
  }
  .head {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 16px;
  }
  .all-link {
    font-size: 14px;
    font-weight: 600;
    color: var(--fj-muted);
    white-space: nowrap;
  }
  .all-link:hover {
    color: var(--fj-text);
    text-decoration: underline;
  }
  section {
    margin-top: 32px;
    display: flex;
    flex-direction: column;
    gap: 14px;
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
  .tracks {
    list-style: none;
    margin: 0;
    padding: 8px;
  }
  .tracks button {
    width: 100%;
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 6px 12px;
    min-height: 56px;
    border: 0;
    border-radius: 14px;
    background: transparent;
    text-align: left;
  }
  .tracks button:hover {
    background: var(--fj-bg);
  }
  .t {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .small {
    font-size: 13px;
  }
  .t .small {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
</style>
