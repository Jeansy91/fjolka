<script lang="ts">
  // Admin: tidy up the library. A background scan builds a plan and changes
  // nothing; every change to a file is made here by an explicit click.
  import { m } from "../lib/paraglide/messages.js";
  import { api, ApiError, cleanupCategories, type CleanupCategory, type CleanupItem, type CleanupStatus } from "../lib/api";
  import { fileSize, number } from "../lib/format";
  import { prefs } from "../lib/prefs.svelte";
  import { toast } from "../lib/toast.svelte";
  import Icon from "./Icon.svelte";

  const PAGE = 50;
  type Filter = "open" | "ignored" | "applied" | "failed";

  let status = $state<CleanupStatus | null>(null);
  let category = $state<CleanupCategory>("rename");
  let filter = $state<Filter>("open");
  let items = $state<CleanupItem[]>([]);
  let total = $state(0);
  let loading = $state(false);
  let ended = $state(false);
  let selected = $state<Set<number>>(new Set());
  let checkCover = $state(false);
  let confirm = $state<{ ids: number[]; n: number } | null>(null);
  let confirmTrash = $state(false);
  let busy = $state(false);
  let generation = 0;

  const n = (v: number) => number(v, prefs.locale);
  const dateFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium", timeStyle: "short" }));
  const catLabel: Record<CleanupCategory, () => string> = {
    rename: () => m.cl_cat_rename(),
    fill: () => m.cl_cat_fill(),
    tags: () => m.cl_cat_tags(),
    containers: () => m.cl_cat_containers(),
    lyrics: () => m.cl_cat_lyrics(),
    cover: () => m.cl_cat_cover(),
    orphans: () => m.cl_cat_orphans(),
    folders: () => m.cl_cat_folders(),
  };
  const catHint: Record<CleanupCategory, () => string> = {
    rename: () => m.cl_cat_rename_hint(),
    fill: () => m.cl_cat_fill_hint(),
    tags: () => m.cl_cat_tags_hint(),
    containers: () => m.cl_cat_containers_hint(),
    lyrics: () => m.cl_cat_lyrics_hint(),
    cover: () => m.cl_cat_cover_hint(),
    orphans: () => m.cl_cat_orphans_hint(),
    folders: () => m.cl_cat_folders_hint(),
  };
  const filters: { id: Filter; label: () => string; status: string }[] = [
    { id: "open", label: () => m.cl_filter_open(), status: "" },
    { id: "ignored", label: () => m.cl_filter_ignored(), status: "ignored" },
    { id: "applied", label: () => m.cl_filter_applied(), status: "applied" },
    { id: "failed", label: () => m.cl_filter_failed(), status: "failed" },
  ];

  const running = $derived(status?.running ?? "");
  const scan = $derived(status?.scan);
  const scanning = $derived(scan?.status === "scanning");
  const counts = $derived(status?.counts);
  const libOk = $derived(status?.library === "ok");
  const pendingOf = (c: CleanupCategory) => counts?.[c]?.pending ?? 0;
  const failedOf = (c: CleanupCategory) => counts?.[c]?.failed ?? 0;
  const openN = $derived(pendingOf(category) + failedOf(category));
  const pct = (done: number, all: number) => (all > 0 ? Math.min(100, Math.round((done / all) * 100)) : 0);

  // Poll: quickly while something runs, slowly otherwise.
  $effect(() => {
    let timer: ReturnType<typeof setTimeout>;
    let stopped = false;
    let was = "";
    let first = true;
    const poll = async () => {
      try {
        const s = await api.cleanupStatus();
        const prev = was;
        status = s;
        was = s.running;
        if (first || (prev && !s.running)) reload();
        first = false;
      } catch {
        // keep the last state
      }
      if (!stopped) timer = setTimeout(poll, was ? 1200 : 6000);
    };
    poll();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  });

  function reload() {
    generation++;
    items = [];
    total = 0;
    ended = false;
    loading = false;
    selected = new Set();
    more();
  }

  async function more() {
    if (loading || ended) return;
    loading = true;
    const gen = generation;
    try {
      const f = filters.find((x) => x.id === filter)!;
      const page = await api.cleanupItems(category, f.status, items.length, PAGE);
      if (gen !== generation) return;
      items = [...items, ...page.items];
      total = page.total;
      ended = page.items.length < PAGE || items.length >= page.total;
    } catch {
      if (gen === generation) ended = true;
    } finally {
      if (gen === generation) loading = false;
    }
  }

  function pick(c: CleanupCategory) {
    category = c;
    filter = "open";
    confirm = null;
    reload();
  }
  function setFilter(f: Filter) {
    filter = f;
    confirm = null;
    reload();
  }

  const refresh = () => api.cleanupStatus().then((s) => (status = s)).catch(() => {});

  function fail(e: unknown) {
    if (e instanceof ApiError) {
      const code = e.code;
      if (code === "busy") return toast.show(m.cl_err_busy());
      if (code === "scan_running") return toast.show(m.cl_err_scan_running());
      if (code === "nothing_to_do") return toast.show(m.cl_err_nothing());
      if (code === "library_not_writable" || code === "library_not_found") return toast.show(m.cl_err_library());
    }
    toast.show(m.cl_err_generic());
  }

  async function run(fn: () => Promise<unknown>) {
    busy = true;
    try {
      await fn();
    } catch (e) {
      fail(e);
    } finally {
      busy = false;
      refresh();
    }
  }

  const startScan = () => run(() => api.cleanupScan(checkCover));
  const pause = () => run(() => api.cleanupPause());
  const resume = () => run(() => api.cleanupResume());
  const undo = () => run(() => api.cleanupUndo());
  const emptyTrash = () =>
    run(async () => {
      await api.cleanupEmptyTrash();
      confirmTrash = false;
    });

  function ask(ids: number[]) {
    confirm = { ids, n: ids.length || openN };
  }
  async function applyNow() {
    if (!confirm) return;
    const ids = confirm.ids;
    confirm = null;
    await run(() => api.cleanupApply(category, ids));
  }
  async function ignore(ids: number[], on: boolean) {
    await run(() => api.cleanupIgnore(ids, on));
    reload();
  }

  const selectable = $derived(items.filter((i) => i.status !== "applied"));
  const allOnPage = $derived(selectable.length > 0 && selectable.every((i) => selected.has(i.id)));
  function toggle(id: number) {
    const s = new Set(selected);
    if (s.has(id)) s.delete(id);
    else s.add(id);
    selected = s;
  }
  const toggleAll = () => (selected = allOnPage ? new Set() : new Set(selectable.map((i) => i.id)));

  // Texts for the details of an item.
  const dyn = (key: string, p: Record<string, string | number> = {}) => {
    const fn = (m as unknown as Record<string, ((p: unknown) => string) | undefined>)[key];
    return fn ? fn(p) : "";
  };
  function problem(p: { code: string; detail: string }) {
    const params = { n: p.detail, version: p.detail.replace(/^2\./, ""), tag: p.detail };
    return dyn(`cl_problem_${p.code}`, params) || p.code;
  }
  function reasonOf(it: CleanupItem) {
    const e = it.error ?? "";
    if (!e) return "";
    const known = dyn(`cl_err_${e}`) || dyn(`cl_skip_${e}`);
    return known || m.cl_err_other({ error: e });
  }
  const tagLabel = (t: { key: string; value: string }) => (t.value ? `${t.key} = ${t.value}` : t.key);
  const addedLabel = (t: { key: string; value: string }) => `+${t.key} = ${t.value}`;
  const coverSource = (src: string) => (src === "folder" ? m.cl_cover_source_folder() : src);

  const lastRun = $derived(status?.run);
  const runSummary = $derived(lastRun?.summary ?? {});
  const progressRun = $derived(running === "apply" || running === "undo" ? lastRun : undefined);
