<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { router } from "../lib/router.svelte";
  import { prefs, themes, themeNames, themeSwatch } from "../lib/prefs.svelte";
  import Icon from "./Icon.svelte";
  import SearchBox from "./SearchBox.svelte";

  const tabs = $derived([
    { href: "/", label: m.nav_discover(), active: router.route.name === "discover" },
    {
      href: "/library",
      label: m.nav_library(),
      active: ["library", "album", "artist"].includes(router.route.name),
    },
    { href: "/radio", label: m.nav_radio(), active: router.route.name === "radio" },
    { href: "/playlists", label: m.nav_playlists(), active: router.route.name === "playlists" },
    { href: "/requests", label: m.nav_requests(), active: router.route.name === "requests" },
  ]);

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

<header>
  <a class="wordmark" href="/" aria-label="Fjolka">
    <svg class="mark" viewBox="0 0 64 64" aria-hidden="true">
      <rect width="64" height="64" rx="15" fill="var(--fj-block)" />
      <g fill="var(--fj-on-block)">
        <rect x="11" y="40" width="7" height="12" rx="3.5" />
        <rect x="19.75" y="30" width="7" height="22" rx="3.5" />
        <rect x="28.5" y="26" width="7" height="26" rx="3.5" />
        <rect x="37.25" y="30" width="7" height="22" rx="3.5" />
        <rect x="46" y="40" width="7" height="12" rx="3.5" />
      </g>
      <rect x="28.5" y="10" width="7" height="9" rx="3.5" fill="#fff" />
    </svg><span class="word">fjolka</span>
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
    <div class="themes" role="group" aria-label={m.theme_group()}>
      {#each themes as t (t)}
        <button
          type="button"
          class="swatch"
          aria-label={themeNames[t]}
          aria-pressed={prefs.theme === t}
          title={themeNames[t]}
          onclick={() => prefs.setTheme(t)}
        >
          <span style:background={themeSwatch[t]} class:on={prefs.theme === t}></span>
        </button>
      {/each}
    </div>
    <button
      type="button"
      class="icon-btn"
      aria-label={prefs.mode === "light" ? m.mode_to_dark() : m.mode_to_light()}
      title={prefs.mode === "light" ? m.mode_to_dark() : m.mode_to_light()}
      onclick={() => prefs.toggleMode()}
    >
      <Icon name={prefs.mode === "light" ? "moon" : "sun"} />
    </button>
    <button type="button" class="icon-btn lang" aria-label={m.language_switch()} title={m.language_switch()} onclick={() => prefs.toggleLocale()}>
      {prefs.locale === "de" ? "EN" : "DE"}
    </button>
    {#if !searchOpen}
      <button type="button" class="icon-btn" aria-label={m.search()} title={`${m.search()} (/)`} onclick={() => (searchOpen = true)}>
        <Icon name="search" />
      </button>
    {/if}
    <button type="button" class="icon-btn avatar" aria-label={m.profile()} title={m.profile()}>J</button>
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
  .mark {
    flex: none;
    width: 30px;
    height: 30px;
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
  .themes {
    display: flex;
  }
  .swatch {
    width: 36px;
    height: 44px;
    border: 0;
    background: transparent;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 0;
  }
  .swatch span {
    width: 20px;
    height: 20px;
    border-radius: 10px;
    box-shadow: 0 0 0 2px var(--fj-surface);
  }
  .swatch span.on {
    box-shadow:
      0 0 0 2px var(--fj-surface),
      0 0 0 4px var(--fj-text);
  }
  .lang {
    font-size: 13px;
    font-weight: 700;
  }
  .avatar {
    background: var(--fj-alt-tint);
    box-shadow: none;
    font-weight: 700;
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
      gap: 22px;
      font-size: 15px;
    }
    .themes,
    .lang {
      display: none;
    }
  }
</style>
