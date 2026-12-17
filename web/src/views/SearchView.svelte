<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { api, type SearchResult } from "../lib/api";
  import { duration } from "../lib/format";
  import { player } from "../lib/player.svelte";
  import AlbumCard from "../components/AlbumCard.svelte";
  import Cover from "../components/Cover.svelte";

  let { q }: { q: string } = $props();
  let result = $state<SearchResult | null>(null);

  $effect(() => {
    const ctrl = new AbortController();
    result = null;
    api.search(q, 50, ctrl.signal).then((r) => (result = r)).catch(() => {});
    return () => ctrl.abort();
  });
</script>

<div class="page">
  <h1 class="page-title">{m.search_title({ query: q })}</h1>
  {#if result}
    {#if !result.artists.length && !result.albums.length && !result.tracks.length}
      <p class="muted">{m.search_empty({ query: q })}</p>
    {/if}
    {#if result.artists.length}
      <section>
        <h2 class="section-title">{m.search_artists()}</h2>
        <div class="album-grid">
          {#each result.artists as a (a.id)}
            <a class="artist" href={`/artists/${a.id}`}>
              <Cover albumId={a.coverAlbumId ?? a.id} hasCover={a.coverAlbumId !== null} rev={a.coverRev} radius="50%" />
              <span class="name">{a.name}</span>
            </a>
          {/each}
        </div>
      </section>
    {/if}
    {#if result.albums.length}
      <section>
        <h2 class="section-title">{m.search_albums()}</h2>
        <div class="album-grid">
          {#each result.albums as album (album.id)}
            <AlbumCard {album} />
          {/each}
        </div>
      </section>
    {/if}
    {#if result.tracks.length}
      <section>
        <h2 class="section-title">{m.search_tracks()}</h2>
        <ol class="card tracks">
          {#each result.tracks as t, i (t.id)}
            <li>
              <button type="button" onclick={() => player.playTracks(result!.tracks, i, "search")}>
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
      </section>
    {/if}
  {/if}
</div>

<style>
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
