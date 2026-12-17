<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import {
    api,
    ApiError,
    releaseCoverUrl,
    type AcqRequest,
    type AcqSearch,
    type Arrival,
    type Download,
    type ImportItem,
    type MonitoredArtist,
    type ReleaseEvent,
    type ReleaseList,
    type RequestStatus,
    type WantedAlbum,
  } from "../lib/api";
  import { downloadStatusText, etaText, importErrorText, importSummaryParts, isLive, wantedChip } from "../lib/downloads";
  import { ago, fileSize } from "../lib/format";
  import { prefs } from "../lib/prefs.svelte";
  import { requests } from "../lib/requests.svelte";
  import { router } from "../lib/router.svelte";
  import { session } from "../lib/session.svelte";
  import { toast } from "../lib/toast.svelte";
  import Cover from "../components/Cover.svelte";
  import Icon from "../components/Icon.svelte";
  import ImportReview from "../components/ImportReview.svelte";
  import NameTile from "../components/NameTile.svelte";
  import ReleaseCard from "../components/ReleaseCard.svelte";
  import ReleaseSearchDialog from "../components/ReleaseSearchDialog.svelte";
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
  let downloads = $state<Download[]>([]);
  let imports = $state<ImportItem[]>([]);
  let arrivals = $state<Arrival[]>([]);
  let releases = $state<ReleaseList>({ upcoming: [], recent: [] });
  let failed = $state(false);

  async function reload() {
    try {
      const [a, mo, w, p, d, im, ar, rl] = await Promise.all([
        api.requests(),
        api.monitored(),
        api.wanted(),
        admin ? api.requests({ scope: "all", status: "pending" }) : Promise.resolve([] as AcqRequest[]),
        api.downloads().catch(() => [] as Download[]),
        admin ? api.imports().catch(() => [] as ImportItem[]) : Promise.resolve([] as ImportItem[]),
        api.arrivals().catch(() => [] as Arrival[]),
        api.releases().catch(() => ({ upcoming: [], recent: [] }) as ReleaseList),
      ]);
      mine = a;
      monitored = mo;
      wanted = w;
      pending = p;
      downloads = d;
      imports = im;
      arrivals = ar;
      releases = rl;
      failed = false;
    } catch {
      failed = true;
    }
    requests.loadInfo();
  }
  $effect(() => {
    reload();
  });

  // While something is being searched or downloaded, look again every few seconds.
  const busy = $derived(!!wanted?.some((w) => w.status === "searching" || (w.download && (isLive(w.download) || w.download.status === "completed" || w.download.status === "importing"))));
  $effect(() => {
    if (!busy) return;
    const timer = setInterval(() => {
      if (!document.hidden) reload();
    }, 4000);
    return () => clearInterval(timer);
  });

  const wantedByMbid = $derived(new Map((wanted ?? []).map((w) => [w.mbid, w])));
  const configured = $derived(requests.info?.downloadsConfigured ?? true);

  // Manual search and cancelling (admin)
  let searchFor = $state<WantedAlbum | null>(null);
  let confirmCancel = $state<string | null>(null);
  const cancelDownload = (id: number) =>
    guarded(async () => {
      await api.cancelDownload(id, true);
      confirmCancel = null;
    });
  const retry = (w: WantedAlbum) => guarded(() => api.retryWanted(w.mbid, true));
  const grabbed = () => {
    searchFor = null;
    reload();
  };
  const percent = (f: number) => Math.round(f * 100);
  const speedText = (bytes: number) => (bytes > 0 ? `${fileSize(bytes, prefs.locale)}/s` : "");

  const activityTone = (d: Download): "ok" | "info" | "wait" | "muted" => {
    switch (d.status) {
      case "failed":
        return "muted";
      case "completed":
      case "imported":
        return "ok";
      case "import_blocked":
        return admin ? "info" : "wait";
      default:
        return "wait";
    }
  };

  const dateFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium" }));
  // A release date may be partial ("2027" or "2027-03"): show what MusicBrainz knows.
  function releaseDate(d: string): string {
    const parts = d.split("-").map(Number);
    if (parts.length >= 3) return dateFmt.format(new Date(parts[0], parts[1] - 1, parts[2]));
    if (parts.length === 2) return new Intl.DateTimeFormat(prefs.locale, { month: "long", year: "numeric" }).format(new Date(parts[0], parts[1] - 1, 1));
    return d;
  }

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

  {#if arrivals.length}
    <section aria-labelledby="req-arrivals">
      <h2 class="section-title" id="req-arrivals">{m.req_arrivals_title()}</h2>
      <ul class="card rows">
        {#each arrivals as a (a.mbid)}
          <li class="row">
            <a class="cover-link" href={`/albums/${a.library.id}`} tabindex="-1" aria-hidden="true">
              <Cover albumId={a.library.id} hasCover={a.library.hasCover} rev={a.library.coverRev} size="48px" radius="12px" />
            </a>
            <div class="main">
              <a class="title" href={`/albums/${a.library.id}`}>{a.title}</a>
              <span class="meta">{[a.artist, m.req_arrival_when({ when: ago(a.importedAt, prefs.locale) })].join(" · ")}</span>
            </div>
            <div class="side"><StatusChip tone="ok" label={m.req_in_library()} /></div>
          </li>
        {/each}
      </ul>
      <p class="muted hint">{m.req_arrivals_hint()}</p>
    </section>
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
              {#if r.status === "approved" && r.kind === "album" && r.releaseGroupMbid && wantedByMbid.get(r.releaseGroupMbid)}
                {@const chip = wantedChip(wantedByMbid.get(r.releaseGroupMbid)!, admin)}
                <StatusChip tone={chip.tone} label={chip.label} />
              {:else}
                <StatusChip tone={statusTone[r.status]} label={statusText[r.status]()} />
              {/if}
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

  <section aria-labelledby="req-wanted">
    <h2 class="section-title" id="req-wanted">{m.req_wanted()}</h2>
    {#if admin && !configured && wanted?.length}
      <p class="note">{m.dl_setup_hint()} <a class="link" href="/settings/downloads">{m.dl_setup_link()}</a></p>
    {/if}
    {#if wanted?.length}
      <ul class="card rows">
        {#each wanted as w (w.mbid)}
          {@const chip = wantedChip(w, admin)}
          {@const d = w.download}
          <li class="row wrow">
            <Cover albumId={w.mbid.charCodeAt(0) + w.mbid.charCodeAt(1)} hasCover={online} src={releaseCoverUrl(w.mbid)} size="48px" radius="12px" />
            <div class="main">
              <span class="title">{w.title}</span>
              <span class="meta">{[w.artist, w.year, w.upgrade ? m.req_upgrade_tag() : "", w.requestedBy ? m.req_by({ name: w.requestedBy.name }) : ""].filter(Boolean).join(" · ")}</span>
              {#if d && (d.status === "downloading" || d.status === "queued")}
                <div class="bar" role="progressbar" aria-label={m.dl_progress_aria({ title: w.title })} aria-valuemin="0" aria-valuemax="100" aria-valuenow={percent(d.progress)}>
                  <span style:width="{percent(d.progress)}%"></span>
                </div>
                <span class="meta small">{[d.formatLabel, speedText(d.speed), d.eta > 0 ? m.dl_eta({ time: etaText(d.eta) }) : ""].filter(Boolean).join(" · ")}</span>
              {:else if d && d.status === "completed"}
                <span class="meta small">{[d.formatLabel, m.dl_waiting_import()].filter(Boolean).join(" · ")}</span>
              {:else if d && d.status === "importing"}
                <span class="meta small">{[d.formatLabel, m.dl_s_importing()].filter(Boolean).join(" · ")}</span>
              {:else if d && d.status === "import_blocked"}
                <span class="meta small">{[d.formatLabel, admin ? m.dl_s_import_blocked() : m.dl_s_importing()].filter(Boolean).join(" · ")}</span>
              {:else if w.status === "wanted" && w.nextSearchAt && w.attempts > 0}
                <span class="meta small">{m.dl_next_search({ when: ago(w.nextSearchAt, prefs.locale) })}</span>
              {:else if w.status === "failed"}
                <span class="meta small">{w.detail === "cancelled" ? m.dl_reason_cancelled() : m.dl_reason_failed()}</span>
              {/if}
              {#if confirmCancel === w.mbid && d}
                <div class="confirm">
                  <span>{m.dl_cancel_confirm()}</span>
                  <button type="button" class="btn btn-secondary" onclick={() => cancelDownload(d.id)}>{m.dl_cancel_confirm_yes()}</button>
                  <button type="button" class="btn btn-quiet" onclick={() => (confirmCancel = null)}>{m.cancel()}</button>
                </div>
              {/if}
            </div>
            <div class="side">
              <StatusChip tone={chip.tone} label={chip.label} />
              {#if admin}
                {#if d && (d.status === "downloading" || d.status === "queued")}
                  <button type="button" class="btn btn-quiet" aria-label={m.dl_cancel_aria({ title: w.title })} onclick={() => (confirmCancel = w.mbid)}>{m.dl_cancel()}</button>
                {:else if w.status === "failed"}
                  <button type="button" class="btn btn-secondary" aria-label={m.dl_retry_aria({ title: w.title })} onclick={() => retry(w)}>{m.dl_retry()}</button>
                {/if}
                {#if !d || d.status === "failed"}
                  <button type="button" class="btn btn-secondary" aria-label={m.dl_manual_search_aria({ title: w.title })} onclick={() => (searchFor = w)}>{m.dl_manual_search()}</button>
                {/if}
                <button type="button" class="btn btn-quiet" aria-label={m.req_remove_aria({ name: w.title })} onclick={() => removeWanted(w)}>{m.req_remove()}</button>
              {/if}
            </div>
          </li>
        {/each}
      </ul>
    {:else if wanted}
      <p class="muted">{m.req_wanted_empty()}</p>
    {/if}
  </section>

  {#if admin && imports.length}
    <ImportReview items={imports} {online} onchange={reload} />
  {/if}

  {#if downloads.length}
    <section aria-labelledby="req-activity">
      <h2 class="section-title" id="req-activity">{m.dl_activity()}</h2>
      <ul class="card rows">
        {#each downloads as d (d.id)}
          <li class="row act">
            <div class="main">
              <span class="title">{d.album}</span>
              <span class="meta">{[d.artist, d.formatLabel, d.size > 0 ? fileSize(d.size, prefs.locale) : "", admin && d.client ? m.dl_via({ client: d.client }) : ""].filter(Boolean).join(" · ")}</span>
              {#if admin && d.title}<span class="meta rel">{d.title}{d.indexer ? ` · ${d.indexer}` : ""}</span>{/if}
              {#if isLive(d)}
                <div class="bar" role="progressbar" aria-label={m.dl_progress_aria({ title: d.album })} aria-valuemin="0" aria-valuemax="100" aria-valuenow={percent(d.progress)}>
                  <span style:width="{percent(d.progress)}%"></span>
                </div>
                <span class="meta small">{[`${percent(d.progress)} %`, speedText(d.speed), d.eta > 0 ? m.dl_eta({ time: etaText(d.eta) }) : ""].filter(Boolean).join(" · ")}</span>
              {:else if d.status === "failed" && admin && d.error}
                <span class="meta small err">{d.error === "cancelled" ? m.dl_reason_cancelled() : d.error}</span>
              {:else if d.status === "completed" && admin && d.error}
                <span class="meta small err">{importErrorText(d.error)}</span>
              {:else if d.status === "imported" && admin && importSummaryParts(d.summary).length}
                <span class="meta small wrap">{[d.completedAt ? ago(d.completedAt, prefs.locale) : ago(d.updatedAt, prefs.locale), ...importSummaryParts(d.summary)].join(" · ")}</span>
              {:else}
                <span class="meta small">{d.completedAt ? ago(d.completedAt, prefs.locale) : ago(d.updatedAt, prefs.locale)}</span>
              {/if}
            </div>
            <div class="side">
              <StatusChip tone={activityTone(d)} label={d.status === "downloading" ? m.dl_s_downloading({ percent: String(percent(d.progress)) }) : d.status === "import_blocked" && !admin ? m.dl_s_importing() : downloadStatusText[d.status]()} />
            </div>
          </li>
        {/each}
      </ul>
    </section>
  {/if}

  {#if releases.upcoming.length}
    <section aria-labelledby="req-upcoming">
      <h2 class="section-title" id="req-upcoming">{m.req_upcoming_title()}</h2>
      <ul class="card rows">
        {#each releases.upcoming as r (r.mbid)}
          {@render release(r)}
        {/each}
      </ul>
      <p class="muted hint">{m.req_upcoming_hint()}</p>
    </section>
  {/if}

  {#if releases.recent.length}
    <section aria-labelledby="req-new">
      <h2 class="section-title" id="req-new">{m.req_new_title()}</h2>
      <ul class="card rows">
        {#each releases.recent as r (r.mbid)}
          {@render release(r)}
        {/each}
      </ul>
      <p class="muted hint">{m.req_new_hint()}</p>
    </section>
  {/if}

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
</div>

{#if searchFor}
  <ReleaseSearchDialog
    mbid={searchFor.mbid}
    title={searchFor.title}
    artist={searchFor.artist}
    profileId={searchFor.profileId}
    onclose={() => (searchFor = null)}
    ongrabbed={grabbed}
  />
{/if}

{#snippet release(r: ReleaseEvent)}
  <li class="row">
    {#if r.library}
      <a class="cover-link" href={`/albums/${r.library.id}`} tabindex="-1" aria-hidden="true">
        <Cover albumId={r.library.id} hasCover={r.library.hasCover} rev={r.library.coverRev} size="48px" radius="12px" />
      </a>
    {:else}
      <Cover albumId={r.mbid.charCodeAt(0) + r.mbid.charCodeAt(1)} hasCover={online} src={releaseCoverUrl(r.mbid)} size="48px" radius="12px" />
    {/if}
    <div class="main">
      {#if r.library}
        <a class="title" href={`/albums/${r.library.id}`}>{r.title}</a>
      {:else}
        <span class="title">{r.title}</span>
      {/if}
      <span class="meta">{[r.artist, r.primaryType, releaseDate(r.firstReleaseDate)].filter(Boolean).join(" · ")}</span>
      {#if !r.upcoming}<span class="meta small">{m.req_new_found({ when: ago(r.detectedAt, prefs.locale) })}</span>{/if}
    </div>
    <div class="side">
      {#if r.status === "library"}
        <StatusChip tone="ok" label={m.req_in_library()} />
      {:else if r.status === "wanted"}
        <StatusChip tone="info" label={r.autoWanted ? m.req_new_auto() : m.req_status_wanted()} />
      {:else if r.status === "requested"}
        <StatusChip tone="wait" label={m.req_status_requested()} />
      {:else if r.upcoming}
        <StatusChip tone="muted" label={m.req_upcoming_chip({ date: releaseDate(r.firstReleaseDate) })} />
      {/if}
    </div>
  </li>
{/snippet}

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
  .cover-link {
    display: block;
    line-height: 0;
    flex-shrink: 0;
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
  .meta.small {
    font-size: 13px;
  }
  .meta.rel {
    font-size: 13px;
  }
  .meta.wrap {
    white-space: normal;
  }
  .meta.err {
    color: var(--fj-text);
    font-weight: 600;
  }
  .link {
    font-weight: 600;
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .bar {
    height: 8px;
    border-radius: 4px;
    background: var(--fj-track);
    overflow: hidden;
    margin: 6px 0 2px;
    max-width: 420px;
  }
  .bar span {
    display: block;
    height: 100%;
    border-radius: 4px;
    background: var(--fj-block);
    transition: width 0.6s ease;
  }
  .confirm {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 10px;
    margin-top: 8px;
    font-size: 14px;
    font-weight: 600;
  }
  .row.act {
    grid-template-columns: minmax(0, 1fr) auto;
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
    .row.act {
      grid-template-columns: minmax(0, 1fr);
    }
    .row.act .side {
      grid-column: 1;
    }
  }
</style>
