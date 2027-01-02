<script lang="ts">
  // The person's own wishes and what became of them.
  import { m } from "../../lib/paraglide/messages.js";
  import { api, type AcqRequest, type RequestStatus, type WantedAlbum } from "../../lib/api";
  import { wantedChip } from "../../lib/downloads";
  import { prefs } from "../../lib/prefs.svelte";
  import { OVERVIEW_LIMIT } from "../../lib/requestsPage";
  import { toast } from "../../lib/toast.svelte";
  import MoreRows from "../ui/MoreRows.svelte";
  import StatusChip from "../ui/StatusChip.svelte";
  import type { Board } from "./board.svelte";
  import RequestGroup from "./RequestGroup.svelte";
  import RequestThumb from "./RequestThumb.svelte";

  let { board, overview, online }: { board: Board; overview: boolean; online: boolean } = $props();

  const list = $derived(board.mine);

  // The wanted albums behind my approved wishes, for their status chips.
  let wantedByMbid = $state(new Map<string, WantedAlbum>());
  async function loadWanted(items: AcqRequest[]) {
    const ids = [...new Set(items.filter((r) => r.status === "approved" && r.kind === "album" && r.releaseGroupMbid).map((r) => r.releaseGroupMbid!))];
    const chunks: string[][] = [];
    for (let i = 0; i < ids.length; i += 100) chunks.push(ids.slice(i, i + 100));
    try {
      const pages = await Promise.all(chunks.map((c) => api.wanted({ mbids: c })));
      wantedByMbid = new Map(pages.flatMap((p) => p.items).map((w) => [w.mbid, w]));
    } catch {
      /* the chips fall back to the status of the request */
    }
  }
  $effect(() => {
    if (list.items) loadWanted(list.items);
  });

  // Removing: a pending wish is withdrawn right away, anything else asks first.
  let confirmRemove = $state<number | "done" | null>(null);
  const withdraw = (r: AcqRequest) => board.guarded(() => api.removeRequest(r.id));
  async function remove(r: AcqRequest) {
    confirmRemove = null;
    if (await board.guarded(() => api.removeRequest(r.id))) toast.show(m.req_removed());
  }
  async function removeDone() {
    confirmRemove = null;
    if (await board.guarded(() => api.removeDoneRequests())) toast.show(m.req_removed_many());
  }
  const removeText = (r: AcqRequest) =>
    r.status === "approved" ? (r.kind === "album" ? m.req_remove_confirm_album() : m.req_remove_confirm_artist()) : m.req_remove_confirm_plain();
  // Wishes the bulk action removes: everything but open ones and albums still on
  // their way. Further pages may hold some too.
  const hasDone = $derived(
    !!list.items?.some(
      (r) =>
        r.status === "rejected" ||
        r.status === "cancelled" ||
        (r.status === "approved" && (r.kind === "artist" || !r.releaseGroupMbid || !wantedByMbid.has(r.releaseGroupMbid) || wantedByMbid.get(r.releaseGroupMbid)!.status === "imported")),
    ) || list.hasMore,
  );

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
</script>

<RequestGroup group="mine" title={m.req_mine()} count={list.total} {overview}>
  {#if list.items?.length}
    <ul class="card rows">
      {#each list.items.slice(0, overview ? OVERVIEW_LIMIT : undefined) as r (r.id)}
        {@const wanted = r.status === "approved" && r.kind === "album" && r.releaseGroupMbid ? wantedByMbid.get(r.releaseGroupMbid) : undefined}
        <li class="row">
          <RequestThumb request={r} {online} />
          <div class="main">
            <span class="title">{r.title}</span>
            <span class="meta" class:wrap={r.past}>
              {r.kind === "album" ? `${r.artist} · ` : `${m.req_kind_artist()} · `}{dateFmt.format(new Date(r.createdAt))}{r.decidedBy && r.status !== "pending" ? ` · ${m.req_by({ name: r.decidedBy.name })}` : ""}{r.past ? ` · ${m.req_with_past()}` : ""}
            </span>
            {#if r.note}<span class="meta quote">{m.req_note({ note: r.note })}</span>{/if}
            {#if confirmRemove === r.id}
              <div class="confirm">
                <span>{removeText(r)}</span>
                <button type="button" class="btn btn-secondary" onclick={() => remove(r)}>{m.req_remove_yes()}</button>
                <button type="button" class="btn btn-quiet" onclick={() => (confirmRemove = null)}>{m.cancel()}</button>
              </div>
            {/if}
          </div>
          <div class="side">
            {#if wanted}
              {@const chip = wantedChip(wanted, board.admin)}
              <StatusChip tone={chip.tone} label={chip.label} />
            {:else}
              <StatusChip tone={statusTone[r.status]} label={statusText[r.status]()} />
            {/if}
            {#if r.status === "pending"}
              <button type="button" class="btn btn-quiet" onclick={() => withdraw(r)}>{m.req_cancel()}</button>
            {:else if confirmRemove !== r.id}
              <button type="button" class="btn btn-quiet" aria-label={m.req_remove_aria_wish({ title: r.title })} onclick={() => (confirmRemove = r.id)}>{m.req_remove()}</button>
            {/if}
          </div>
        </li>
      {/each}
    </ul>
  {:else if list.items}
    <p class="muted">{m.req_mine_empty()}</p>
  {/if}
  {#if !overview || list.failed}<MoreRows {list} />{/if}
  {#if list.items?.length && hasDone}
    {#if confirmRemove === "done"}
      <div class="confirm foot">
        <span>{m.req_remove_done_confirm()}</span>
        <button type="button" class="btn btn-secondary" onclick={removeDone}>{m.req_remove_done_yes()}</button>
        <button type="button" class="btn btn-quiet" onclick={() => (confirmRemove = null)}>{m.cancel()}</button>
      </div>
    {:else}
      <button type="button" class="btn btn-quiet bulk" onclick={() => (confirmRemove = "done")}>{m.req_remove_done()}</button>
    {/if}
  {/if}
</RequestGroup>
