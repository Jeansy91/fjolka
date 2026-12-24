<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { api, type AcqAlbum, type AcqCounts } from "../lib/api";
  import { openBeyondSearch, type BeyondSearch } from "../lib/beyondSearch.svelte";
  import { requests } from "../lib/requests.svelte";
  import { requestsTabPath, router, type RequestsTab } from "../lib/router.svelte";
  import { session } from "../lib/session.svelte";
  import Icon from "../components/ui/Icon.svelte";
  import ArtistHitRows from "../components/requests/ArtistHitRows.svelte";
  import ReleaseCard from "../components/requests/ReleaseCard.svelte";
  import RequestsDownloads from "../components/requests/RequestsDownloads.svelte";
  import RequestsMonitored from "../components/requests/RequestsMonitored.svelte";
  import RequestsReleases from "../components/requests/RequestsReleases.svelte";
  import RequestsWanted from "../components/requests/RequestsWanted.svelte";
  import RequestsWishes from "../components/requests/RequestsWishes.svelte";
  import Tabs, { type TabItem } from "../components/ui/Tabs.svelte";
  import "../components/requests/requests.css";

  let { q, tab }: { q: string; tab: RequestsTab } = $props();

  const admin = $derived(session.isAdmin);
  const online = $derived(requests.info?.online ?? true);
  const configured = $derived(requests.info?.downloadsConfigured ?? true);

  // Search
  let query = $state("");
  let search = $state.raw<BeyondSearch | null>(null);

  $effect(() => {
    query = q;
    const text = q.trim();
    search = text ? openBeyondSearch(text) : null;
  });
  // Unlike the search page this one also shows what is in the library.
  const found = $derived((search?.artists.length ?? 0) + (search?.albums.length ?? 0));

  // The tab links keep the search, so its results stay above the tabs.
  const suffix = $derived(q.trim() ? `?q=${encodeURIComponent(q.trim())}` : "");

  function submit(e: SubmitEvent) {
    e.preventDefault();
    const text = query.trim();
    router.go(requestsTabPath(tab) + (text ? `?q=${encodeURIComponent(text)}` : ""));
  }

  // Counts for the badges and for hiding tabs; the tabs load their own lists.
  let counts = $state<AcqCounts | null>(null);
  async function loadCounts() {
    try {
      counts = await api.acqCounts();
    } catch {
      /* the badges stay as they are */
    }
  }
  $effect(() => {
    requests.loadInfo();
    loadCounts();
    const timer = setInterval(() => {
      if (!document.hidden) loadCounts();
    }, 10000);
    return () => clearInterval(timer);
  });

  // Tabs a member has nothing in are hidden; the open one always stays.
  const tabs = $derived.by((): TabItem[] => {
    const c = counts;
    const href = (id: RequestsTab) => requestsTabPath(id) + suffix;
    const shown = (id: RequestsTab, has: boolean, forAdmin = true) => id === tab || !c || has || (admin && forAdmin);
    const list: (TabItem & { shown: boolean })[] = [
      { id: "wishes", href: href("wishes"), label: m.req_tab_wishes(), badge: admin ? c?.pending : 0, tone: "alert", shown: true },
      { id: "wanted", href: href("wanted"), label: m.req_tab_wanted(), badge: c?.wanted, tone: "plain", shown: shown("wanted", (c?.wanted ?? 0) > 0) },
      {
        id: "downloads",
        href: href("downloads"),
        label: m.req_tab_downloads(),
        badge: c?.blocked ? c.blocked : c?.active,
        tone: c?.blocked ? "alert" : "plain",
        shown: shown("downloads", (c?.downloads ?? 0) > 0),
      },
      { id: "releases", href: href("releases"), label: m.req_tab_releases(), shown: shown("releases", (c?.releases ?? 0) > 0, false) },
      { id: "monitored", href: href("monitored"), label: m.req_tab_monitored(), badge: c?.monitored, tone: "plain", shown: shown("monitored", (c?.monitored ?? 0) > 0) },
    ];
    return list.filter((t) => t.shown);
  });

  // Bumped after a wish from a search result, so the open tab loads again.
  let refresh = $state(0);
  function monitored() {
    refresh++;
    loadCounts();
  }

  function markAlbum(a: AcqAlbum, status: "wanted" | "requested") {
    search?.markAlbum(a, status);
    refresh++;
    loadCounts();
  }
