<script lang="ts">
  import { untrack } from "svelte";
  import { m } from "./lib/paraglide/messages.js";
  import { router } from "./lib/router.svelte";
  import { prefs } from "./lib/prefs.svelte";
  import Header from "./components/shell/Header.svelte";
  import AppHint from "./components/player/AppHint.svelte";
  import PlayerBar from "./components/player/PlayerBar.svelte";
  import Toast from "./components/ui/Toast.svelte";
  import OfflineBar from "./components/shell/OfflineBar.svelte";
  import OfflineNotice from "./components/ui/OfflineNotice.svelte";
  import MixView from "./views/MixView.svelte";
  import ThemeView from "./views/ThemeView.svelte";
  import Playlists from "./views/Playlists.svelte";
  import PlaylistView from "./views/PlaylistView.svelte";
  import Imports from "./views/Imports.svelte";
  import ImportView from "./views/ImportView.svelte";
  import RadioView from "./views/RadioView.svelte";
  import Discover from "./views/Discover.svelte";
  import DislikedView from "./views/DislikedView.svelte";
  import Requests from "./views/Requests.svelte";
  import RequestArtist from "./views/RequestArtist.svelte";
  import Library from "./views/Library.svelte";
  import AlbumView from "./views/AlbumView.svelte";
  import ArtistAlbums from "./views/ArtistAlbums.svelte";
  import ArtistView from "./views/ArtistView.svelte";
  import SearchView from "./views/SearchView.svelte";
  import NotFound from "./views/NotFound.svelte";
  import Settings from "./views/Settings.svelte";
  import Admin from "./views/Admin.svelte";
  import Login from "./views/Login.svelte";
  import RequestsOff from "./views/RequestsOff.svelte";
  import { session } from "./lib/session.svelte";
  import { player } from "./lib/player.svelte";
  import { cast } from "./lib/cast.svelte";
  import { devices } from "./lib/devices.svelte";
  import { downloads } from "./lib/downloads.svelte";
  import { requests } from "./lib/requests.svelte";

  const route = $derived(router.route);
  // Pages that are nothing without the server.
  const serverOnly = ["radio", "disliked", "requests", "requestArtist", "imports", "importDetail", "admin"];

  session.init();
  // Offline there is nothing to discover: the start page is what is on the phone.
  $effect(() => {
    if (session.state === "ready" && downloads.offline && route.name === "discover") router.go("/settings/downloads", true);
  });
  // Whether downloads are set up decides what the app shows.
  $effect(() => {
    if (session.state === "ready" && !downloads.offline) untrack(() => requests.loadInfo());
  });
  // Without a session the music stops and the queue is forgotten. With one, the
  // Cast receiver setting is read (it needs a session), and what played before a
  // reload comes back.
  $effect(() => {
    if (session.state !== "ready") untrack(() => (devices.stop(), player.reset()));
    else
      untrack(() => {
        cast.loadConfig();
        player.resume(session.user!.id);
        devices.start();
      });
  });
</script>

<!-- Re-render on language change; audio lives outside the tree and keeps playing. -->
{#key prefs.locale}
  {#if session.state === "loading"}
    <div class="boot" aria-busy="true"></div>
  {:else if session.state === "offline"}
    <div class="boot">
      <p class="muted">{m.load_error()}</p>
      <button type="button" class="btn btn-secondary" onclick={() => session.init()}>{m.retry()}</button>
    </div>
  {:else if session.state === "setup" || session.state === "login"}
    <Login mode={session.state} />
  {:else}
  <Header />
  {#if downloads.offline}<OfflineBar />{/if}
  <main>
    <AppHint hidden={route.name === "settings" && route.section === "apps"} />
    <!-- Going offline or coming back, the page loads its data again. -->
    {#key downloads.offline}
      {#if downloads.offline && serverOnly.includes(route.name)}
        <OfflineNotice />
      {:else if route.name === "discover"}
        <Discover />
      {:else if route.name === "library"}
        <Library tab={route.tab} sort={route.sort} />
      {:else if route.name === "album"}
        <AlbumView id={route.id} />
      {:else if route.name === "artist"}
        <ArtistView id={route.id} />
      {:else if route.name === "artistAlbums"}
        <ArtistAlbums id={route.id} />
      {:else if route.name === "search"}
        <SearchView q={route.q} type={route.type} />
      {:else if route.name === "mix"}
        <MixView id={route.id} />
      {:else if route.name === "theme"}
        <ThemeView id={route.id} />
      {:else if route.name === "radio"}
        <RadioView />
      {:else if route.name === "disliked"}
        <DislikedView />
      {:else if route.name === "playlists"}
        <Playlists />
      {:else if route.name === "imports"}
        <Imports />
      {:else if route.name === "importDetail"}
        <ImportView id={route.id} />
      {:else if route.name === "playlist"}
        <PlaylistView id={route.id} />
      {:else if (route.name === "requests" || route.name === "requestArtist") && requests.configured === false}
        <RequestsOff />
      {:else if route.name === "requests"}
        <Requests q={route.q} tab={route.tab} group={route.group} importId={route.importId} />
      {:else if route.name === "requestArtist"}
        <RequestArtist mbid={route.mbid} />
      {:else if route.name === "settings"}
        <Settings section={route.section} />
      {:else if route.name === "admin" && session.isAdmin}
        <Admin section={route.section} />
      {:else}
        <!-- The type check fails here when a route has no page above. -->
        {@const _ = route satisfies { name: "notfound" | "admin" }}
        <NotFound />
      {/if}
    {/key}
  </main>
  <PlayerBar />
  <Toast />
  {/if}
{/key}

<style>
  .boot {
    min-height: 100vh;
    display: flex;
    flex-direction: column;
    gap: 16px;
    align-items: center;
    justify-content: center;
  }
  main {
    padding-bottom: var(--fj-player-h);
    /* A page that is too wide must never widen the fixed player bar with it.
       Not hidden: that would break position: sticky inside. */
    overflow-x: clip;
  }
</style>
