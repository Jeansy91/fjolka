<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { api, ApiError, type AcqCounts, type AcqRequest, type AcqSearch } from "../lib/api";
  import { requests } from "../lib/requests.svelte";
  import { requestsTabPath, router, type RequestsTab } from "../lib/router.svelte";
  import { session } from "../lib/session.svelte";
  import Icon from "../components/ui/Icon.svelte";
  import MonitorDialog from "../components/requests/MonitorDialog.svelte";
  import NameTile from "../components/library/NameTile.svelte";
  import ReleaseCard from "../components/requests/ReleaseCard.svelte";
  import RequestsDownloads from "../components/requests/RequestsDownloads.svelte";
  import RequestsMonitored from "../components/requests/RequestsMonitored.svelte";
  import RequestsReleases from "../components/requests/RequestsReleases.svelte";
  import RequestsWanted from "../components/requests/RequestsWanted.svelte";
  import RequestsWishes from "../components/requests/RequestsWishes.svelte";
  import StatusChip from "../components/ui/StatusChip.svelte";
  import Tabs, { type TabItem } from "../components/ui/Tabs.svelte";
  import "../components/requests/requests.css";

  let { q, tab }: { q: string; tab: RequestsTab } = $props();

  const admin = $derived(session.isAdmin);
  const online = $derived(requests.info?.online ?? true);
  const configured = $derived(requests.info?.downloadsConfigured ?? true);

  // Search
  let query = $state("");
  let result = $state<AcqSearch | null>(null);
  let searchState = $state<"idle" | "loading" | "ok" | "failed">("idle");

  $effect(() => {
    query = q;
    const text = q.trim();
    if (!text) {
      result = null;
      searchState = "idle";
      return;
    }
    const ctrl = new AbortController();
    searchState = "loading";
    api
      .acqSearch(text, 8, { signal: ctrl.signal })
      .then((r) => {
        result = r;
        searchState = "ok";
      })
      .catch((e) => {
        if (e.name === "AbortError") return;
        result = null;
        // An offline server is explained by the notice above.
        searchState = e instanceof ApiError && e.code === "offline" ? "idle" : "failed";
      });
    return () => ctrl.abort();
  });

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
  let asking = $state<AcqSearch["artists"][number] | null>(null);
  function monitored(hit: AcqSearch["artists"][number], req: AcqRequest) {
    if (req.status === "approved") hit.monitored = true;
    else hit.requested = true;
    refresh++;
    loadCounts();
  }

  function markAlbum(a: AcqSearch["albums"][number], status: "wanted" | "requested") {
    a.status = status;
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

  {#if searchState === "loading"}
    <section aria-busy="true" aria-live="polite">
      <p class="muted">{m.req_searching()}</p>
      <div class="album-grid skeleton" aria-hidden="true">
        {#each Array(6) as _, i (i)}
          <div class="sk"><span class="sk-cover"></span><span class="sk-line"></span><span class="sk-line short"></span></div>
        {/each}
      </div>
    </section>
  {:else if searchState === "failed"}
    <p class="note">{m.req_search_failed()}</p>
  {:else if result}
    {#if !result.artists.length && !result.albums.length}
      <p class="muted">{m.req_no_results({ query: q })}</p>
    {/if}
    {#if result.artists.length}
      <section>
        <h2 class="section-title">{m.req_artists()}</h2>
        <ul class="card rows">
          {#each result.artists as hit (hit.mbid)}
            <li class="row">
              <NameTile name={hit.name} size="48px" />
              <div class="main">
                <a class="title" href={`/requests/artist/${hit.mbid}`}>{hit.name}</a>
                <span class="meta">{[hit.type, hit.disambiguation].filter(Boolean).join(" · ")}</span>
              </div>
              <div class="side">
                {#if hit.libraryId !== null}
                  <a class="chip-link" href={`/artists/${hit.libraryId}`}><StatusChip tone="ok" label={m.req_in_library()} /></a>
                {/if}
                {#if hit.monitored}
                  <StatusChip tone="info" label={m.req_monitoring()} />
                {:else if hit.requested}
                  <StatusChip tone="wait" label={m.req_monitor_pending()} />
                {/if}
                <a class="btn btn-secondary" href={`/requests/artist/${hit.mbid}`} aria-label={m.req_open_discography_aria({ name: hit.name })}>{m.req_open_discography()}</a>
                {#if !hit.monitored && !hit.requested}
                  <button type="button" class="btn btn-quiet" onclick={() => (asking = hit)}>{admin ? m.req_monitor() : m.req_monitor_request()}</button>
                {/if}
              </div>
            </li>
          {/each}
        </ul>
      </section>
    {/if}
    {#if result.albums.length}
      <section>
        <h2 class="section-title">{m.req_albums()}</h2>
        <div class="album-grid">
          {#each result.albums as album (album.mbid)}
            <ReleaseCard {album} showArtist {online} onchange={(s) => markAlbum(album, s)} />
          {/each}
        </div>
      </section>
    {/if}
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

{#if asking}
  {@const hit = asking}
  <MonitorDialog mbid={hit.mbid} name={hit.name} onclose={() => (asking = null)} ondone={(req) => monitored(hit, req)} />
{/if}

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
