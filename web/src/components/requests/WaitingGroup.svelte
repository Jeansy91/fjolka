<script lang="ts">
  // What waits for a decision: requests, blocked imports and failed albums for
  // admins; their own open wishes for members.
  import { tick } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, releaseCoverUrl } from "../../lib/api";
  import { importReasonText } from "../../lib/downloads";
  import { groupPath, OVERVIEW_LIMIT, splitLimit } from "../../lib/requestsPage";
  import Cover from "../library/Cover.svelte";
  import MoreRows from "../ui/MoreRows.svelte";
  import type { Board } from "./board.svelte";
  import ImportReview from "./ImportReview.svelte";
  import PendingRow from "./PendingRow.svelte";
  import RequestGroup from "./RequestGroup.svelte";
  import RowMenu from "./RowMenu.svelte";
  import WantedRow from "./WantedRow.svelte";

  let {
    board,
    overview,
    online,
    importId = null,
  }: {
    board: Board;
    overview: boolean;
    online: boolean;
    /** The import the overview led here for. */
    importId?: number | null;
  } = $props();

  const admin = $derived(board.admin);
  const pending = $derived(board.pending.items ?? []);
  const imports = $derived(admin ? (board.imports.items ?? []) : []);
  const failed = $derived(admin ? (board.failed.items ?? []) : []);
  const shown = $derived(splitLimit([pending.length, imports.length, failed.length], OVERVIEW_LIMIT));
  const lists = $derived(admin ? [board.pending, board.imports, board.failed] : [board.pending]);
  const title = $derived(admin ? m.req_group_waiting() : m.req_s_pending());
  const empty = $derived(!board.count("waiting") && lists.every((l) => l.items && !l.failed));

  // Once, and not when going back to where the person had scrolled to.
  let jumped = false;
  $effect(() => {
    if (overview || jumped || !importId || !board.ready) return;
    jumped = true;
    if ((history.state as { y?: number } | null)?.y) return;
    tick().then(() => document.getElementById(`import-${importId}`)?.scrollIntoView());
  });
</script>

{#if overview}
  <RequestGroup group="waiting" {title} count={board.count("waiting")} {overview}>
    {#if shown.some(Boolean)}
      <ul class="card rows">
        {#each pending.slice(0, shown[0]) as r (r.id)}
          <PendingRow {board} request={r} {online} />
        {/each}
        {#each imports.slice(0, shown[1]) as it (it.id)}
          {@const href = `${groupPath("waiting")}?import=${it.id}`}
          <li class="row">
            <Cover albumId={it.mbid.charCodeAt(0) + it.mbid.charCodeAt(1)} hasCover={online} src={releaseCoverUrl(it.mbid)} size="48px" radius="12px" />
            <div class="main">
              <span class="title">{it.album}</span>
              <span class="meta">{it.artist}</span>
              {#if it.report.reasons.length}<span class="meta small wrap">{importReasonText(it.report.reasons[0])}</span>{/if}
            </div>
            <div class="side">
              <a class="btn btn-primary" {href} aria-label={m.req_review_aria({ title: it.album })}>{m.req_review()}</a>
              <RowMenu name={it.album} items={[{ label: m.req_remove(), aria: m.req_remove_aria({ name: it.album }), onpick: () => board.guarded(() => api.removeWanted(it.mbid)) }]} />
            </div>
          </li>
        {/each}
        {#each failed.slice(0, shown[2]) as w (w.mbid)}
          <WantedRow {board} wanted={w} {online} />
        {/each}
      </ul>
    {/if}
    {#each lists as list, i (i)}
      {#if list.failed}<MoreRows {list} />{/if}
    {/each}
  </RequestGroup>
{:else}
  {#if pending.length || board.pending.failed}
    <section aria-label={admin ? m.req_approvals() : title}>
      {#if admin}<h2 class="section-title">{m.req_approvals()}</h2>{/if}
      <ul class="card rows">
        {#each pending as r (r.id)}
          <PendingRow {board} request={r} {online} />
        {/each}
      </ul>
      <MoreRows list={board.pending} />
    </section>
  {/if}
  {#if imports.length}
    <ImportReview items={imports} {online} onchange={board.reload} />
  {:else if admin && board.imports.failed}
    <section><MoreRows list={board.imports} /></section>
  {/if}
  {#if admin && (failed.length || board.failed.failed)}
    <section aria-label={m.req_filter_failed()}>
      <h2 class="section-title">{m.req_filter_failed()}</h2>
      <ul class="card rows">
        {#each failed as w (w.mbid)}
          <WantedRow {board} wanted={w} {online} />
        {/each}
      </ul>
      <MoreRows list={board.failed} />
    </section>
  {/if}
  {#if empty}
    <section><p class="muted">{admin ? m.req_empty_waiting() : m.req_empty_approval()}</p></section>
  {/if}
{/if}
