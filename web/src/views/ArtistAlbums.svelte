<script lang="ts">
  // The full discography of a library artist: every album in one grid.
  import { m } from "../lib/paraglide/messages.js";
  import { api, type ArtistDetail } from "../lib/api";
  import AlbumCard from "../components/library/AlbumCard.svelte";
  import VirtualList from "../components/ui/VirtualList.svelte";
  import NotFound from "./NotFound.svelte";
  import { downloads } from "../lib/downloads.svelte";
  import OfflineNotice from "../components/ui/OfflineNotice.svelte";

  let { id }: { id: number } = $props();

  let artist = $state<ArtistDetail | null>(null);
  let status = $state<"loading" | "ok" | "missing" | "error">("loading");
  let newestFirst = $state(true);
  // ?appearsOn lists the albums the artist only appears on.
  const appears = new URLSearchParams(location.search).has("appearsOn");

  $effect(() => {
    const ctrl = new AbortController();
    status = "loading";
    api
      .artist(id, ctrl.signal)
      .then((a) => {
        artist = a;
        status = "ok";
      })
      .catch((e) => {
        if (e.name === "AbortError") return;
        status = e.status === 404 ? "missing" : "error";
      });
    return () => ctrl.abort();
  });

  const albums = $derived(
    artist ? [...(appears ? artist.appearsOn : artist.albums)].sort((a, b) => (newestFirst ? (b.year ?? 0) - (a.year ?? 0) : (a.year ?? 9999) - (b.year ?? 9999))) : [],
  );
</script>

<svelte:head>
  {#if artist}<title>{artist.name} · {appears ? m.appears_on() : m.discography()}</title>{/if}
</svelte:head>

{#if downloads.offline && (status === "missing" || status === "error")}
  <OfflineNotice />
{:else if status === "missing"}
  <NotFound />
{:else if status === "error"}
  <div class="page"><p class="muted">{m.load_error()}</p></div>
{:else if artist}
  <div class="page">
    <a class="back muted" href={`/artists/${artist.id}`}>← {artist.name}</a>
    <h1 class="page-title">{artist.name}</h1>
    <div class="bar">
      <p class="muted num">{appears ? m.appears_on() : m.discography()} · {m.album_count({ count: String((appears ? artist.appearsOn : artist.albums).length) })}</p>
      <div class="sort" role="group" aria-label={m.discography()}>
        <button type="button" class:active={newestFirst} aria-pressed={newestFirst} onclick={() => (newestFirst = true)}>{m.sort_newest_first()}</button>
        <button type="button" class:active={!newestFirst} aria-pressed={!newestFirst} onclick={() => (newestFirst = false)}>{m.sort_oldest_first()}</button>
      </div>
    </div>
    <VirtualList items={albums} key={(a) => a.id} class="album-grid">
      {#snippet item(album)}
        <AlbumCard {album} />
      {/snippet}
    </VirtualList>
  </div>
{/if}

<style>
  .back {
    display: inline-flex;
    align-items: center;
    min-height: 44px;
    font-size: 14px;
    font-weight: 600;
  }
  .back:hover {
    color: var(--fj-text);
  }
  .page-title {
    overflow-wrap: anywhere;
    margin-bottom: 8px;
  }
  .bar {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 8px 16px;
    margin-bottom: 24px;
  }
  .bar p {
    margin: 0;
  }
  .sort {
    display: flex;
    gap: 4px;
  }
  .sort button {
    height: 36px;
    padding: 0 14px;
    border: 0;
    border-radius: 18px;
    background: transparent;
    color: var(--fj-muted);
    font: inherit;
    font-size: 14px;
    cursor: pointer;
  }
  .sort button.active {
    background: var(--fj-tint);
    color: var(--fj-text);
    font-weight: 600;
  }
</style>
