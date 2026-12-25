<script lang="ts">
  // Tab "Downloads": live activity and the imports that wait for an admin.
  import { untrack } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, type Download, type ImportItem, type ListFilter } from "../../lib/api";
  import { downloadStatusText, etaText, importErrorText, importSummaryParts, isImporting, isLive, progressKnown } from "../../lib/downloads";
  import { ago, fileSize } from "../../lib/format";
  import { PagedItems } from "../../lib/paged.svelte";
  import { prefs } from "../../lib/prefs.svelte";
  import ImportReview from "./ImportReview.svelte";
  import MoreRows from "../ui/MoreRows.svelte";
  import StatusChip from "../ui/StatusChip.svelte";

  let { admin, online, onchange }: { admin: boolean; online: boolean; onchange: () => void } = $props();

  let filter = $state<ListFilter>("");
  const list = new PagedItems<Download>((limit, cursor) => api.downloads({ filter, limit, cursor }));
  let imports = $state<ImportItem[]>([]);

  async function loadImports() {
    if (!admin) return;
    try {
      imports = await api.imports();
    } catch {
      /* keep what is shown */
    }
  }

  $effect(() => {
    filter;
    untrack(() => list.reset());
  });
  $effect(() => {
    untrack(loadImports);
  });
  const filters = $derived<{ id: ListFilter; label: string }[]>([
    { id: "", label: m.req_filter_all() },
    { id: "active", label: m.req_filter_active() },
    { id: "failed", label: m.req_filter_failed() },
    { id: "done", label: m.req_filter_done() },
  ]);

  // Only this tab looks again while something is on its way. Blocked imports wait for a person, so they don't count.
  const busy = $derived(!!list.items?.some((d) => isLive(d) || d.status === "completed" || d.status === "importing" || d.status === "set_aside"));
  $effect(() => {
    if (!busy) return;
    const timer = setInterval(() => {
      if (document.hidden) return;
      list.refresh();
      loadImports();
    }, 4000);
    return () => clearInterval(timer);
  });

  const changed = () => {
    list.refresh();
    loadImports();
    onchange();
  };
  const failureText = (code: string) => {
    switch (code) {
      case "cancelled":
        return m.dl_reason_cancelled();
      case "not_in_complete_folder":
        return m.dl_reason_not_in_complete_folder();
      case "misfit":
        return m.dl_reason_misfit();
      case "single":
        return m.dl_reason_single();
      case "incomplete":
        return m.dl_reason_incomplete();
      case "import_discarded":
        return m.dl_reason_import_discarded();
      default:
        return code;
    }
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
</script>

<div class="panel">
  {#if admin && imports.length}
    <ImportReview items={imports} {online} onchange={changed} />
  {/if}

  <section aria-labelledby="req-activity">
    <h2 class="section-title" id="req-activity">{m.dl_activity()}</h2>
    <div class="filters" role="group" aria-label={m.req_filter_label()}>
      {#each filters as f (f.id)}
        <button type="button" aria-pressed={filter === f.id} onclick={() => (filter = f.id)}>{f.label}</button>
      {/each}
    </div>
    {#if list.items?.length}
      <ul class="card rows">
        {#each list.items as d (d.id)}
          <li class="row act">
            <div class="main">
              {#if d.albumId}
                <a class="title" href={`/albums/${d.albumId}`}>{d.album}</a>
              {:else}
                <span class="title">{d.album}</span>
              {/if}
              <span class="meta">{[d.artist, d.formatLabel, d.size > 0 ? fileSize(d.size, prefs.locale) : "", admin && d.client ? m.dl_via({ client: d.client }) : ""].filter(Boolean).join(" · ")}</span>
              {#if admin && d.title}<span class="meta rel">{d.title}{d.indexer ? ` · ${d.indexer}` : ""}</span>{/if}
              {#if isLive(d)}
                {#if progressKnown(d)}
                  <div class="dl-progress" role="progressbar" aria-label={m.dl_progress_aria({ title: d.album })} aria-valuemin="0" aria-valuemax="100" aria-valuenow={percent(d.progress)}>
                    <span style:width="{percent(d.progress)}%"></span>
                  </div>
                  <span class="meta small">{[`${percent(d.progress)} %`, speedText(d.speed), d.eta > 0 ? m.dl_eta({ time: etaText(d.eta) }) : ""].filter(Boolean).join(" · ")}</span>
                {:else}
                  <span class="meta small">{m.dl_progress_unknown()}</span>
                {/if}
              {:else if d.status === "failed" && admin && d.error}
                <span class="meta small err wrap">{failureText(d.error)}</span>
              {:else if d.status === "set_aside" && admin}
                <span class="meta small wrap">{m.dl_set_aside_hint()}</span>
              {:else if d.status === "completed" && admin && d.error}
                <span class="meta small err">{importErrorText(d.error)}</span>
              {:else if d.status === "imported" && admin && importSummaryParts(d.summary).length}
                <span class="meta small wrap">{[d.completedAt ? ago(d.completedAt, prefs.locale) : ago(d.updatedAt, prefs.locale), ...importSummaryParts(d.summary)].join(" · ")}</span>
              {:else}
                <span class="meta small">{d.completedAt ? ago(d.completedAt, prefs.locale) : ago(d.updatedAt, prefs.locale)}</span>
              {/if}
            </div>
            <div class="side">
              <StatusChip tone={activityTone(d)} label={d.status === "downloading" && progressKnown(d) ? m.dl_s_downloading({ percent: String(percent(d.progress)) }) : d.status === "import_blocked" && !admin ? m.dl_s_importing() : downloadStatusText[d.status]()} />
              {#if d.albumId}
                <a class="btn open-album" href={`/albums/${d.albumId}`} aria-label={m.dl_open_album_aria({ title: d.album })}>{m.dl_open_album()}</a>
              {/if}
            </div>
          </li>
        {/each}
      </ul>
      <MoreRows {list} />
    {:else if list.items}
      <p class="muted">{filter ? m.req_filter_empty() : m.dl_activity_empty()}</p>
    {:else if list.failed}
      <MoreRows {list} />
    {/if}
  </section>
</div>

<style>
  .open-album {
    background: var(--fj-tint);
    color: var(--fj-text);
  }
</style>