</script>

<div class="page req">
  <header class="head">
    <h1 class="page-title">{m.req_title()}</h1>
    <p class="muted intro">{m.req_intro()}</p>
    {#if requests.info}
      <p class="rules">{requests.ruleText(admin)}</p>
    {/if}
  </header>

  <form class="search" role="search" onsubmit={submit}>
    <label class="visually-hidden" for="req-q">{m.req_search_label()}</label>
    <div class="field">
      <Icon name="search" size={20} />
      <input id="req-q" type="search" bind:value={query} placeholder={m.req_search_placeholder()} autocomplete="off" spellcheck="false" maxlength="200" disabled={!online} />
    </div>
    <button type="submit" class="btn btn-primary" disabled={!online || !query.trim()}>{m.req_search_button()}</button>
  </form>

  {#if !online}
    <p class="note">{m.req_offline()}</p>
  {/if}

  {#if search?.pending && !found}
    <section aria-busy="true" aria-live="polite">
      <p class="muted">{m.req_searching()}</p>
      <div class="album-grid skeleton" aria-hidden="true">
        {#each Array(6) as _, i (i)}
          <div class="sk"><span class="sk-cover"></span><span class="sk-line"></span><span class="sk-line short"></span></div>
        {/each}
      </div>
    </section>
  {:else if search?.failed}
    <p class="note">{m.req_search_all_failed()}</p>
  {:else if search}
    <!-- When no source could be asked, the notice about being offline explains it. -->
    {#if !found && !search.pending && search.delivered}
      <p class="muted">{m.req_no_results({ query: q })}</p>
    {/if}
    {#if search.artists.length}
      <section>
        <h2 class="section-title">{m.req_artists()}</h2>
        <ArtistHitRows hits={search.artists} discography onmonitored={monitored} />
      </section>
    {/if}
    {#if search.albums.length}
      <section>
        <h2 class="section-title">{m.req_albums()}</h2>
        <div class="album-grid">
          {#each search.albums as album (album.key)}
            <ReleaseCard {album} showArtist {online} onchange={(s) => markAlbum(album, s)} />
          {/each}
        </div>
      </section>
    {/if}
    <p class="muted still" aria-live="polite">{search.pending && found ? (search.pendingMusicBrainz ? m.search_still_musicbrainz() : m.search_still_searching()) : ""}</p>
  {/if}

  <Tabs {tabs} active={tab} label={m.req_tabs_label()} />

  {#key `${tab}-${refresh}`}
    {#if tab === "wishes"}
      <RequestsWishes {admin} {online} onchange={loadCounts} />
    {:else if tab === "wanted"}
      <RequestsWanted {admin} {online} {configured} onchange={loadCounts} />
    {:else if tab === "downloads"}
      <RequestsDownloads {admin} {online} onchange={loadCounts} />
    {:else if tab === "releases"}
      <RequestsReleases {online} />
    {:else}
      <RequestsMonitored {admin} onchange={loadCounts} />
    {/if}
  {/key}
</div>

<style>
  .head {
    display: flex;
    flex-direction: column;
    gap: 6px;
    margin-bottom: 24px;
  }
  .intro,
  .rules {
    margin: 0;
    max-width: 62ch;
  }
  .rules {
    font-size: 14px;
    font-weight: 600;
  }
  .search {
    display: flex;
    gap: 12px;
    max-width: 720px;
    margin-bottom: 8px;
  }
  .field {
    position: relative;
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
  }
  .field :global(svg) {
    position: absolute;
    left: 16px;
    color: var(--fj-muted);
    pointer-events: none;
  }
  .field input {
    width: 100%;
    height: 52px;
    padding-left: 46px;
    border: 1px solid var(--fj-line);
    border-radius: 26px;
    background: var(--fj-surface);
  }
  .search .btn {
    height: 52px;
    border-radius: 26px;
    padding: 0 26px;
  }
  .still {
    margin: 12px 0 0;
    font-size: 14px;
  }
  .still:empty {
    margin: 0;
  }
  .skeleton {
    pointer-events: none;
  }
  .sk {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .sk-cover {
    aspect-ratio: 1;
    border-radius: var(--fj-radius-cover);
    background: var(--fj-track);
  }

  @media (max-width: 720px) {
    .search .btn {
      padding: 0 20px;
    }
  }
</style>
