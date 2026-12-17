<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { api, type ArtistDetail } from "../lib/api";
  import AlbumCard from "../components/AlbumCard.svelte";
  import NotFound from "./NotFound.svelte";

  let { id }: { id: number } = $props();

  let artist = $state<ArtistDetail | null>(null);
  let status = $state<"loading" | "ok" | "missing" | "error">("loading");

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
</script>

{#if status === "missing"}
  <NotFound />
{:else if status === "error"}
  <div class="page"><p class="muted">{m.load_error()}</p></div>
{:else if artist}
  <div class="page">
    <header>
      <h1 class="page-title">{artist.name}</h1>
      <p class="muted">{m.album_count({ count: String(artist.albums.length) })}</p>
    </header>
    <div class="album-grid">
      {#each artist.albums as album (album.id)}
        <AlbumCard {album} />
      {/each}
    </div>
  </div>
{/if}

<style>
  header {
    margin-bottom: 28px;
  }
  p {
    margin: 6px 0 0;
  }
</style>
