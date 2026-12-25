<script lang="ts">
  // Admin: music in the downloads folder that isn't in the library. A scan only looks;
  // files are moved (into the library or into a trash) by an explicit click.
  import { onMount, untrack } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, type LeftoverItem, type LeftoverStatus, type LeftoverView } from "../../lib/api";
  import { fileSize, number } from "../../lib/format";
  import { leftoverFailure } from "../../lib/leftovers";
  import { focusOnShow } from "../../lib/focus";
  import { prefs } from "../../lib/prefs.svelte";
  import { toast } from "../../lib/toast.svelte";
  import LeftoverDialog from "./LeftoverDialog.svelte";
  import LeftoverRow from "./LeftoverRow.svelte";
  import "./leftovers.css";

  const PAGE = 50;
  const main: LeftoverView[] = ["fits", "better", "duplicate", "unsure", "unknown", "audiobook"];
  const other: LeftoverView[] = ["in_use", "ignored", "queued", "imported", "trash"];
  const label: Record<LeftoverView, () => string> = {
    fits: () => m.lo_v_fits(),
    better: () => m.lo_v_better(),
    duplicate: () => m.lo_v_duplicate(),
    unsure: () => m.lo_v_unsure(),
    unknown: () => m.lo_v_unknown(),
    audiobook: () => m.lo_v_audiobook(),
    in_use: () => m.lo_v_in_use(),
    ignored: () => m.lo_v_ignored(),
    queued: () => m.lo_v_queued(),
    imported: () => m.lo_v_imported(),
    trash: () => m.lo_v_trash(),
  };
  const hint: Record<LeftoverView, () => string> = {
    fits: () => m.lo_h_fits(),
    better: () => m.lo_h_better(),
    duplicate: () => m.lo_h_duplicate(),
    unsure: () => m.lo_h_unsure(),
    unknown: () => m.lo_h_unknown(),
    audiobook: () => m.lo_h_audiobook(),
    in_use: () => m.lo_h_in_use(),
    ignored: () => m.lo_h_ignored(),
    queued: () => m.lo_h_queued(),
    imported: () => m.lo_h_imported(),
    trash: () => m.lo_h_trash(),
  };

  /** The question below the toolbar: what a click on "yes" does. */
  type Question = { text: string; yes: string; run: () => Promise<string> };

  let status = $state<LeftoverStatus | null>(null);
  let view = $state<LeftoverView>("fits");
  let items = $state<LeftoverItem[]>([]);
  let total = $state(0);
  let loading = $state(false);
  let loadError = $state("");
  let selected = $state<Set<number>>(new Set());
  let question = $state<Question | null>(null);
  let askRow = $state<number | null>(null);
  let confirmEmpty = $state(false);
  let opened = $state<LeftoverItem | null>(null);
  let busy = $state(false);
  // A newer load of the list makes older answers worthless.
  let generation = 0;

  const n = (v: number) => number(v, prefs.locale);
  const size = (v: number) => fileSize(v, prefs.locale);
  const dateFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium", timeStyle: "short" }));

  const scan = $derived(status?.scan ?? null);
  const scanning = $derived(scan?.status === "running");
  const setup = $derived(status?.state);
  const canScan = $derived(!!setup && setup !== "no_downloads_dir" && setup !== "downloads_not_found" && setup !== "offline");
  const canMove = $derived(!!setup && setup !== "no_downloads_dir" && setup !== "downloads_not_found" && setup !== "downloads_not_writable");
  const canImport = $derived(setup === "ok");
  const countOf = (v: LeftoverView, s: LeftoverStatus | null = status) => (!s ? 0 : v === "trash" ? s.trash.items : (s.counts[v]?.n ?? 0));
  const bytesOf = (v: LeftoverView, s: LeftoverStatus) => (v === "trash" ? s.trash.bytes : (s.counts[v]?.bytes ?? 0));
  const found = $derived(!!status && (!!scan || [...main, ...other].some((v) => countOf(v) > 0)));
  const active = $derived(scanning || countOf("queued") > 0);
  const selectable = $derived(view !== "in_use" && view !== "queued" && view !== "imported");
  const allOnPage = $derived(items.length > 0 && items.every((i) => selected.has(i.id)));
  const picked = $derived([...selected]);

  async function refresh() {
    let s: LeftoverStatus;
    try {
      s = await api.leftovers();
    } catch (e) {
      if (!status) loadError = leftoverFailure(e);
      return;
    }
    const prev = status;
    status = s;
    loadError = "";
    if (!prev) {
      view = main.find((v) => countOf(v, s) > 0) ?? "fits";
      await load(PAGE);
    } else if (view === "queued" || countOf(view, prev) !== countOf(view, s) || bytesOf(view, prev) !== bytesOf(view, s) || prev.scan?.status !== s.scan?.status) {
      // Keep what is shown and selected; only bring it up to date.
      await load(Math.max(items.length, PAGE));
    }
  }

  /** Loads the list from the start. */
  async function load(limit: number) {
    const gen = ++generation;
    loading = true;
    try {
      const page = await api.leftoverItems(view, 0, limit);
      if (gen !== generation) return;
      items = page.items;
      total = page.total;
      const ids = new Set(page.items.map((i) => i.id));
      selected = new Set([...selected].filter((id) => ids.has(id)));
    } catch (e) {
      if (gen === generation) toast.show(leftoverFailure(e));
    } finally {
      if (gen === generation) loading = false;
    }
  }

  async function more() {
    const gen = generation;
    loading = true;
    try {
      const page = await api.leftoverItems(view, items.length, PAGE);
      if (gen !== generation) return;
      const have = new Set(items.map((i) => i.id));
      items = [...items, ...page.items.filter((i) => !have.has(i.id))];
      total = page.items.length ? page.total : items.length;
    } catch (e) {
      if (gen === generation) toast.show(leftoverFailure(e));
    } finally {
      if (gen === generation) loading = false;
    }
  }

  onMount(() => {
    refresh();
  });

  // Poll while a scan runs or something is queued, else not at all.
  $effect(() => {
    if (!active) return;
    let timer: ReturnType<typeof setTimeout>;
    let stopped = false;
    const tick = async () => {
      await untrack(refresh);
      if (!stopped) timer = setTimeout(tick, 2000);
    };
    timer = setTimeout(tick, 2000);
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  });

  function closeQuestions() {
    question = null;
    askRow = null;
    confirmEmpty = false;
  }

  function pick(v: LeftoverView) {
    view = v;
    items = [];
    total = 0;
    selected = new Set();
    closeQuestions();
    load(PAGE);
  }

  /** Runs a change, says how it went and brings the page up to date. */
  async function run(fn: () => Promise<string | void>) {
    busy = true;
    try {
      const text = await fn();
      if (text) toast.show(text);
      selected = new Set();
    } catch (e) {
      toast.show(leftoverFailure(e));
    } finally {
      closeQuestions();
      await refresh();
      await load(Math.max(items.length, PAGE));
      busy = false;
    }
  }

  const importing = (body: Parameters<typeof api.leftoverImport>[0]) => async () => m.lo_t_queued({ n: n((await api.leftoverImport(body)).queued) });
  const trashing = (body: Parameters<typeof api.leftoverTrash>[0]) => async () => {
    const r = await api.leftoverTrash(body);
    return r.failed ? m.lo_t_trashed_failed({ n: n(r.moved), failed: n(r.failed) }) : m.lo_t_trashed({ n: n(r.moved) });
  };
  const restore = (ids: number[]) =>
    run(async () => {
      const r = await api.leftoverRestore(ids);
      return r.failed ? m.lo_t_restored_failed({ n: n(r.restored), failed: n(r.failed) }) : m.lo_t_restored({ n: n(r.restored) });
    });
  const ignore = (ids: number[], on: boolean) => run(() => api.leftoverIgnore(ids, on));
  const emptyTrash = () =>
    run(async () => {
      await api.leftoverEmptyTrash();
      return m.lo_t_emptied();
    });

  function askImport(ids: number[] | null) {
    const count = ids?.length ?? countOf(view);
    const replace = view === "better";
    const many = replace ? m.lo_confirm_replace({ n: n(count) }) : m.lo_confirm_import({ n: n(count) });
    const one = replace ? m.lo_confirm_replace_one() : m.lo_confirm_import_one();
    closeQuestions();
    question = {
      text: count === 1 ? one : many,
      yes: replace ? m.lo_yes_replace() : m.lo_yes_import(),
      run: importing(ids ? { ids } : { view: replace ? "better" : "fits" }),
    };
  }
  function askDelete(ids: number[] | null) {
    const count = ids?.length ?? countOf("duplicate");
    closeQuestions();
    if (ids?.length === 1) {
      askRow = ids[0];
      return;
    }
    question = { text: count === 1 ? m.lo_confirm_delete_single() : m.lo_confirm_delete({ n: n(count) }), yes: m.lo_yes_delete(), run: trashing(ids ? { ids } : { view: "duplicate" }) };
  }

  function toggle(id: number) {
    const s = new Set(selected);
    if (s.has(id)) s.delete(id);
    else s.add(id);
    selected = s;
    question = null;
  }
  function toggleAll() {
    selected = allOnPage ? new Set() : new Set(items.map((i) => i.id));
    question = null;
  }

  const matched = $derived(scan ? Math.min(scan.done + 1, scan.total) : 0);
  const pct = $derived(scan && scan.total > 0 ? Math.min(100, Math.round((scan.done / scan.total) * 100)) : 0);
  const scanError = (code: string) => (code === "musicbrainz_unavailable" ? m.lo_scan_musicbrainz() : code === "offline" ? m.lo_err_offline() : m.lo_scan_error({ error: code }));
  const stateText = $derived.by(() => {
    switch (setup) {
      case "no_downloads_dir":
        return m.lo_state_no_downloads_dir();
      case "downloads_not_found":
        return m.lo_state_downloads_not_found();
      case "downloads_not_writable":
        return m.lo_state_downloads_not_writable();
      case "library_not_writable":
        return m.lo_state_library_not_writable();
      case "library_not_found":
        return m.lo_state_library_not_found();
      case "offline":
        return m.lo_state_offline();
      default:
        return "";
    }
  });
