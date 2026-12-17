<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import {
    api,
    ApiError,
    releaseCoverUrl,
    type AcqRequest,
    type AcqSearch,
    type MonitoredArtist,
    type RequestStatus,
    type WantedAlbum,
  } from "../lib/api";
  import { ago } from "../lib/format";
  import { prefs } from "../lib/prefs.svelte";
  import { requests } from "../lib/requests.svelte";
  import { router } from "../lib/router.svelte";
  import { session } from "../lib/session.svelte";
  import { toast } from "../lib/toast.svelte";
  import Cover from "../components/Cover.svelte";
  import Icon from "../components/Icon.svelte";
  import NameTile from "../components/NameTile.svelte";
  import ReleaseCard from "../components/ReleaseCard.svelte";
  import StatusChip from "../components/StatusChip.svelte";

  let { q }: { q: string } = $props();

  const admin = $derived(session.isAdmin);
  const online = $derived(requests.info?.online ?? true);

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
      .acqSearch(text, 8, ctrl.signal)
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

  function submit(e: SubmitEvent) {
    e.preventDefault();
    const text = query.trim();
    router.go(text ? `/requests?q=${encodeURIComponent(text)}` : "/requests");
  }

  // Lists
  let mine = $state<AcqRequest[] | null>(null);
  let pending = $state<AcqRequest[]>([]);
  let monitored = $state<MonitoredArtist[] | null>(null);
  let wanted = $state<WantedAlbum[] | null>(null);
  let failed = $state(false);

  async function reload() {
    try {
      const [a, mo, w, p] = await Promise.all([
        api.requests(),
        api.monitored(),
        api.wanted(),
        admin ? api.requests({ scope: "all", status: "pending" }) : Promise.resolve([] as AcqRequest[]),
      ]);
      mine = a;
      monitored = mo;
      wanted = w;
      pending = p;
      failed = false;
    } catch {
      failed = true;
    }
    requests.loadInfo();
  }
  $effect(() => {
    reload();
  });

  const dateFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium" }));

  const statusText: Record<RequestStatus, () => string> = {
    pending: () => m.req_s_pending(),
    approved: () => m.req_s_approved(),
    rejected: () => m.req_s_rejected(),
    cancelled: () => m.req_s_cancelled(),
  };
  const statusTone: Record<RequestStatus, "ok" | "info" | "wait" | "muted"> = {
    pending: "wait",
    approved: "info",
    rejected: "muted",
    cancelled: "muted",
  };

  async function guarded(fn: () => Promise<unknown>) {
    try {
      await fn();
    } catch (e) {
      toast.show(requests.errorText(e));
    }
    await reload();
  }

  const cancel = (r: AcqRequest) => guarded(() => api.cancelRequest(r.id));
  const approve = (r: AcqRequest) => guarded(() => api.approveRequest(r.id));
  let rejecting = $state<number | null>(null);
  let reason = $state("");
  async function reject(r: AcqRequest) {
    await guarded(() => api.rejectRequest(r.id, reason.trim()));
    rejecting = null;
    reason = "";
  }
  const removeWanted = (w: WantedAlbum) => guarded(() => api.removeWanted(w.mbid));
  const removeMonitored = (a: MonitoredArtist) => guarded(() => api.removeMonitored(a.mbid));
  const toggleNew = (a: MonitoredArtist) => guarded(() => api.setMonitorNew(a.mbid, !a.monitorNew));

  // Asking to monitor an artist from a search result.
  async function monitorArtist(hit: AcqSearch["artists"][number]) {
    const req = await requests.submit("artist", hit.mbid, hit.name);
    if (!req) return;
    if (req.status === "approved") hit.monitored = true;
    else hit.requested = true;
    reload();
  }

  function markAlbum(a: AcqSearch["albums"][number], status: "wanted" | "requested") {
    a.status = status;
    reload();
  }
</script>

