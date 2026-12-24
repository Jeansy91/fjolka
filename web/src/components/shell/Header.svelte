<script lang="ts">
  import LogoMark from "./LogoMark.svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { router } from "../../lib/router.svelte";
  import { downloads } from "../../lib/downloads.svelte";
  import { prefs } from "../../lib/prefs.svelte";
  import Icon from "../ui/Icon.svelte";
  import SearchBox from "./SearchBox.svelte";
  import ProfileMenu from "./ProfileMenu.svelte";

  // Offline only what works without the server.
  const offlineTabs = ["/library", "/playlists"];
  const allTabs = $derived([
    { href: "/", label: m.nav_discover(), active: router.route.name === "discover" },
    {
      href: "/library",
      label: m.nav_library(),
      active: ["library", "album", "artist"].includes(router.route.name),
    },
    { href: "/radio", label: m.nav_radio(), active: router.route.name === "radio" },
    { href: "/playlists", label: m.nav_playlists(), active: router.route.name === "playlists" || router.route.name === "playlist" || router.route.name === "imports" || router.route.name === "importDetail" },
    { href: "/requests", label: m.nav_requests(), active: ["requests", "requestArtist"].includes(router.route.name) },
  ]);
  const tabs = $derived(downloads.offline ? allTabs.filter((t) => offlineTabs.includes(t.href)) : allTabs);

  let searchOpen = $state(false);

  function onKeydown(e: KeyboardEvent) {
    const t = e.target as HTMLElement;
    if (e.key === "/" && !searchOpen && !t.closest("input, textarea, [contenteditable]")) {
      e.preventDefault();
      searchOpen = true;
    }
  }
</script>

<svelte:window onkeydown={onKeydown} />

<header class:searching={searchOpen}>
  <a class="wordmark" href="/" aria-label="Fjolka">
    <LogoMark /><span class="word">fjolka</span>
  </a>

  <div class="middle">
    {#if searchOpen}
      <SearchBox onclose={() => (searchOpen = false)} />
    {:else}
      <nav aria-label={m.nav_main()}>
        {#each tabs as tab (tab.href)}
          <a href={tab.href} class:active={tab.active} aria-current={tab.active ? "page" : undefined}>{tab.label}</a>
        {/each}
      </nav>
    {/if}
  </div>

  <div class="actions">
    <button
      type="button"
      class="icon-btn"
      aria-label={prefs.mode === "light" ? m.mode_to_dark() : m.mode_to_light()}
      title={prefs.mode === "light" ? m.mode_to_dark() : m.mode_to_light()}
      onclick={() => prefs.toggleMode()}
    >
      <Icon name={prefs.mode === "light" ? "moon" : "sun"} />
    </button>
    {#if !searchOpen}
      <button type="button" class="icon-btn" aria-label={m.search()} title={`${m.search()} (/)`} onclick={() => (searchOpen = true)}>
        <Icon name="search" />
      </button>
    {/if}
    <ProfileMenu />
  </div>
</header>

<style>
  header {
    position: sticky;
    top: 0;
    z-index: 20;
    height: var(--fj-header-h);
    display: grid;
    grid-template-columns: 200px minmax(0, 1fr) auto;
    align-items: center;
    gap: 24px;
    padding: 0 var(--fj-gutter);
    background: var(--fj-surface);
    border-bottom: 1px solid var(--fj-line);
  }
  .wordmark {
    display: flex;
    align-items: center;
    gap: 10px;
    font-size: 26px;
    font-weight: 700;
    letter-spacing: -0.03em;
  }
  .middle {
    height: 100%;
    min-width: 0;
    display: flex;
    align-items: center;
  }
  nav {
    display: flex;
    gap: 32px;
    height: 100%;
    font-size: 16px;
    overflow-x: auto;
    scrollbar-width: none;
  }
  nav a {
    display: flex;
    align-items: center;
    white-space: nowrap;
    color: var(--fj-muted);
    border-bottom: 3px solid transparent;
    padding-top: 3px;
  }
  nav a:hover {
    color: var(--fj-text);
  }
  nav a.active {
    color: var(--fj-text);
    font-weight: 600;
    border-bottom-color: var(--fj-text);
  }
  .actions {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  @media (max-width: 1100px) {
    header {
      grid-template-columns: auto minmax(0, 1fr) auto;
    }
    .word {
      display: none;
    }
  }
  @media (max-width: 720px) {
    header {
      grid-template-columns: minmax(0, 1fr) auto;
      grid-template-rows: var(--fj-header-h) 48px;
      height: auto;
      gap: 0 12px;
    }
    .word {
      display: inline;
      font-size: 22px;
    }
    .middle {
      grid-column: 1 / -1;
      grid-row: 2;
      height: 48px;
    }
    nav {
      gap: 16px;
      font-size: 15px;
    }
    /* The open search box needs breathing room: centred between the
       header icons above and the header's bottom line. */
    header.searching {
      grid-template-rows: var(--fj-header-h) 64px;
    }
    header.searching .middle {
      height: 64px;
      padding: 4px 0 16px;
    }
  }
</style>
