<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { api, type AcqAlbum, type AcqCounts } from "../lib/api";
  import { openBeyondSearch, type BeyondSearch } from "../lib/beyondSearch.svelte";
  import { requests } from "../lib/requests.svelte";
  import { tabPath, type RequestsGroup, type RequestsTab } from "../lib/requestsPage";
  import { router } from "../lib/router.svelte";
  import { session } from "../lib/session.svelte";
  import Icon from "../components/ui/Icon.svelte";
  import ArtistHitRows from "../components/requests/ArtistHitRows.svelte";
  import ReleaseCard from "../components/requests/ReleaseCard.svelte";
  import RequestsBoard from "../components/requests/RequestsBoard.svelte";
  import Tabs, { type TabItem } from "../components/ui/Tabs.svelte";
  import "../components/requests/requests.css";

  let { q, tab, group, importId }: { q: string; tab: RequestsTab; group: RequestsGroup | null; importId: number | null } = $props();

  const admin = $derived(session.isAdmin);
  const online = $derived(requests.info?.online ?? true);

  // Admins find the failed albums among what waits for them.
  $effect(() => {
    if (admin && group === "failed") router.go("/requests/waiting", true);
  });

  // Search, in place of the tabs; a group's view has none.
  let query = $state("");
  let search = $state.raw<BeyondSearch | null>(null);

  $effect(() => {
    query = q;
    const text = group ? "" : q.trim();
    search = text ? openBeyondSearch(text) : null;
  });
  // Unlike the search page this one also shows what is in the library.
  const found = $derived((search?.artists.length ?? 0) + (search?.albums.length ?? 0));

  function submit(e: SubmitEvent) {
    e.preventDefault();
    const text = query.trim();
    router.go(tabPath(tab) + (text ? `?q=${encodeURIComponent(text)}` : ""));
  }

  // Counts for the badges; the groups load their own lists.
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
  const stamp = $derived(counts ? JSON.stringify(counts) : "");

  // Members without monitored artists have no use for their tab; the open one stays.
  const tabs = $derived.by((): TabItem[] => {
    const c = counts;
    const list: TabItem[] = [
      { id: "albums", href: tabPath("albums"), label: m.req_albums(), badge: admin && c ? c.pending + c.blocked + c.failed : 0, tone: "alert" },
      { id: "artists", href: tabPath("artists"), label: m.req_artists(), badge: c?.monitored, tone: "plain" },
      { id: "history", href: tabPath("history"), label: m.req_tab_history() },
    ];
    return list.filter((t) => t.id !== "artists" || t.id === tab || admin || !c || c.monitored > 0);
  });

  function markAlbum(a: AcqAlbum, status: "wanted" | "requested") {
    search?.markAlbum(a, status);
    loadCounts();
  }
</script>

<div class="page req">
  {#if !group}
    <header class="head">
      <div class="heading">
        <h1 class="page-title">{m.req_title()}</h1>
        {#if !admin && requests.info}
          <p class="rules">{requests.ruleText(admin)}</p>
        {/if}
      </div>
      <form class="search" role="search" onsubmit={submit}>
        <label class="visually-hidden" for="req-q">{m.req_search_label()}</label>
        <span class="glass"><Icon name="search" size={20} /></span>
        <input id="req-q" type="search" bind:value={query} placeholder={m.req_search_placeholder()} autocomplete="off" spellcheck="false" maxlength="200" disabled={!online} />
        <button type="submit" class="go" aria-label={m.req_search_button()} title={m.req_search_button()} disabled={!online || !query.trim()}><Icon name="arrow" size={20} /></button>
      </form>
    </header>
  {/if}

  {#if !online}
    <p class="note">{m.req_offline()}</p>
  {/if}

  {#if !group && q.trim()}
    <a class="close" href={tabPath(tab)}><Icon name="close" size={16} />{m.req_close_search()}</a>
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
          <ArtistHitRows hits={search.artists} discography onmonitored={loadCounts} />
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
  {:else}
    {#if !group}
      <Tabs {tabs} active={tab} label={m.req_tabs_label()} />
    {/if}
    {#key `${group ?? tab} ${admin}`}
      <RequestsBoard {tab} {group} {admin} {online} {importId} {stamp} onchange={loadCounts} />
    {/key}
  {/if}
</div>

<style>
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 16px 32px;
  }
  .heading {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .rules {
    margin: 0;
    max-width: 62ch;
    font-size: 14px;
    font-weight: 600;
  }
  .search {
    position: relative;
    display: flex;
    align-items: center;
    flex: 0 1 460px;
    min-width: 0;
  }
  .glass {
    position: absolute;
    left: 16px;
    display: flex;
    color: var(--fj-muted);
    pointer-events: none;
  }
  input {
    width: 100%;
    height: 48px;
    padding: 0 52px 0 46px;
    border: 0;
    border-radius: 24px;
    background: var(--fj-track);
  }
  .go {
    position: absolute;
    right: 2px;
    width: 44px;
    height: 44px;
    border: 0;
    border-radius: 22px;
    padding: 0;
    background: transparent;
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .go:disabled {
    visibility: hidden;
  }
  .close {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    min-height: 44px;
    margin-top: 16px;
    font-size: 14px;
    font-weight: 600;
  }
  .close:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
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
    .head {
      flex-direction: column;
      align-items: stretch;
    }
    .search {
      flex-basis: auto;
    }
  }
</style>
