<script lang="ts">
  // The downloads of the last days; the group's view can filter them.
  import { untrack } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import type { Download, ListFilter } from "../../lib/api";
  import { downloadStatusText, importErrorText, importSummaryParts } from "../../lib/downloads";
  import { ago, fileSize } from "../../lib/format";
  import { prefs } from "../../lib/prefs.svelte";
  import { OVERVIEW_LIMIT } from "../../lib/requestsPage";
  import MoreRows from "../ui/MoreRows.svelte";
  import StatusChip from "../ui/StatusChip.svelte";
  import type { Board } from "./board.svelte";
  import RequestGroup from "./RequestGroup.svelte";

  let { board, overview }: { board: Board; overview: boolean } = $props();

  const admin = $derived(board.admin);
  const list = $derived(board.downloads);
  const filters = $derived<{ id: ListFilter; label: string }[]>([
    { id: "past", label: m.req_filter_all() },
    { id: "done", label: m.req_filter_done() },
    { id: "failed", label: m.req_filter_failed() },
  ]);
  function pick(filter: ListFilter) {
    if (filter === board.downloadFilter) return;
    board.downloadFilter = filter;
    untrack(() => list.reset());
  }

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
  const tone = (d: Download): "ok" | "wait" | "muted" => (d.status === "failed" ? "muted" : d.status === "imported" ? "ok" : "wait");
  const when = (d: Download) => ago(d.completedAt ?? d.updatedAt, prefs.locale);
</script>

<RequestGroup group="downloads" title={m.req_group_downloads()} count={list.total} {overview}>
  {#if !overview}
    <div class="filters" role="group" aria-label={m.req_filter_label()}>
      {#each filters as f (f.id)}
        <button type="button" aria-pressed={board.downloadFilter === f.id} onclick={() => pick(f.id)}>{f.label}</button>
      {/each}
    </div>
  {/if}
  {#if list.items?.length}
    <ul class="card rows">
      {#each list.items.slice(0, overview ? OVERVIEW_LIMIT : undefined) as d (d.id)}
        <li class="row act">
          <div class="main">
            {#if d.albumId}
              <a class="title" href={`/albums/${d.albumId}`}>{d.album}</a>
            {:else}
              <span class="title">{d.album}</span>
            {/if}
            <span class="meta">{[d.artist, d.formatLabel, d.size > 0 ? fileSize(d.size, prefs.locale) : "", admin && d.client ? m.dl_via({ client: d.client }) : ""].filter(Boolean).join(" · ")}</span>
            {#if admin && d.title}<span class="meta rel">{d.title}{d.indexer ? ` · ${d.indexer}` : ""}</span>{/if}
            {#if d.status === "failed" && admin && d.error}
              <span class="meta small err wrap">{failureText(d.error)}</span>
            {:else if d.status === "set_aside" && admin}
              <span class="meta small wrap">{m.dl_set_aside_hint()}</span>
            {:else if d.status === "completed" && admin && d.error}
              <span class="meta small err wrap">{importErrorText(d.error)}</span>
            {:else if d.status === "imported" && admin && importSummaryParts(d.summary).length}
              <span class="meta small wrap">{[when(d), ...importSummaryParts(d.summary)].join(" · ")}</span>
            {:else}
              <span class="meta small">{when(d)}</span>
            {/if}
          </div>
          <div class="side">
            <StatusChip tone={tone(d)} label={downloadStatusText[d.status]()} />
            {#if d.albumId}
              <a class="btn open-album" href={`/albums/${d.albumId}`} aria-label={m.dl_open_album_aria({ title: d.album })}>{m.dl_open_album()}</a>
            {/if}
          </div>
        </li>
      {/each}
    </ul>
  {:else if list.items}
    <p class="muted">{board.downloadFilter === "past" ? m.dl_activity_empty() : m.req_filter_empty()}</p>
  {/if}
  {#if !overview || list.failed}<MoreRows {list} />{/if}
</RequestGroup>

<style>
  .open-album {
    background: var(--fj-tint);
    color: var(--fj-text);
  }
</style>