<div class="page">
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
                  <button type="button" class="btn btn-quiet" onclick={() => monitorArtist(hit)}>{admin ? m.req_monitor() : m.req_monitor_request()}</button>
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

  {#if failed}
    <p class="muted">
      {m.load_error()}
      <button type="button" class="btn btn-secondary" onclick={reload}>{m.retry()}</button>
    </p>
  {/if}

  {#if admin}
    <section aria-labelledby="req-approvals">
      <h2 class="section-title" id="req-approvals">
        {m.req_approvals()}
        {#if pending.length}<span class="count num" aria-label={String(pending.length)}>{pending.length}</span>{/if}
      </h2>
      {#if pending.length}
        <ul class="card rows">
          {#each pending as r (r.id)}
            <li class="row">
              {@render thumb(r)}
              <div class="main">
                <span class="title">{r.title}</span>
                <span class="meta">
                  {r.kind === "album" ? `${r.artist} · ` : ""}{m.req_by({ name: r.user.name })} · {ago(r.createdAt, prefs.locale)}
                </span>
                {#if rejecting === r.id}
                  <form class="reason" onsubmit={(e) => { e.preventDefault(); reject(r); }}>
                    <label class="visually-hidden" for={`reason-${r.id}`}>{m.req_reject_reason()}</label>
                    <input id={`reason-${r.id}`} bind:value={reason} placeholder={m.req_reject_reason()} maxlength="500" />
                    <button type="submit" class="btn btn-secondary">{m.req_reject_confirm()}</button>
                    <button type="button" class="btn btn-quiet" onclick={() => (rejecting = null)}>{m.cancel()}</button>
                  </form>
                {/if}
              </div>
              {#if rejecting !== r.id}
                <div class="side">
                  <button type="button" class="btn btn-primary" onclick={() => approve(r)}>{m.req_approve()}</button>
                  <button type="button" class="btn btn-secondary" onclick={() => { rejecting = r.id; reason = ""; }}>{m.req_reject()}</button>
                </div>
              {/if}
            </li>
          {/each}
        </ul>
      {:else}
        <p class="muted">{m.req_approvals_empty()}</p>
      {/if}
    </section>
  {/if}

  <section aria-labelledby="req-mine">
    <h2 class="section-title" id="req-mine">{m.req_mine()}</h2>
    {#if mine === null}
      <div class="card rows" aria-hidden="true"><div class="row"><span class="sk-line"></span></div></div>
    {:else if mine.length}
      <ul class="card rows">
        {#each mine as r (r.id)}
          <li class="row">
            {@render thumb(r)}
            <div class="main">
              <span class="title">{r.title}</span>
              <span class="meta">
                {r.kind === "album" ? `${r.artist} · ` : `${m.req_kind_artist()} · `}{dateFmt.format(new Date(r.createdAt))}{r.decidedBy && r.status !== "pending" ? ` · ${m.req_by({ name: r.decidedBy.name })}` : ""}
              </span>
              {#if r.note}<span class="meta quote">{m.req_note({ note: r.note })}</span>{/if}
            </div>
            <div class="side">
              <StatusChip tone={statusTone[r.status]} label={statusText[r.status]()} />
              {#if r.status === "pending"}
                <button type="button" class="btn btn-quiet" onclick={() => cancel(r)}>{m.req_cancel()}</button>
              {/if}
            </div>
          </li>
        {/each}
      </ul>
    {:else}
      <p class="muted">{m.req_mine_empty()}</p>
    {/if}
  </section>

  <div class="two">
    <section aria-labelledby="req-monitored">
      <h2 class="section-title" id="req-monitored">{m.req_monitored()}</h2>
      {#if monitored?.length}
        <ul class="card rows">
          {#each monitored as a (a.mbid)}
            <li class="row">
              <NameTile name={a.name} size="48px" />
              <div class="main">
                <a class="title" href={a.libraryId !== null ? `/artists/${a.libraryId}` : `/requests/artist/${a.mbid}`}>{a.name}</a>
                {#if a.addedBy}<span class="meta">{m.req_by({ name: a.addedBy.name })}</span>{/if}
              </div>
              <div class="side">
                {#if admin}
                  <button
                    type="button"
                    class="btn btn-toggle"
                    aria-pressed={a.monitorNew}
                    aria-label={m.req_monitored_new_aria({ name: a.name })}
                    onclick={() => toggleNew(a)}>{m.req_monitored_new()}</button
                  >
                  <button type="button" class="btn btn-quiet" aria-label={m.req_remove_aria({ name: a.name })} onclick={() => removeMonitored(a)}>{m.req_remove()}</button>
                {:else if a.monitorNew}
                  <StatusChip tone="info" label={m.req_monitored_new()} />
                {/if}
              </div>
            </li>
          {/each}
        </ul>
        <p class="muted hint">{m.req_monitored_hint()}</p>
      {:else if monitored}
        <p class="muted">{m.req_monitored_empty()}</p>
      {/if}
    </section>

    <section aria-labelledby="req-wanted">
      <h2 class="section-title" id="req-wanted">{m.req_wanted()}</h2>
      {#if wanted?.length}
        <ul class="card rows">
          {#each wanted as w (w.mbid)}
            <li class="row">
              <Cover albumId={w.mbid.charCodeAt(0) + w.mbid.charCodeAt(1)} hasCover={online} src={releaseCoverUrl(w.mbid)} size="48px" radius="12px" />
              <div class="main">
                <span class="title">{w.title}</span>
                <span class="meta">{[w.artist, w.year, w.requestedBy ? m.req_by({ name: w.requestedBy.name }) : ""].filter(Boolean).join(" · ")}</span>
              </div>
              <div class="side">
                <StatusChip tone="info" label={m.req_status_wanted()} />
                {#if admin}
                  <button type="button" class="btn btn-quiet" aria-label={m.req_remove_aria({ name: w.title })} onclick={() => removeWanted(w)}>{m.req_remove()}</button>
                {/if}
              </div>
            </li>
          {/each}
        </ul>
        <p class="muted hint">{m.req_wanted_hint()}</p>
      {:else if wanted}
        <p class="muted">{m.req_wanted_empty()}</p>
      {/if}
    </section>
  </div>
</div>

{#snippet thumb(r: AcqRequest)}
  {#if r.kind === "album" && r.releaseGroupMbid}
    <Cover albumId={r.id} hasCover={online} src={releaseCoverUrl(r.releaseGroupMbid)} size="48px" radius="12px" />
  {:else}
    <NameTile name={r.title} size="48px" />
  {/if}
{/snippet}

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
    border-radius: 26px;
    background: var(--fj-surface);
  }
  .search .btn {
    height: 52px;
    border-radius: 26px;
    padding: 0 26px;
  }
  .note {
    background: var(--fj-tint);
    padding: 12px 16px;
    border-radius: 14px;
    font-size: 14px;
    max-width: 720px;
    margin: 16px 0 0;
  }
  section {
    margin-top: 36px;
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  section p {
    margin: 0;
  }
  .section-title {
    display: flex;
    align-items: center;
    gap: 10px;
  }
  .count {
    min-width: 26px;
    height: 26px;
    padding: 0 8px;
    border-radius: 13px;
    background: var(--fj-block);
    color: var(--fj-on-block);
    font-size: 14px;
    font-weight: 700;
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }
  .two {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 0 32px;
    align-items: start;
  }
  .rows {
    list-style: none;
    margin: 0;
    padding: 6px 8px;
  }
  .row {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto;
    align-items: center;
    gap: 6px 14px;
    padding: 10px 8px;
    min-height: 68px;
  }
  .row + .row {
    border-top: 1px solid var(--fj-line);
  }
  .main {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .title {
    font-weight: 600;
    font-size: 16px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  a.title:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .meta {
    color: var(--fj-muted);
    font-size: 14px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .meta.quote {
    font-style: italic;
    white-space: normal;
  }
  .side {
    display: flex;
    align-items: center;
    justify-content: flex-end;
    flex-wrap: wrap;
    gap: 8px;
  }
  .chip-link {
    display: inline-flex;
  }
  .btn-quiet {
    background: transparent;
    color: var(--fj-text);
    padding: 0 14px;
  }
  .btn-quiet:hover {
    background: var(--fj-bg);
  }
  .btn-toggle {
    background: transparent;
    color: var(--fj-muted);
    box-shadow: inset 0 0 0 1px var(--fj-line);
    height: 36px;
    padding: 0 14px;
    font-size: 14px;
    border: 0;
  }
  .btn-toggle[aria-pressed="true"] {
    background: var(--fj-tint);
    color: var(--fj-text);
    box-shadow: inset 0 0 0 2px var(--fj-text);
  }
  .hint {
    font-size: 13px;
  }
  .reason {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin-top: 8px;
  }
  .reason input {
    flex: 1 1 200px;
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
  .sk-line {
    height: 14px;
    border-radius: 7px;
    background: var(--fj-track);
    display: block;
    width: 80%;
  }
  .sk-line.short {
    width: 50%;
  }

  @media (max-width: 1000px) {
    .two {
      grid-template-columns: minmax(0, 1fr);
    }
  }
  @media (max-width: 720px) {
    .search .btn {
      padding: 0 20px;
    }
    .row {
      grid-template-columns: auto minmax(0, 1fr);
    }
    .side {
      grid-column: 2;
      justify-content: flex-start;
    }
  }
</style>
