<script lang="ts">
  // Admin: review queue of album covers that are not clean. The background
  // job only flags; every change is made here by an explicit action.
  import Select from "./Select.svelte";
  import { m } from "../lib/paraglide/messages.js";
  import { api, coverSrcset, coverUrl, type CoverCheckQuery, type CoverCheckStatus, type CoverFlag, type CoverIssue, type CoverIssueCode } from "../lib/api";
  import { covers } from "../lib/covers.svelte";
  import { number } from "../lib/format";
  import { prefs } from "../lib/prefs.svelte";
  import { toast } from "../lib/toast.svelte";
  import CoverLightbox from "./CoverLightbox.svelte";
  import CoverPicker from "./CoverPicker.svelte";
  import LoadMore from "./LoadMore.svelte";
  import RetouchDialog from "./RetouchDialog.svelte";

  const PAGE = 50;
  const MIN_SIZES = [300, 500, 800, 1000, 1400];
  const CODES: CoverIssueCode[] = ["low_resolution", "upscaled", "jpeg_quality", "blocky", "not_square", "border", "skewed", "uneven_edges", "parental_advisory", "explicit_edition"];

  type Tab = CoverCheckQuery["status"];

  let status = $state<CoverCheckStatus | null>(null);
  let items = $state<CoverFlag[]>([]);
  let total = $state(0);
  let loading = $state(false);
  let loadFailed = $state(false);
  let ended = $state(false);
  let busyId = $state<number | null>(null);
  let tab = $state<Tab>("flagged");
  let severity = $state<"problem" | "hint" | undefined>(undefined);
  let issue = $state<CoverIssueCode | undefined>(undefined);
  let previewing = $state<CoverFlag | null>(null);
  let picking = $state<CoverFlag | null>(null);
  let retouching = $state<CoverFlag | null>(null);
  // Bumped to drop answers of an older list request.
  let generation = 0;

  const dateFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium", timeStyle: "short" }));
  const decimal = $derived(new Intl.NumberFormat(prefs.locale, { maximumFractionDigits: 1 }));
  const n = (v: number) => number(v, prefs.locale);

  // Poll the status: every 2 s while a check runs, slowly otherwise.
  $effect(() => {
    let timer: ReturnType<typeof setTimeout>;
    let stopped = false;
    let wasRunning = false;
    let first = true;
    const poll = async () => {
      try {
        const s = await api.coverCheckStatus();
        status = s;
        if (first || (wasRunning && !s.running)) reload();
        first = false;
        wasRunning = s.running;
      } catch {
        if (first) {
          first = false;
          loadFailed = true;
        }
      }
      if (!stopped) timer = setTimeout(poll, status?.running ? 2000 : 10000);
    };
    poll();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  });

  const query = (): CoverCheckQuery => ({ status: tab, severity: tab === "flagged" ? severity : undefined, issue: tab === "flagged" ? issue : undefined });

  function reload() {
    generation++;
    items = [];
    total = 0;
    ended = false;
    loadFailed = false;
    loading = false;
    more();
  }

  async function more() {
    if (loading || ended) return;
    loading = true;
    const gen = generation;
    try {
      const page = await api.coverCheckAlbums(query(), items.length, PAGE);
      if (gen !== generation) return;
      items = [...items, ...page.items];
      total = page.total;
      ended = page.items.length < PAGE || items.length >= page.total;
    } catch {
      if (gen === generation) {
        loadFailed = true;
        ended = true;
      }
    } finally {
      if (gen === generation) loading = false;
    }
  }

  const refreshStatus = () => api.coverCheckStatus().then((s) => (status = s)).catch(() => {});

  function setTab(t: Tab) {
    if (tab === t) return;
    tab = t;
    reload();
  }
  function setSeverity(s: "problem" | "hint" | undefined) {
    if (severity === s) return;
    severity = s;
    reload();
  }
  function toggleIssue(code: CoverIssueCode) {
    issue = issue === code ? undefined : code;
    reload();
  }

  const fits = (f: CoverFlag) => f.status === tab && (tab !== "flagged" || ((!severity || f.severity === severity) && (!issue || f.issues.some((i) => i.code === issue))));

  /** Show a changed flag in place, or drop the row when it no longer belongs in this list. */
  function applyFlag(f: CoverFlag) {
    const i = items.findIndex((x) => x.albumId === f.albumId);
    if (i < 0) return;
    if (fits(f)) {
      items[i] = f;
    } else {
      items.splice(i, 1);
      total = Math.max(0, total - 1);
    }
    refreshStatus();
  }

  async function act(f: CoverFlag, call: () => Promise<CoverFlag>, done: (r: CoverFlag) => string) {
    if (busyId !== null) return;
    busyId = f.albumId;
    try {
      const r = await call();
      applyFlag(r);
      toast.show(done(r));
    } catch {
      toast.show(m.cc_err());
    } finally {
      busyId = null;
    }
  }
  const recheck = (f: CoverFlag) => act(f, () => api.recheckCover(f.albumId), (r) => (r.status === "ok" ? m.cc_rechecked_ok() : m.cc_rechecked()));
  const ignore = (f: CoverFlag) => act(f, () => api.ignoreCover(f.albumId), () => m.cc_ignored_toast());
  const unignore = (f: CoverFlag) => act(f, () => api.unignoreCover(f.albumId), () => m.cc_unignored_toast());

  /** The cover changed in a dialog: show the new one right away, then check it again. */
  async function changed(albumId: number, rev: number) {
    covers.set(albumId, rev);
    const f = items.find((x) => x.albumId === albumId);
    if (!f) return;
    busyId = albumId;
    try {
      applyFlag(await api.recheckCover(albumId));
    } catch {
      toast.show(m.cc_err());
    } finally {
      busyId = null;
    }
  }

  async function run() {
    await api.startCoverCheck().catch(() => {});
    status = await api.coverCheckStatus().catch(() => status);
  }

  async function setMinSize(value: string) {
    const v = Number(value);
    try {
      const r = await api.setCoverCheckMinSize(v);
      if (status) status = { ...status, settings: { minSize: r.minSize } };
      toast.show(m.saved());
    } catch {
      toast.show(m.cc_err());
      refreshStatus();
      return;
    }
    // The threshold changed, so re-check; a 409 (already running) is fine.
    await run();
  }

  const minSizes = $derived(status && !MIN_SIZES.includes(status.settings.minSize) ? [...MIN_SIZES, status.settings.minSize].sort((a, b) => a - b) : MIN_SIZES);

  const sideText = (sides?: CoverIssue["sides"]) =>
    (sides ?? []).map((s) => ({ top: m.cc_side_top, right: m.cc_side_right, bottom: m.cc_side_bottom, left: m.cc_side_left })[s]()).join(", ");

  function issueText(i: CoverIssue): string {
    const v = i.value ?? 0;
    switch (i.code) {
      case "low_resolution":
        return m.cc_issue_low_resolution({ value: n(Math.round(v)) });
      case "upscaled":
        return m.cc_issue_upscaled({ value: n(Math.round(v)) });
      case "jpeg_quality":
        return m.cc_issue_jpeg_quality({ value: n(Math.round(v)) });
      case "blocky":
        return m.cc_issue_blocky();
      case "not_square":
        return m.cc_issue_not_square();
      case "border":
        return m.cc_issue_border({ sides: sideText(i.sides), value: decimal.format(v) });
      case "skewed":
        return m.cc_issue_skewed({ value: decimal.format(Math.abs(v)) });
      case "uneven_edges":
        return m.cc_issue_uneven_edges({ sides: sideText(i.sides) });
      case "parental_advisory":
        return m.cc_issue_parental_advisory();
      case "explicit_edition":
        return m.cc_issue_explicit_edition();
      default:
        return i.code;
    }
  }
  // Plain label of an issue code, for the filter chips (no values).
  const codeText = (code: CoverIssueCode) =>
    issueText({ code, severity: "hint", value: undefined, sides: undefined }).split(" · ")[0];

  const sourceText = { local: () => m.cc_source_local(), embedded: () => m.cc_source_embedded(), online: () => m.cc_source_online(), upload: () => m.cc_source_upload(), retouch: () => m.cc_source_retouch() };
  const meta = (f: CoverFlag) =>
    [f.width && f.height ? `${n(f.width)} × ${n(f.height)}` : "", f.format.toUpperCase(), sourceText[f.source]?.(), f.file].filter(Boolean).join(" · ");

  const canRetouch = (f: CoverFlag) => f.issues.some((i) => i.code === "parental_advisory") || !!status?.paDetection;

  const unchecked = $derived(status !== null && !status.running && status.counts.flagged + status.counts.ignored + status.counts.ok + status.counts.failed === 0);
  const pct = $derived(status && status.progress.queued ? Math.min(100, Math.round((status.progress.processed / status.progress.queued) * 100)) : 0);
  const chips = $derived(CODES.filter((c) => (status?.issues[c] ?? 0) > 0 || c === issue));
  const emptyText = $derived(tab === "ignored" ? m.cc_empty_ignored() : tab === "failed" ? m.cc_empty_failed() : unchecked ? m.cc_empty_unchecked() : m.cc_empty_clean());
