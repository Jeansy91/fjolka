<script lang="ts">
  // "Prüfen"/"Zuordnen": compares the files of one item with releases, lets the admin search
  // for another one and file them that way, or delete them.
  import { onMount } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, type ImportCandidate, type LeftoverDetail, type LeftoverItem, type LeftoverRelease } from "../../lib/api";
  import { leftoverFailure, leftoverName, leftoverPath, leftoverReason } from "../../lib/leftovers";
  import { focusOnShow } from "../../lib/focus";
  import { toast } from "../../lib/toast.svelte";
  import Icon from "../ui/Icon.svelte";
  import ImportCompare from "../requests/ImportCompare.svelte";
  import Modal from "../ui/Modal.svelte";
  import MusicBrainzLink from "../library/MusicBrainzLink.svelte";

  let {
    item,
    manyRoots,
    canImport,
    canMove,
    onclose,
    onchange,
  }: {
    item: LeftoverItem;
    manyRoots: boolean;
    canImport: boolean;
    canMove: boolean;
    onclose: () => void;
    /** Something changed on the server. */
    onchange: () => void;
  } = $props();

  let detail = $state<LeftoverDetail | null>(null);
  let loadError = $state("");
  let picked = $state("");
  // svelte-ignore state_referenced_locally (the dialog is made anew for each item)
  let query = $state([item.artist, item.album].filter(Boolean).join(" "));
  let results = $state<LeftoverRelease[] | null>(null);
  let searching = $state(false);
  let matching = $state("");
  let busy = $state(false);
  let asking = $state(false);
  let error = $state("");
  let compareEl = $state<HTMLElement>();
  const ctrl = new AbortController();

  const candidates = $derived(detail?.report?.candidates ?? []);
  const cur = $derived<ImportCandidate | undefined>(candidates.find((c) => c.mbid === picked) ?? candidates.find((c) => c.best) ?? candidates[0]);
  const shown = $derived(detail ?? item);
  const reasons = $derived(detail?.report?.reasons ?? item.reasons ?? []);
  // These two are about an album the library has: filing them takes its place.
  const replaces = $derived((item.verdict === "better" || item.verdict === "duplicate") && !!shown.library);
  const importable = $derived(canImport && !!cur && cur.rows.some((r) => r.file && r.title) && shown.status === "open" && shown.verdict !== "in_use");

  onMount(() => {
    load();
    return () => ctrl.abort();
  });

  async function load() {
    loadError = "";
    try {
      detail = await api.leftoverItem(item.id, ctrl.signal);
    } catch (e) {
      if ((e as Error).name !== "AbortError") loadError = leftoverFailure(e);
    }
  }

  async function search(e: SubmitEvent) {
    e.preventDefault();
    searching = true;
    error = "";
    results = null;
    try {
      results = (await api.leftoverSearch(item.id, query.trim(), ctrl.signal)).releases ?? [];
    } catch (err) {
      if ((err as Error).name !== "AbortError") error = leftoverFailure(err);
    } finally {
      searching = false;
    }
  }

  async function choose(release: string) {
    matching = release;
    error = "";
    try {
      detail = await api.leftoverMatch(item.id, release);
      picked = release;
      results = null;
      onchange();
      compareEl?.scrollIntoView({ block: "start" });
      compareEl?.focus({ preventScroll: true });
    } catch (e) {
      error = leftoverFailure(e);
    } finally {
      matching = "";
    }
  }

  async function act(fn: () => Promise<string>) {
    busy = true;
    error = "";
    try {
      toast.show(await fn());
      onchange();
      onclose();
    } catch (e) {
      error = leftoverFailure(e);
    } finally {
      busy = false;
      asking = false;
    }
  }

  const doImport = () =>
    act(async () => {
      const r = await api.leftoverImport({ ids: [item.id], release: cur!.mbid });
      return m.lo_t_queued({ n: String(r.queued) });
    });
  const doDelete = () =>
    act(async () => {
      const r = await api.leftoverTrash({ ids: [item.id] });
      return r.failed ? m.lo_t_trashed_failed({ n: String(r.moved), failed: String(r.failed) }) : m.lo_t_trashed({ n: String(r.moved) });
    });

  const facts = (c: { date?: string; country?: string; format?: string; disambiguation?: string }) => [c.date?.slice(0, 4), c.country, c.format, c.disambiguation].filter(Boolean).join(" · ");