</script>

<section class="card">
  <div class="head">
    <div>
      <h2>{m.cl_title()}</h2>
      <p class="muted">{m.cl_hint()}</p>
    </div>
  </div>

  {#if status && !libOk}
    <div class="note bad" role="status">
      {#if status.library === "not_writable"}{m.cl_lib_not_writable({ path: status.path })}
      {:else if status.library === "not_found"}{m.cl_lib_not_found({ path: status.path })}
      {:else}{m.cl_lib_not_set()}{/if}
    </div>
  {/if}

  <div class="panel">
    <div class="scanline">
      <div class="state" role="status" aria-live="polite">
        {#if !scan}
          <span class="muted">{m.cl_scan_none()}</span>
        {:else if scan.status === "scanning"}
          <strong>
            {#if scan.phase === "names"}{m.cl_scan_names({ done: n(scan.done), total: n(scan.total) })}
            {:else if scan.phase === "years"}{m.cl_scan_years({ done: n(scan.done), total: n(scan.total) })}
            {:else if scan.phase === "tracks"}{m.cl_scan_tracks({ done: n(scan.done), total: n(scan.total) })}
            {:else}{m.cl_scan_folders({ n: n(scan.foldersSeen) })}{/if}
          </strong>
        {:else if scan.status === "paused"}
          <span>{scan.phase === "names" || scan.phase === "years" ? m.cl_scan_paused_prep() : m.cl_scan_paused({ done: n(scan.done), total: n(scan.total) })}</span>
        {:else if scan.status === "failed"}
          <span>{m.cl_scan_failed({ error: scan.error ?? "" })}</span>
        {:else}
          <span class="muted">{m.cl_scan_ready({ when: scan.finishedAt ? dateFmt.format(new Date(scan.finishedAt)) : "", total: n(scan.total), skipped: n(scan.skipped) })}</span>
        {/if}
      </div>
      <div class="buttons">
        {#if scanning}
          <button type="button" class="btn btn-secondary" disabled={busy} onclick={pause}>{m.cl_scan_pause()}</button>
        {:else if scan?.status === "paused"}
          <button type="button" class="btn btn-primary" disabled={busy || !!running || !libOk} onclick={resume}>{m.cl_scan_resume()}</button>
        {/if}
        {#if !scanning}
          <button type="button" class={scan?.status === "paused" ? "btn btn-secondary" : "btn btn-primary"} disabled={busy || !!running || !libOk} onclick={startScan}>
            {scan ? m.cl_scan_again() : m.cl_scan_start()}
          </button>
        {/if}
      </div>
    </div>
    {#if scanning && scan && scan.phase !== "folders"}
      <div class="progress" role="progressbar" aria-label={m.cl_scan_start()} aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct(scan.done, scan.total)}>
        <span style:width="{pct(scan.done, scan.total)}%"></span>
      </div>
    {:else if scanning}
      <div class="progress indeterminate" role="progressbar" aria-label={m.cl_scan_start()}><span></span></div>
    {/if}
    {#if !scanning}
      <label class="check small">
        <input type="checkbox" bind:checked={checkCover} disabled={!!running} />
        <span>{m.cl_scan_cover()}</span>
      </label>
    {/if}
  </div>

  {#if progressRun}
    <div class="panel" role="status" aria-live="polite">
      <strong>{running === "undo" ? m.cl_undo_running({ done: n(progressRun.done), total: n(progressRun.total) }) : m.cl_run_running({ done: n(progressRun.done), total: n(progressRun.total) })}</strong>
      <div class="progress" role="progressbar" aria-label={m.cl_run_running({ done: 0, total: 0 })} aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct(progressRun.done, progressRun.total)}>
        <span style:width="{pct(progressRun.done, progressRun.total)}%"></span>
      </div>
    </div>
  {:else if lastRun && lastRun.status !== "running" && scan}
    <div class="panel result" role="status">
      <span class="label">{m.cl_last_run()}</span>
      {#if runSummary.undo}
        <p>{m.cl_undo_done({ restored: n(runSummary.undo.restored), failed: n(runSummary.undo.failed) })}</p>
      {/if}
      {#if lastRun.status === "failed"}
        <p>{m.cl_run_failed()}</p>
      {:else}
        <p>{m.cl_run_done({ category: catLabel[lastRun.category as CleanupCategory]?.() ?? lastRun.category, applied: n(runSummary.applied ?? 0), skipped: n(runSummary.skipped ?? 0), failed: n(runSummary.failed ?? 0) })}</p>
      {/if}
      {#if (runSummary.movedFiles ?? 0) > 0}<p class="muted small">{m.cl_run_moved({ n: n(runSummary.movedFiles ?? 0) })}</p>{/if}
      {#if lastRun.undoable}
        <div class="row">
          <button type="button" class="btn btn-secondary" disabled={busy || !!running} onclick={undo}>{m.cl_undo()}</button>
          <span class="muted small hint">{m.cl_undo_hint()}</span>
        </div>
      {/if}
    </div>
  {/if}

  {#if scan && scan.status !== "failed"}
    <div class="cats" role="group" aria-label={m.cl_title()}>
      {#each cleanupCategories as c (c)}
        <button type="button" class="cat" aria-pressed={category === c} onclick={() => pick(c)}>
          <span>{catLabel[c]()}</span>
          <span class="count num" class:zero={pendingOf(c) + failedOf(c) === 0}>{n(pendingOf(c) + failedOf(c))}</span>
        </button>
      {/each}
    </div>

    <div class="catbody">
      <p class="muted small">{catHint[category]()}</p>

      <div class="toolbar">
        <div class="seg" role="group" aria-label={catLabel[category]()}>
          {#each filters as f (f.id)}
            <button type="button" aria-pressed={filter === f.id} onclick={() => setFilter(f.id)}>{f.label()}</button>
          {/each}
        </div>
        <div class="buttons">
          {#if filter !== "applied"}
            {#if selected.size > 0}
              <button type="button" class="btn btn-secondary" disabled={busy || !!running || filter === "ignored"} onclick={() => ask([...selected])}>{m.cl_apply_selected({ n: n(selected.size) })}</button>
              <button type="button" class="btn btn-quiet" disabled={busy || !!running} onclick={() => ignore([...selected], filter !== "ignored")}>
                {filter === "ignored" ? m.cl_unignore() : m.cl_ignore()}
              </button>
            {/if}
            {#if filter === "open"}
              <button type="button" class="btn btn-primary" disabled={busy || !!running || openN === 0 || !libOk} onclick={() => ask([])}>{m.cl_apply_all({ n: n(openN) })}</button>
            {/if}
          {/if}
        </div>
      </div>

      {#if confirm}
        <div class="confirm" role="alertdialog" aria-label={m.cl_apply_confirm({ n: n(confirm.n) })}>
          <span>{m.cl_apply_confirm({ n: n(confirm.n) })}</span>
          <div class="buttons">
            <button type="button" class="btn btn-primary" disabled={busy} onclick={applyNow}>{m.cl_apply_yes()}</button>
            <button type="button" class="btn btn-quiet" onclick={() => (confirm = null)}>{m.cl_cancel()}</button>
          </div>
        </div>
      {/if}

      {#if items.length > 0}
        <label class="check small all">
          <input type="checkbox" checked={allOnPage} disabled={selectable.length === 0} onchange={toggleAll} />
          <span>{m.cl_select_page()}</span>
        </label>
      {/if}

      <ul class="list">
        {#each items as it (it.id)}
          <li class="item" class:ignored={it.status === "ignored"}>
            {#if it.status !== "applied"}
              <input type="checkbox" class="pick" checked={selected.has(it.id)} onchange={() => toggle(it.id)} aria-label={m.cl_select_item({ path: it.path })} />
            {:else}
              <span class="pick done" aria-hidden="true"><Icon name="check" size={16} /></span>
            {/if}
            <div class="body">
              {#if it.category === "rename"}
                <div class="ba"><span class="tag">{m.cl_before()}</span><span class="mono">{it.detail.from}</span></div>
                <div class="ba"><span class="tag after">{m.cl_after()}</span><span class="mono">{it.detail.to}</span></div>
                {#if it.detail.conflict}<p class="warn">{m.cl_conflict()}</p>{/if}
              {:else if it.category === "fill"}
                <span class="mono path">{it.path}</span>
                <ul class="chips">
                  {#each it.detail.added ?? [] as t (t.key)}
                    <li class="chip added mono" title={addedLabel(t)}>{addedLabel(t)}</li>
                  {/each}
                </ul>
              {:else if it.category === "tags"}
                <span class="mono path">{it.path}</span>
                <ul class="chips">
                  {#each it.detail.added ?? [] as t (t.key)}
                    <li class="chip added mono" title={addedLabel(t)}>{addedLabel(t)}</li>
                  {/each}
                  {#each it.detail.removed ?? [] as t (t.key)}
                    <li class="chip mono" title={tagLabel(t)}>{tagLabel(t)}</li>
                  {/each}
                </ul>
              {:else if it.category === "containers"}
                <span class="mono path">{it.path}</span>
                <ul class="plain">
                  {#each it.detail.problems ?? [] as p (p.code + p.detail)}
                    <li>{problem(p)}</li>
                  {/each}
                </ul>
              {:else if it.category === "lyrics"}
                <span class="mono path">{it.path}</span>
                <span class="muted small">{it.detail.synced ? m.cl_lyrics_synced({ chars: n(it.detail.chars) }) : m.cl_lyrics_plain({ chars: n(it.detail.chars) })}</span>
                {#if it.detail.preview}<span class="quote">{it.detail.preview}</span>{/if}
              {:else if it.category === "cover"}
                <span class="mono path">{it.path}</span>
                {#if it.detail.folder}<span class="muted small">{m.cl_cover_folder({ source: coverSource(it.detail.source) })}</span>{/if}
                {#if it.detail.embed}<span class="muted small">{m.cl_cover_embed({ n: n(it.detail.embed), source: coverSource(it.detail.source) })}</span>{/if}
              {:else if it.category === "orphans"}
                <span class="mono path">{it.path}</span>
                <span class="muted small">{it.detail.kind === "txt" ? m.cl_orphan_txt() : m.cl_orphan_lrc()}</span>
              {:else}
                <span class="mono path">{it.path}</span>
                <span class="muted small">{m.cl_folder_empty()}</span>
              {/if}
              {#if reasonOf(it)}<p class="warn">{reasonOf(it)}</p>{/if}
            </div>
            {#if it.status === "pending" || it.status === "failed"}
              <button type="button" class="btn btn-quiet small-btn" disabled={busy || !!running} onclick={() => ignore([it.id], true)}>{m.cl_ignore()}</button>
            {:else if it.status === "ignored"}
              <button type="button" class="btn btn-quiet small-btn" disabled={busy || !!running} onclick={() => ignore([it.id], false)}>{m.cl_unignore()}</button>
            {/if}
          </li>
        {/each}
      </ul>
      {#if items.length === 0 && !loading}
        <p class="muted empty">{filter === "open" ? m.cl_empty() : m.cl_empty_list()}</p>
      {/if}
      {#if !ended}
        <div class="row"><button type="button" class="btn btn-secondary" disabled={loading} onclick={more}>{m.cl_more()}</button></div>
      {:else if total > items.length}
        <span class="muted small num">{n(items.length)} / {n(total)}</span>
      {/if}
    </div>
  {/if}

  {#if status && (status.trash.files > 0 || scan)}
    <div class="panel trash">
      <div>
        <span class="label">{m.cl_trash()}</span>
        <p>{status.trash.files > 0 ? m.cl_trash_info({ n: n(status.trash.files), size: fileSize(status.trash.bytes, prefs.locale) }) : m.cl_trash_none()}</p>
      </div>
      {#if status.trash.files > 0}
        {#if confirmTrash}
          <div class="confirm inline">
            <span>{m.cl_trash_confirm()}</span>
            <div class="buttons">
              <button type="button" class="btn btn-primary" disabled={busy || !!running} onclick={emptyTrash}>{m.cl_trash_empty()}</button>
              <button type="button" class="btn btn-quiet" onclick={() => (confirmTrash = false)}>{m.cl_cancel()}</button>
            </div>
          </div>
        {:else}
          <button type="button" class="btn btn-secondary" disabled={busy || !!running} onclick={() => (confirmTrash = true)}>{m.cl_trash_empty()}</button>
        {/if}
      {/if}
    </div>
  {/if}
</section>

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
  .head p {
    margin-top: 4px;
    max-width: 66ch;
  }
  .small {
    font-size: 13px;
  }
  .note {
    background: var(--fj-tint);
    padding: 12px 16px;
    border-radius: 14px;
    font-size: 14px;
    overflow-wrap: anywhere;
  }
  .note.bad {
    background: var(--fj-alt-tint);
  }
  .panel {
    background: var(--fj-bg);
    border-radius: 18px;
    padding: 16px 18px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .panel .label {
    font-size: 13px;
    font-weight: 600;
    color: var(--fj-muted);
  }
  .scanline {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
    flex-wrap: wrap;
  }
  .state {
    min-width: 0;
    flex: 1 1 280px;
    font-size: 14px;
    max-width: 70ch;
  }
  .buttons {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
    align-items: center;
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
  .progress.indeterminate span {
    width: 35%;
    animation: slide 1.4s ease-in-out infinite alternate;
  }
  @keyframes slide {
    from {
      transform: translateX(0);
    }
    to {
      transform: translateX(185%);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .progress.indeterminate span {
      animation: none;
    }
  }
  .check {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 44px;
  }
  .check.all {
    min-height: 36px;
  }
  .check input,
  .pick {
    width: 20px;
    height: 20px;
    accent-color: var(--fj-text);
    flex-shrink: 0;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  }
  .hint {
    max-width: 60ch;
  }
  .cats {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  /* As wide as the content; the weight stays, so selecting moves nothing. */
  .cat {
    height: 46px;
    max-width: 100%;
    padding: 0 9px 0 18px;
    border-radius: 23px;
    border: 0;
    background: var(--fj-bg);
    display: flex;
    align-items: center;
    gap: 10px;
    font-size: 15px;
    font-weight: 500;
    white-space: nowrap;
  }
  .cat[aria-pressed="true"] {
    background: var(--fj-tint);
  }
  .count {
    flex-shrink: 0;
    min-width: 28px;
    padding: 2px 9px;
    border-radius: 14px;
    background: var(--fj-tint);
    font-size: 13px;
    font-weight: 600;
    text-align: center;
  }
  .count.zero {
    background: transparent;
    color: var(--fj-muted);
    font-weight: 400;
  }
  .cat[aria-pressed="true"] .count {
    background: var(--fj-text);
    color: var(--fj-bg);
  }
  .catbody {
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .toolbar {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  }
  .seg {
    display: inline-flex;
    background: var(--fj-bg);
    border-radius: 22px;
    padding: 3px;
    gap: 2px;
    flex-wrap: wrap;
  }
  .seg button {
    min-height: 38px;
    padding: 0 14px;
    border: 0;
    border-radius: 19px;
    background: transparent;
    font-size: 14px;
  }
  .seg button[aria-pressed="true"] {
    background: var(--fj-surface, #fff);
    box-shadow: 0 0 0 1px var(--fj-line);
    font-weight: 600;
  }
  .confirm {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
    background: var(--fj-tint);
    border-radius: 14px;
    padding: 12px 16px;
    font-size: 14px;
  }
  .confirm.inline {
    padding: 0;
    background: transparent;
  }
  .list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
  }
  .item {
    display: flex;
    align-items: flex-start;
    gap: 12px;
    padding: 12px 4px;
    border-top: 1px solid var(--fj-line);
  }
  .item:first-child {
    border-top: 0;
  }
  .item.ignored {
    opacity: 0.65;
  }
  .pick {
    margin-top: 2px;
  }
  .pick.done {
    display: inline-grid;
    place-items: center;
    color: var(--fj-muted);
  }
  .body {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .mono {
    font-family: ui-monospace, "SFMono-Regular", Menlo, Consolas, monospace;
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  .ba {
    display: flex;
    gap: 10px;
    align-items: baseline;
  }
  .tag {
    flex: 0 0 62px;
    font-size: 12px;
    font-weight: 600;
    color: var(--fj-muted);
    text-transform: uppercase;
    letter-spacing: 0.03em;
  }
  .tag.after {
    color: var(--fj-text);
  }
  .warn {
    font-size: 13px;
    color: var(--fj-muted);
    background: var(--fj-alt-tint);
    border-radius: 10px;
    padding: 4px 10px;
    align-self: flex-start;
  }
  .chips {
    list-style: none;
    margin: 4px 0 0;
    padding: 0;
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .chip {
    background: var(--fj-tint);
    border-radius: 14px;
    padding: 3px 10px;
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  /* The value is what matters here, so it wraps instead of being cut off. */
  .chip.added {
    white-space: normal;
    overflow-wrap: anywhere;
    font-weight: 600;
  }
  .plain {
    margin: 0;
    padding-left: 18px;
    font-size: 14px;
  }
  .quote {
    font-size: 13px;
    color: var(--fj-muted);
    font-style: italic;
    overflow-wrap: anywhere;
  }
  .small-btn {
    min-height: 36px;
    height: 36px;
    padding: 0 12px;
    font-size: 13px;
    flex-shrink: 0;
  }
  .btn-quiet {
    background: transparent;
    color: var(--fj-text);
    padding: 0 14px;
    min-height: 36px;
    height: 36px;
    font-size: 14px;
  }
  .btn-quiet:hover:not(:disabled) {
    background: var(--fj-bg);
  }
  .empty {
    padding: 8px 0;
  }
  .result p {
    font-size: 14px;
  }
  .trash {
    flex-direction: row;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
  }
  @media (max-width: 720px) {
    section {
      padding: 22px 18px;
    }
    .item {
      flex-wrap: wrap;
    }
    .small-btn {
      margin-left: 32px;
    }
    .toolbar .buttons {
      width: 100%;
    }
    .ba {
      flex-direction: column;
      gap: 0;
    }
  }
</style>