</script>

{#snippet category(v: LeftoverView, quiet: boolean)}
  <button type="button" class="cat" class:quiet aria-pressed={view === v} onclick={() => pick(v)}>
    <span>{label[v]()}</span>
    <span class="count num" class:zero={countOf(v) === 0}>{n(countOf(v))}</span>
  </button>
{/snippet}

<section class="card lo">
  <div class="head">
    <h2>{m.lo_title()}</h2>
    <p class="muted">{m.lo_hint()}</p>
    {#if status?.dirs?.length}
      <p class="muted small">{m.lo_folders()} <span class="mono">{status.dirs.join(", ")}</span></p>
    {/if}
  </div>

  {#if loadError}
    <div class="note" role="alert">{loadError}</div>
    <div><button type="button" class="btn btn-flat" onclick={refresh}>{m.retry()}</button></div>
  {/if}
  {#if stateText}
    <div class="note" role="status">{stateText}</div>
  {/if}

  {#if status}
    <div class="panel">
      <div class="scanline">
        <div class="state" role="status" aria-live="polite">
          {#if !scan}
            <span class="muted">{m.lo_scan_none()}</span>
          {:else if scan.status === "running"}
            <strong>
              {#if scan.phase === "match" && scan.total > 0}{m.lo_scan_match({ done: n(matched), total: n(scan.total) })}
              {:else if scan.total > 0}{m.lo_scan_files_n({ done: n(scan.done), total: n(scan.total) })}
              {:else}{m.lo_scan_files()}{/if}
            </strong>
            {#if scan.error === "musicbrainz_unavailable"}<span class="muted">{m.lo_scan_waiting()}</span>{/if}
          {:else if scan.status === "paused"}
            <span>{m.lo_scan_paused()}</span>
          {:else if scan.status === "failed"}
            <span>{m.lo_scan_failed()}</span>
          {:else}
            <span class="muted">{m.lo_scan_done({ when: scan.finishedAt ? dateFmt.format(new Date(scan.finishedAt)) : "" })}</span>
          {/if}
        </div>
        <div class="buttons">
          {#if scanning}
            <button type="button" class="btn btn-flat" disabled={busy} onclick={() => run(() => api.leftoverStop())}>{m.lo_scan_stop()}</button>
          {:else}
            <button type="button" class="btn btn-primary" disabled={busy || !canScan} onclick={() => run(() => api.leftoverScan())}>
              {!scan ? m.lo_scan_start() : scan.status === "paused" ? m.lo_scan_resume() : m.lo_scan_again()}
            </button>
          {/if}
        </div>
      </div>
      {#if scanning && scan && scan.total > 0}
        <div class="progress" role="progressbar" aria-label={m.lo_scan_start()} aria-valuemin={0} aria-valuemax={100} aria-valuenow={pct}>
          <span style:width="{pct}%"></span>
        </div>
      {:else if scanning}
        <div class="progress indeterminate" role="progressbar" aria-label={m.lo_scan_start()}><span></span></div>
      {/if}
      {#if scan?.error && !scanning}<p class="small">{scanError(scan.error)}</p>{/if}
      {#if scan && !scanning && scan.busy > 0}
        <p class="small">{scan.busy === 1 ? m.lo_scan_busy_one() : m.lo_scan_busy({ n: n(scan.busy) })}</p>
      {/if}
      {#if scan && !scanning && scan.badNames > 0}
        <p class="small">{scan.badNames === 1 ? m.lo_scan_bad_names_one() : m.lo_scan_bad_names({ n: n(scan.badNames) })}</p>
      {/if}
      {#if status.clientsDown?.length}
        <p class="small">{m.lo_clients_down({ names: status.clientsDown.join(", ") })}</p>
      {/if}
      {#if !scan || scan.status === "paused" || (scanning && scan.phase === "match")}
        <p class="muted small">{m.lo_scan_slow()}</p>
      {/if}
    </div>
  {/if}

  {#if found}
    <div class="cats" role="group" aria-label={m.lo_views()}>
      {#each main as v (v)}{@render category(v, false)}{/each}
    </div>
    <div class="cats more" role="group" aria-label={m.lo_views_more()}>
      {#each other as v (v)}
        {#if v !== "queued" || countOf(v) > 0 || view === v}{@render category(v, true)}{/if}
      {/each}
    </div>

    <div class="catbody">
      <p class="muted small">
        {hint[view]()}
        {#if view === "duplicate" && status && bytesOf("duplicate", status) > 0}<strong>{m.lo_h_duplicate_free({ size: size(bytesOf("duplicate", status)) })}</strong>{/if}
      </p>

      {#if view === "trash" && status && status.trash.files > 0}
        {#if confirmEmpty}
          <div class="confirm" role="alertdialog" aria-label={m.lo_empty_trash()}>
            <span>{m.lo_confirm_empty({ size: size(status.trash.bytes) })}</span>
            <div class="buttons">
              <button type="button" class="btn btn-primary" disabled={busy} onclick={emptyTrash}>{m.lo_empty_trash()}</button>
              <button type="button" class="btn btn-quiet" use:focusOnShow onclick={() => (confirmEmpty = false)}>{m.cancel()}</button>
            </div>
          </div>
        {:else}
          <div class="trashline">
            <span class="small num">{status.trash.items === 0 ? m.lo_trash_side_only({ size: size(status.trash.bytes) }) : status.trash.items === 1 ? m.lo_trash_info_one({ size: size(status.trash.bytes) }) : m.lo_trash_info({ n: n(status.trash.items), size: size(status.trash.bytes) })}</span>
            <button
              type="button"
              class="btn btn-flat"
              disabled={busy || !canMove}
              onclick={() => {
                closeQuestions();
                confirmEmpty = true;
              }}>{m.lo_empty_trash()}</button
            >
          </div>
        {/if}
      {/if}

      {#if selectable && items.length > 0}
        <div class="toolbar">
          <label class="check small">
            <input type="checkbox" checked={allOnPage} onchange={toggleAll} />
            <span>{m.lo_select_page()}</span>
          </label>
          <div class="buttons">
            {#if picked.length > 0}
              {@const count = n(picked.length)}
              {#if view === "fits" || view === "better"}
                <button type="button" class="btn btn-primary" disabled={busy || !canImport} onclick={() => askImport(picked)}>{view === "fits" ? m.lo_sel_import({ n: count }) : m.lo_sel_replace({ n: count })}</button>
              {/if}
              {#if view === "trash"}
                <button type="button" class="btn btn-flat" disabled={busy || !canMove} onclick={() => restore(picked)}>{m.lo_sel_restore({ n: count })}</button>
              {:else if view === "ignored"}
                <button type="button" class="btn btn-flat" disabled={busy} onclick={() => ignore(picked, false)}>{m.lo_sel_unignore({ n: count })}</button>
              {:else}
                <button type="button" class="btn btn-flat" disabled={busy || !canMove} onclick={() => askDelete(picked)}>{m.lo_sel_delete({ n: count })}</button>
                <button type="button" class="btn btn-quiet" disabled={busy} onclick={() => ignore(picked, true)}>{m.lo_sel_ignore({ n: count })}</button>
              {/if}
            {:else if (view === "fits" || view === "better") && countOf(view) > 0}
              <button type="button" class="btn btn-primary" disabled={busy || !canImport} onclick={() => askImport(null)}>{#if countOf(view) === 1}{view === "fits" ? m.lo_sel_import({ n: "1" }) : m.lo_sel_replace({ n: "1" })}
                {:else}{view === "fits" ? m.lo_all_import({ n: n(countOf(view)) }) : m.lo_all_replace({ n: n(countOf(view)) })}{/if}</button>
            {:else if view === "duplicate" && countOf(view) > 0}
              <button type="button" class="btn btn-primary" disabled={busy || !canMove} onclick={() => askDelete(null)}>{countOf(view) === 1 ? m.lo_sel_delete({ n: "1" }) : m.lo_all_delete({ n: n(countOf(view)) })}</button>
            {/if}
          </div>
        </div>
      {/if}

      {#if question}
        <div class="confirm" role="alertdialog" aria-label={question.text}>
          <span>{question.text}</span>
          <div class="buttons">
            <button type="button" class="btn btn-primary" disabled={busy} onclick={() => run(question!.run)}>{question.yes}</button>
            <button type="button" class="btn btn-quiet" use:focusOnShow onclick={() => (question = null)}>{m.cancel()}</button>
          </div>
        </div>
      {/if}

      {#if items.length > 0}
        <ul class="list" aria-label={label[view]()}>
          {#each items as it (it.id)}
            <LeftoverRow
              item={it}
              {view}
              manyRoots={(status?.dirs?.length ?? 0) > 1}
              {selectable}
              selected={selected.has(it.id)}
              {busy}
              {canImport}
              {canMove}
              asking={askRow === it.id}
              ontoggle={() => toggle(it.id)}
              onimport={() => run(importing({ ids: [it.id] }))}
              onopen={() => (opened = it)}
              onignore={(on) => ignore([it.id], on)}
              onrestore={() => restore([it.id])}
              onask={(on) => (on ? askDelete([it.id]) : (askRow = null))}
              ondelete={() => run(trashing({ ids: [it.id] }))}
            />
          {/each}
        </ul>
      {:else if !loading}
        <p class="muted empty">{m.lo_empty()}</p>
      {/if}
      {#if items.length < total}
        <div class="trashline">
          <button type="button" class="btn btn-flat" disabled={loading} onclick={more}>{m.lo_more()}</button>
          <span class="muted small num">{n(items.length)} / {n(total)}</span>
        </div>
      {/if}
    </div>
  {/if}
</section>

{#if opened}
  <LeftoverDialog
    item={opened}
    manyRoots={(status?.dirs?.length ?? 0) > 1}
    {canImport}
    {canMove}
    onclose={() => (opened = null)}
    onchange={async () => {
      await refresh();
      await load(Math.max(items.length, PAGE));
    }}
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
  .head p {
    margin-top: 4px;
    max-width: 66ch;
    overflow-wrap: anywhere;
  }
  .small {
    font-size: 13px;
  }
  .mono {
    font-family: ui-monospace, "SFMono-Regular", Menlo, Consolas, monospace;
  }
  .note {
    background: var(--fj-alt-tint);
    padding: 12px 16px;
    border-radius: 14px;
    font-size: 14px;
    overflow-wrap: anywhere;
  }
  .panel {
    background: var(--fj-bg);
    border-radius: 18px;
    padding: 16px 18px;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .scanline,
  .toolbar,
  .trashline {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
  }
  .trashline {
    justify-content: flex-start;
  }
  .state {
    min-width: 0;
    flex: 1 1 240px;
    font-size: 14px;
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
    to {
      transform: translateX(185%);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .progress.indeterminate span {
      animation: none;
    }
  }
  .cats {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .cats.more {
    margin-top: -10px;
    gap: 4px;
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
  .cat.quiet {
    height: 44px;
    padding: 0 6px 0 12px;
    gap: 6px;
    background: transparent;
    font-size: 13px;
    color: var(--fj-muted);
  }
  .cat[aria-pressed="true"] {
    background: var(--fj-tint);
    color: var(--fj-text);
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
  .quiet .count {
    background: transparent;
    min-width: 0;
    padding: 2px 6px;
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
  .check {
    display: flex;
    align-items: center;
    gap: 12px;
    min-height: 44px;
    padding: 0 4px;
  }
  .check input {
    width: 20px;
    height: 20px;
    accent-color: var(--fj-text);
    flex-shrink: 0;
  }
  .list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
  }
  .empty {
    padding: 8px 0;
  }
  @media (max-width: 720px) {
    section {
      padding: 22px 18px;
    }
  }
</style>