</script>

<section class="card">
  <h2>{m.covercheck_section()}</h2>
  <p class="muted">{m.cc_intro()}</p>

  {#if status}
    <div class="stats">
      <div><strong class="num">{n(status.counts.problems)}</strong><span class="muted">{m.cc_stat_problems()}</span></div>
      <div><strong class="num">{n(status.counts.hints)}</strong><span class="muted">{m.cc_stat_hints()}</span></div>
      <div><strong class="num">{n(status.counts.ignored)}</strong><span class="muted">{m.cc_stat_ignored()}</span></div>
    </div>

    {#if status.running}
      {@const pr = status.progress}
      <div class="progress" role="progressbar" aria-label={m.covercheck_section()} aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct}>
        <span style:width={`${pct}%`}></span>
      </div>
      <p class="muted num" role="status">
        {m.cc_running({ done: n(pr.processed), total: n(pr.queued) })}{#if pr.current} · {pr.current}{/if}
      </p>
    {:else if status.progress.finishedAt}
      <p class="muted">{m.cc_last({ date: dateFmt.format(new Date(status.progress.finishedAt)) })}</p>
    {:else}
      <p class="muted">{m.cc_never_checked()}</p>
    {/if}
    {#if status.progress.error}<p class="note">{status.progress.error}</p>{/if}

    <div class="controls">
      <label class="size">
        <span>{m.cc_min_size()}</span>
        <Select
          value={String(status.settings.minSize)}
          onchange={setMinSize}
          label={m.cc_min_size()}
          options={minSizes.map((px) => ({ value: String(px), label: m.cc_min_size_px({ px: n(px) }) }))}
        />
      </label>
      <button type="button" class="btn btn-primary" disabled={status.running} onclick={run}>{m.cc_run()}</button>
    </div>
    {#if !status.paDetection}<p class="muted small">{m.cc_pa_needs_retouch()}</p>{/if}
  {:else if loadFailed}
    <p class="note" role="alert">{m.cc_load_failed()}</p>
  {/if}
</section>

{#if status}
  <section class="card list-card">
    <div class="filters">
      <div class="seg" role="group" aria-label={m.cc_filter_status()}>
        <button type="button" aria-pressed={tab === "flagged"} onclick={() => setTab("flagged")}>{m.cc_tab_open()} <span class="num">{n(status.counts.flagged)}</span></button>
        <button type="button" aria-pressed={tab === "ignored"} onclick={() => setTab("ignored")}>{m.cc_tab_ignored()} <span class="num">{n(status.counts.ignored)}</span></button>
        {#if status.counts.failed > 0 || tab === "failed"}
          <button type="button" aria-pressed={tab === "failed"} onclick={() => setTab("failed")}>{m.cc_tab_failed()} <span class="num">{n(status.counts.failed)}</span></button>
        {/if}
      </div>
      {#if tab === "flagged"}
        <div class="seg" role="group" aria-label={m.cc_filter_severity()}>
          <button type="button" aria-pressed={!severity} onclick={() => setSeverity(undefined)}>{m.cc_sev_all()}</button>
          <button type="button" aria-pressed={severity === "problem"} onclick={() => setSeverity("problem")}>{m.cc_sev_problem()}</button>
          <button type="button" aria-pressed={severity === "hint"} onclick={() => setSeverity("hint")}>{m.cc_sev_hint()}</button>
        </div>
      {/if}
    </div>
    {#if tab === "flagged" && chips.length > 0}
      <div class="chips" role="group" aria-label={m.cc_filter_issue()}>
        {#each chips as c (c)}
          <button type="button" class="chip filter" aria-pressed={issue === c} onclick={() => toggleIssue(c)}>
            {codeText(c)} <span class="num">{n(status.issues[c] ?? 0)}</span>
          </button>
        {/each}
      </div>
    {/if}

    {#if loadFailed && items.length === 0}
      <p class="note" role="alert">{m.cc_load_failed()}</p>
    {:else if items.length === 0 && !loading}
      <p class="muted empty">{emptyText}</p>
    {/if}

    <ul class="list">
      {#each items as f (f.albumId)}
        {@const rev = covers.rev(f.albumId, f.rev)}
        {@const busy = busyId !== null}
        <li class:busy={busyId === f.albumId}>
          <button type="button" class="thumb" aria-label={m.cc_preview({ title: f.title })} onclick={() => (previewing = f)}>
            <img src={coverUrl(f.albumId, 128, rev)} srcset={coverSrcset(f.albumId, rev)} sizes="(max-width: 420px) 88px, 128px" alt="" width="128" height="128" loading="lazy" decoding="async" />
          </button>
          <div class="body">
            <div class="who">
              <a href={`/albums/${f.albumId}`}><strong>{f.title}</strong></a>
              <a class="muted artist" href={`/artists/${f.artistId}`}>{f.artist}</a>
            </div>
            <p class="muted small num meta">{meta(f)}</p>
            {#if f.status === "failed"}
              <p class="small">{f.error}</p>
            {:else}
              <ul class="chips reasons">
                {#each f.issues as i (i.code)}
                  <li class="chip" class:problem={i.severity === "problem"} title={i.severity === "problem" ? m.cc_chip_problem() : m.cc_chip_hint()}>{issueText(i)}</li>
                {/each}
              </ul>
            {/if}
            <div class="acts">
              {#if f.status !== "failed"}
                <button type="button" class="btn btn-secondary" disabled={busy} aria-label={m.cc_action_for({ action: m.cc_find_better(), title: f.title })} onclick={() => (picking = f)}>{m.cc_find_better()}</button>
                {#if canRetouch(f)}
                  <button type="button" class="btn btn-quiet" disabled={busy} aria-label={m.cc_action_for({ action: m.cc_retouch(), title: f.title })} onclick={() => (retouching = f)}>{m.cc_retouch()}</button>
                {/if}
              {/if}
              <button type="button" class="btn btn-quiet" disabled={busy} aria-label={m.cc_action_for({ action: m.cc_recheck(), title: f.title })} onclick={() => recheck(f)}>{m.cc_recheck()}</button>
              {#if f.status === "ignored"}
                <button type="button" class="btn btn-quiet" disabled={busy} aria-label={m.cc_action_for({ action: m.cc_unignore(), title: f.title })} onclick={() => unignore(f)}>{m.cc_unignore()}</button>
              {:else if f.status === "flagged"}
                <button type="button" class="btn btn-quiet" disabled={busy} aria-label={m.cc_action_for({ action: m.cc_ignore(), title: f.title })} onclick={() => ignore(f)}>{m.cc_ignore()}</button>
              {/if}
            </div>
          </div>
        </li>
      {/each}
    </ul>
    {#if !ended}<LoadMore onvisible={more} />{/if}
    {#if total > items.length}
      <p class="muted num small">{m.cc_more({ shown: n(items.length), total: n(total) })}</p>
    {/if}
  </section>
{/if}

{#if previewing}
  {@const p = previewing}
  <CoverLightbox albumId={p.albumId} rev={covers.rev(p.albumId, p.rev) ?? p.rev} title={`${p.title} – ${p.artist}`} onclose={() => (previewing = null)} />
{/if}

{#if picking}
  {@const p = picking}
  <CoverPicker albumId={p.albumId} title={p.title} hasRelease={p.hasRelease} onclose={() => (picking = null)} onchanged={(c) => changed(p.albumId, c.coverRev)} />
{/if}

{#if retouching}
  {@const p = retouching}
  <RetouchDialog
    albumId={p.albumId}
    title={`${p.title} – ${p.artist}`}
    onclose={() => (retouching = null)}
    onchanged={(c) => c.kind === "applied" && changed(p.albumId, c.coverRev)}
  />
{/if}

<style>
  section {
    padding: 28px 32px;
    display: flex;
    flex-direction: column;
    gap: 20px;
  }
  h2 {
    font-size: 20px;
    font-weight: 600;
    letter-spacing: -0.01em;
  }
  p {
    margin: 0;
  }
  .small {
    font-size: 13px;
  }
  .note {
    background: var(--fj-tint);
    padding: 10px 14px;
    border-radius: 12px;
    font-size: 14px;
  }
  .stats {
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 12px;
  }
  .stats div {
    background: var(--fj-bg);
    border-radius: 18px;
    padding: 16px 18px;
    display: flex;
    flex-direction: column;
  }
  .stats strong {
    font-size: 28px;
    letter-spacing: -0.02em;
  }
  .progress {
    height: 8px;
    border-radius: 4px;
    background: var(--fj-track);
    overflow: hidden;
  }
  .progress span {
    display: block;
    height: 100%;
    border-radius: 4px;
    background: var(--fj-block);
    transition: width 0.4s ease;
  }
  .controls {
    display: flex;
    align-items: flex-end;
    justify-content: space-between;
    gap: 16px;
    flex-wrap: wrap;
  }
  .size {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-weight: 600;
    font-size: 14px;
  }
  .size :global(.fj-select) {
    width: 160px;
  }
  .btn-quiet {
    background: transparent;
    color: var(--fj-text);
  }
  .btn-quiet:hover:not(:disabled) {
    background: var(--fj-bg);
  }

  .list-card {
    gap: 16px;
  }
  .filters {
    display: flex;
    flex-wrap: wrap;
    gap: 12px;
    align-items: center;
    justify-content: space-between;
  }
  .seg {
    display: inline-flex;
    padding: 4px;
    gap: 2px;
    border-radius: 22px;
    background: var(--fj-bg);
    max-width: 100%;
  }
  .seg button {
    height: 36px;
    padding: 0 16px;
    border: 0;
    border-radius: 18px;
    background: transparent;
    color: var(--fj-muted);
    font-size: 14px;
    white-space: nowrap;
  }
  .seg button:hover {
    color: var(--fj-text);
  }
  .seg button[aria-pressed="true"] {
    background: var(--fj-surface);
    color: var(--fj-text);
    font-weight: 600;
    box-shadow: 0 0 0 1px var(--fj-line);
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .chip {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    min-height: 28px;
    padding: 2px 12px;
    border-radius: 14px;
    font-size: 13px;
    color: var(--fj-muted);
    box-shadow: 0 0 0 1px var(--fj-line);
    background: transparent;
    border: 0;
  }
  .chip.problem {
    color: var(--fj-text);
    font-weight: 600;
    background: var(--fj-tint);
    box-shadow: none;
  }
  .chip.problem::before {
    content: "";
    width: 7px;
    height: 7px;
    border-radius: 4px;
    background: var(--fj-block);
    flex-shrink: 0;
  }
  button.filter {
    height: 32px;
    color: var(--fj-text);
  }
  button.filter:hover {
    background: var(--fj-bg);
  }
  button.filter[aria-pressed="true"] {
    box-shadow: 0 0 0 2px var(--fj-text);
    font-weight: 600;
  }
  .empty {
    padding: 8px 0;
  }

  .list {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .list > li {
    display: grid;
    grid-template-columns: 128px minmax(0, 1fr);
    gap: 18px;
    padding: 16px 0;
    border-top: 1px solid var(--fj-line);
    content-visibility: auto;
    contain-intrinsic-size: auto 176px;
  }
  .list > li.busy {
    opacity: 0.6;
  }
  .thumb {
    width: 128px;
    height: 128px;
    padding: 0;
    border: 0;
    border-radius: var(--fj-radius-cover);
    overflow: hidden;
    background: var(--fj-track);
    cursor: zoom-in;
  }
  .thumb img {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }
  .body {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }
  .who {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .who strong,
  .artist {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .who a:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .meta {
    overflow-wrap: anywhere;
  }
  .reasons .chip {
    cursor: default;
  }
  .acts {
    display: flex;
    flex-wrap: wrap;
    gap: 6px 8px;
    margin-top: 4px;
  }
  .acts .btn {
    height: 36px;
    padding: 0 16px;
    font-size: 14px;
  }
  .acts .btn-secondary {
    border-width: 1.5px;
  }

  @media (max-width: 720px) {
    section {
      padding: 22px 18px;
    }
  }
  @media (max-width: 420px) {
    .list > li {
      grid-template-columns: 88px minmax(0, 1fr);
      gap: 12px;
    }
    .thumb {
      width: 88px;
      height: 88px;
    }
    .stats strong {
      font-size: 24px;
    }
    .stats div {
      padding: 12px 14px;
    }
    .size,
    .size :global(.fj-select),
    .controls .btn {
      width: 100%;
    }
    .acts .btn {
      padding: 0 12px;
    }
  }
</style>
