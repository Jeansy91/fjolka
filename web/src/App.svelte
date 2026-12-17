<script lang="ts">
  import { m } from "./lib/paraglide/messages.js";
  import { router } from "./lib/router.svelte";
  import { prefs } from "./lib/prefs.svelte";
  import Header from "./components/Header.svelte";
  import PlayerBar from "./components/PlayerBar.svelte";
  import ComingSoon from "./components/ComingSoon.svelte";
  import Discover from "./views/Discover.svelte";
  import Library from "./views/Library.svelte";
  import AlbumView from "./views/AlbumView.svelte";
  import ArtistView from "./views/ArtistView.svelte";
  import SearchView from "./views/SearchView.svelte";
  import NotFound from "./views/NotFound.svelte";

  const route = $derived(router.route);
</script>

<!-- Re-render on language change; audio lives outside the tree and keeps playing. -->
{#key prefs.locale}
  <Header />
  <main>
    {#if route.name === "discover"}
      <Discover />
    {:else if route.name === "library"}
      <Library tab={route.tab} sort={route.sort} />
    {:else if route.name === "album"}
      <AlbumView id={route.id} />
    {:else if route.name === "artist"}
      <ArtistView id={route.id} />
    {:else if route.name === "search"}
      <SearchView q={route.q} />
    {:else if route.name === "radio"}
      <ComingSoon title={m.radio_soon_title()} body={m.radio_soon_body()} />
    {:else if route.name === "playlists"}
      <ComingSoon title={m.playlists_soon_title()} body={m.playlists_soon_body()} />
    {:else if route.name === "requests"}
      <ComingSoon title={m.requests_soon_title()} body={m.requests_soon_body()} />
    {:else}
      <NotFound />
    {/if}
  </main>
  <PlayerBar />
{/key}

<style>
  main {
    padding-bottom: var(--fj-player-h);
  }
</style>
