<script lang="ts">
  import { m } from "../../lib/paraglide/messages.js";
  import { api, type SearchResult } from "../../lib/api";
  import { downloads } from "../../lib/downloads.svelte";
  import { router } from "../../lib/router.svelte";
  import { player } from "../../lib/player.svelte";
  import { requests } from "../../lib/requests.svelte";
  import ArtistAvatar from "../library/ArtistAvatar.svelte";
  import Cover from "../library/Cover.svelte";
  import MixCover from "../discover/MixCover.svelte";
  import { localPlaylistSearch } from "../../lib/playlistSearch.svelte";
  import Icon from "../ui/Icon.svelte";

  let { onclose }: { onclose: () => void } = $props();

  let query = $state(router.route.name === "search" ? router.route.q : "");
  let result = $state<SearchResult | null>(null);
  let input: HTMLInputElement;

  $effect(() => input.focus());
  $effect(() => {
    if (!requests.info) requests.loadInfo();
  });
  // Downloads being set up (and the server being online) decides whether MusicBrainz can be searched.
  const beyond = $derived(requests.usable && !!requests.info?.online && !downloads.offline);

  // Debounced live results; stale requests are aborted.
  $effect(() => {
    const q = query.trim();
    if (!q) {
      result = null;
      return;
    }
    const ctrl = new AbortController();
    const timer = setTimeout(() => {
      api
        .search(q, 5, ctrl.signal)
        .then((r) => (result = r))
        .catch(() => {});
    }, 120);
    return () => {
      clearTimeout(timer);
      ctrl.abort();
    };
  });

  // Only the playlists here; other services are asked on the results page, never while typing.
  const playlists = localPlaylistSearch(() => query, 3, 120);

  function submit(e: SubmitEvent) {
    e.preventDefault();
    const q = query.trim();
    if (!q) return;
    router.go(`/search?q=${encodeURIComponent(q)}`);
    onclose();
  }

  function onKeydown(e: KeyboardEvent) {
    if (e.key === "Escape") onclose();
  }

  function onFocusOut(e: FocusEvent) {
    const next = e.relatedTarget as Node | null;
    if (!next || !(e.currentTarget as HTMLElement).contains(next)) onclose();
  }

  const empty = $derived(result && !result.artists.length && !result.albums.length && !result.tracks.length && !playlists.busy && !playlists.items.length);
</script>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions (Escape closes the search from any element inside) -->
<div class="search" role="search" onkeydown={onKeydown} onfocusout={onFocusOut}>
  <form onsubmit={submit}>
    <Icon name="search" />
    <label class="visually-hidden" for="fj-search">{m.search()}</label>
    <input
      id="fj-search"
      bind:this={input}
      bind:value={query}
      type="search"
      autocomplete="off"
      spellcheck="false"
      placeholder={m.search_placeholder()}
    />
    <button type="button" class="close" aria-label={m.search_close()} onclick={onclose}><Icon name="close" /></button>
  </form>

  {#if result}
    <div class="results card">
      {#if empty}
        <p class="muted">{m.search_empty({ query: query.trim() })}</p>
      {/if}
      {#if result.artists.length}
        <h2>{m.search_artists()}</h2>
        {#each result.artists as a (a.id)}
          <a class="row" href={`/artists/${a.id}`} onclick={onclose}>
            {#if a.hasImage || a.coverAlbumId}
              <ArtistAvatar artist={a} size="40px" />
            {:else}
              <span class="dot" aria-hidden="true"></span>
            {/if}
            <span class="name">{a.name}</span>
          </a>
        {/each}
      {/if}
      {#if result.albums.length}
        <h2>{m.search_albums()}</h2>
        {#each result.albums as al (al.id)}
          <a class="row" href={`/albums/${al.id}`} onclick={onclose}>
            <Cover albumId={al.id} hasCover={al.hasCover} rev={al.coverRev} size="40px" radius="10px" />
            <span class="name">{al.title} <span class="muted">· {al.artist.name}</span></span>
          </a>
        {/each}
      {/if}
      {#if result.tracks.length}
        <h2>{m.search_tracks()}</h2>
        {#each result.tracks as t, i (t.id)}
          <button
            type="button"
            class="row"
            onclick={() => {
              player.playTracks(result!.tracks, i, "search");
              onclose();
            }}
          >
            <Cover albumId={t.album.id} hasCover={t.hasCover} rev={t.coverRev} size="40px" radius="10px" />
            <span class="name">{t.title} <span class="muted">· {t.artist.name}</span></span>
          </button>
        {/each}
      {/if}
      {#if playlists.items.length}
        <h2>{m.playlists_title()}</h2>
        {#each playlists.items as p (p.id)}
          <a class="row" href={`/playlists/${p.id}`} onclick={onclose}>
            <MixCover mix={p} size="40px" radius="10px" />
            <span class="name">{p.name}{#if !p.own}{" "}<span class="muted">· {p.owner}</span>{/if}</span>
          </a>
        {/each}
      {/if}
      {#if beyond}
        <a class="row beyond" href={`/search?q=${encodeURIComponent(query.trim())}`} onclick={onclose}>
          <span class="globe"><Icon name="search" size={18} /></span>
          <span class="name">{m.search_beyond_link()}</span>
        </a>
      {/if}
    </div>
  {/if}
</div>

<style>
  .search {
    position: relative;
    width: 100%;
    max-width: 640px;
  }
  form {
    display: flex;
    align-items: center;
    gap: 10px;
    height: 44px;
    padding: 0 6px 0 16px;
    border-radius: 22px;
    background: var(--fj-bg);
    box-shadow: 0 0 0 1px var(--fj-line);
    color: var(--fj-muted);
  }
  input {
    flex: 1;
    min-width: 0;
    border: 0;
    background: transparent;
    outline: none;
    font-size: 16px;
    color: var(--fj-text);
  }
  input::-webkit-search-cancel-button {
    display: none;
  }
  .close {
    width: 34px;
    height: 34px;
    border: 0;
    border-radius: 17px;
    background: transparent;
    display: flex;
    align-items: center;
    justify-content: center;
    color: var(--fj-muted);
  }
  .results {
    position: absolute;
    top: 52px;
    left: 0;
    right: 0;
    padding: 12px;
    max-height: min(70vh, 640px);
    overflow-y: auto;
    z-index: 30;
  }
  h2 {
    font-size: 13px;
    font-weight: 600;
    letter-spacing: 0;
    color: var(--fj-muted);
    margin: 10px 8px 4px;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 12px;
    width: 100%;
    min-height: 52px;
    padding: 6px 8px;
    border: 0;
    border-radius: 12px;
    background: transparent;
    text-align: left;
    font-size: 15px;
  }
  .row:hover,
  .row:focus-visible {
    background: var(--fj-tint);
  }
  .name {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-weight: 600;
  }
  .name .muted {
    font-weight: 400;
  }
  .beyond {
    /* Stays in view at the bottom of the scrolling list. */
    position: sticky;
    bottom: -12px;
    margin-top: 6px;
    border-top: 1px solid var(--fj-line);
    border-radius: 0 0 12px 12px;
    padding-top: 10px;
    min-height: 48px;
    background: var(--fj-surface);
  }
  .globe {
    width: 40px;
    height: 40px;
    border-radius: 20px;
    background: var(--fj-tint);
    display: flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
  }
  .dot {
    width: 40px;
    height: 40px;
    border-radius: 20px;
    background: var(--fj-alt-tint);
    flex-shrink: 0;
  }
  p {
    margin: 8px;
  }
</style>