</script>

<Modal title={item.verdict === "unknown" ? m.lo_d_assign() : m.lo_d_check()} subtitle={leftoverName(shown)} {onclose} width={880}>
  <div class="lo content">
    <p class="mono muted">{leftoverPath(item, manyRoots)}</p>

    {#if loadError}
      <p class="msg" role="alert">{loadError}</p>
      <div><button type="button" class="btn btn-flat" onclick={load}>{m.retry()}</button></div>
    {:else if !detail}
      <p class="muted" role="status">{m.lo_d_loading()}</p>
    {:else}
      {#if reasons.length}
        <ul class="msg why">
          {#each reasons as r, i (i)}
            <li>{leftoverReason(r)}</li>
          {/each}
        </ul>
      {/if}

      <div class="compare" bind:this={compareEl} tabindex="-1">
        {#if cur}
          <div class="cands-head">
            <span class="label" id="lo-cands">{m.imp_candidates()}</span>
            <MusicBrainzLink kind="release" mbid={cur.mbid} name={[cur.title, facts(cur)].filter(Boolean).join(" · ")} />
          </div>
          <div class="cands" role="group" aria-labelledby="lo-cands">
            {#each candidates as c (c.mbid)}
              <button type="button" class="cand" aria-pressed={cur.mbid === c.mbid} onclick={() => (picked = c.mbid)}>
                <span class="cand-main">{c.title}</span>
                <span class="cand-sub">{[c.artist, facts(c)].filter(Boolean).join(" · ")}</span>
                <span class="cand-sub">{[m.imp_candidate_tracks({ n: String(c.tracks) }), c.discs > 1 ? m.imp_candidate_discs({ n: String(c.discs) }) : "", m.imp_candidate_match({ percent: String(Math.round(c.confidence * 100)) })].filter(Boolean).join(" · ")}</span>
                {#if c.best}<span class="best"><Icon name="check" size={14} />{m.imp_candidate_best()}</span>{/if}
              </button>
            {/each}
          </div>
          <ImportCompare rows={cur.rows} discs={cur.discs} flat />
        {:else}
          <p class="muted">{m.imp_no_candidates()}</p>
          {#if detail.fileNames?.length}
            <span class="label">{m.lo_d_files()}</span>
            <ul class="files mono">
              {#each detail.fileNames as f, i (i)}
                <li>{f}</li>
              {/each}
            </ul>
          {/if}
        {/if}
      </div>

      <form class="search" role="search" onsubmit={search}>
        <h3>{m.lo_d_search()}</h3>
        <label for="lo-q" class="muted small">{m.lo_d_search_label()}</label>
        <div class="line">
          <input id="lo-q" type="text" bind:value={query} autocomplete="off" />
          <button type="submit" class="btn btn-flat" disabled={searching || !!matching}>{m.lo_d_search_go()}</button>
        </div>
      </form>

      <div role="status" aria-live="polite" class="small muted">
        {#if searching}{m.lo_d_searching()}
        {:else if matching}{m.lo_d_comparing()}
        {:else if results}{results.length ? m.lo_d_results({ n: String(results.length) }) : m.lo_d_no_results()}{/if}
      </div>
      {#if results?.length}
        <ul class="results">
          {#each results as r (r.mbid)}
            <li>
              <div class="rel">
                <strong>{r.title}</strong>
                <span class="muted small">{[r.artist, facts(r), r.tracks ? m.imp_candidate_tracks({ n: String(r.tracks) }) : ""].filter(Boolean).join(" · ")}</span>
              </div>
              <button type="button" class="btn btn-flat btn-row" disabled={!!matching} aria-label={m.lo_a_aria({ action: m.lo_d_choose(), name: [r.title, facts(r)].filter(Boolean).join(" · ") })} onclick={() => choose(r.mbid)}>{m.lo_d_choose()}</button>
            </li>
          {/each}
        </ul>
      {/if}
    {/if}
  </div>

  {#snippet footer()}
    <div class="lo foot">
      {#if error}<p class="msg" role="alert">{error}</p>{/if}
      {#if asking}
        <div class="confirm" role="alertdialog" aria-label={m.lo_confirm_delete_one({ name: leftoverName(shown) })}>
          <span>{m.lo_confirm_delete_one({ name: leftoverName(shown) })}</span>
          <div class="buttons">
            <button type="button" class="btn btn-primary" disabled={busy} onclick={doDelete}>{m.lo_yes_delete()}</button>
            <button type="button" class="btn btn-quiet" use:focusOnShow onclick={() => (asking = false)}>{m.cancel()}</button>
          </div>
        </div>
      {:else}
        {#if !canImport || !canMove}<p class="muted small">{m.lo_d_blocked()}</p>{/if}
        {#if shown.library && importable}<p class="muted small">{m.lo_d_replaces()}</p>{/if}
        <div class="buttons end">
          <button type="button" class="btn btn-quiet" disabled={busy || !canMove} onclick={() => (asking = true)}>{m.lo_a_delete()}</button>
          <button type="button" class="btn btn-primary" disabled={busy || !!matching || !importable} onclick={doImport}>{replaces ? m.lo_a_replace() : m.lo_d_import()}</button>
        </div>
      {/if}
    </div>
  {/snippet}
</Modal>

<style>
  .content {
    display: contents;
  }
  .foot {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .end {
    justify-content: flex-end;
  }
  p,
  h3 {
    margin: 0;
  }
  h3 {
    font-size: 16px;
    font-weight: 600;
  }
  .small {
    font-size: 13px;
  }
  .mono {
    font-family: ui-monospace, "SFMono-Regular", Menlo, Consolas, monospace;
    font-size: 12.5px;
    overflow-wrap: anywhere;
  }
  .label {
    font-size: 13px;
    font-weight: 600;
    color: var(--fj-muted);
  }
  .msg {
    background: var(--fj-alt-tint);
    border-radius: 14px;
    padding: 12px 16px;
    font-size: 14px;
  }
  .why {
    list-style: none;
    margin: 0;
    font-weight: 600;
  }
  .compare {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .compare:focus {
    outline: none;
  }
  .cands-head {
    display: flex;
    flex-wrap: wrap;
    justify-content: space-between;
    gap: 4px 12px;
    font-size: 13px;
  }
  .cands {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .cand {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 2px;
    padding: 10px 16px;
    border-radius: 18px;
    border: 0;
    background: var(--fj-bg);
    text-align: left;
    max-width: 100%;
  }
  .cand[aria-pressed="true"] {
    background: var(--fj-tint);
  }
  .cand-main {
    font-weight: 600;
    font-size: 15px;
  }
  .cand-sub {
    font-size: 13px;
    color: var(--fj-muted);
  }
  .cand[aria-pressed="true"] .cand-sub {
    color: var(--fj-text);
  }
  .best {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    font-size: 12px;
    font-weight: 700;
  }
  .files {
    list-style: none;
    margin: 0;
    padding: 12px 16px;
    background: var(--fj-bg);
    border-radius: 14px;
    max-height: 220px;
    overflow-y: auto;
  }
  .search {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .line {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  /* The id outweighs the outlined style of text inputs in app.css. */
  .search input#lo-q {
    flex: 1 1 220px;
    width: auto;
    min-width: 0;
    border: 0;
    background: var(--fj-bg);
  }
  .results {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .results li {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    padding: 10px 0;
    border-top: 1px solid var(--fj-line);
  }
  .rel {
    display: flex;
    flex-direction: column;
    min-width: 0;
    overflow-wrap: anywhere;
  }
</style>
