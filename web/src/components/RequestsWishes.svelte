<script lang="ts">
  // Tab "Wünsche": requests waiting for a decision (admin), my wishes and what reached my library.
  import { untrack } from "svelte";
  import { m } from "../lib/paraglide/messages.js";
  import { api, releaseCoverUrl, type AcqRequest, type Arrival, type RequestStatus, type WantedAlbum } from "../lib/api";
  import { wantedChip } from "../lib/downloads";
  import { ago } from "../lib/format";
  import { PagedItems } from "../lib/paged.svelte";
  import { prefs } from "../lib/prefs.svelte";
  import { requests } from "../lib/requests.svelte";
  import { toast } from "../lib/toast.svelte";
  import Cover from "./Cover.svelte";
  import MoreRows from "./MoreRows.svelte";
  import NameTile from "./NameTile.svelte";
  import StatusChip from "./StatusChip.svelte";

  let { admin, online, onchange }: { admin: boolean; online: boolean; onchange: () => void } = $props();

  const pending = new PagedItems<AcqRequest>((limit, cursor) => api.requests({ scope: "all", status: "pending", limit, cursor }), 200);
  const mine = new PagedItems<AcqRequest>((limit, cursor) => api.requests({ limit, cursor }), 200);
  const arrivals = new PagedItems<Arrival>((limit, cursor) => api.arrivals(limit, cursor), 200);

  // The wanted albums behind my approved wishes, for their status chips.
  let wantedByMbid = $state(new Map<string, WantedAlbum>());
  async function loadWanted(list: AcqRequest[]) {
    const ids = [...new Set(list.filter((r) => r.status === "approved" && r.kind === "album" && r.releaseGroupMbid).map((r) => r.releaseGroupMbid!))];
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
    const isAdmin = admin;
    untrack(() => {
      if (isAdmin) pending.reset();
      mine.reset();
      arrivals.reset();
    });
  });
  $effect(() => {
    if (mine.items) loadWanted(mine.items);
  });

  const reload = () => {
    pending.refresh();
    mine.refresh();
    onchange();
    requests.loadInfo();
  };

  async function guarded(fn: () => Promise<unknown>) {
    try {
      await fn();
    } catch (e) {
      toast.show(requests.errorText(e));
    }
    reload();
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

<div class="panel">
  {#if admin}
    <section aria-labelledby="req-approvals">
      <h2 class="section-title" id="req-approvals">
        {m.req_approvals()}
        {#if pending.total}<span class="count num" aria-label={String(pending.total)}>{pending.total}</span>{/if}
      </h2>
      {#if pending.items?.length}
        <ul class="card rows">
          {#each pending.items as r (r.id)}
            <li class="row">
              {@render thumb(r)}
              <div class="main">
                <span class="title">{r.title}</span>
                <span class="meta">
                  {r.kind === "album" ? `${r.artist} · ` : ""}{m.req_by({ name: r.user.name })} · {ago(r.createdAt, prefs.locale)}
                </span>
                {#if rejecting === r.id}
                  <form
                    class="reason"
                    onsubmit={(e) => {
                      e.preventDefault();
                      reject(r);
                    }}
                  >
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
                  <button
                    type="button"
                    class="btn btn-secondary"
                    onclick={() => {
                      rejecting = r.id;
                      reason = "";
                    }}>{m.req_reject()}</button
                  >
                </div>
              {/if}
            </li>
          {/each}
        </ul>
        <MoreRows list={pending} />
      {:else if pending.items}
        <p class="muted">{m.req_approvals_empty()}</p>
      {/if}
    </section>
  {/if}

  <section aria-labelledby="req-mine">
    <h2 class="section-title" id="req-mine">{m.req_mine()}</h2>
    {#if mine.items === null}
      <div class="card rows" aria-hidden="true"><div class="row"><span class="sk-line"></span></div></div>
    {:else if mine.items.length}
      <ul class="card rows">
        {#each mine.items as r (r.id)}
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
      <MoreRows list={mine} />
    {:else}
      <p class="muted">{m.req_mine_empty()}</p>
    {/if}
  </section>

  {#if arrivals.items?.length}
    <section aria-labelledby="req-arrivals">
      <h2 class="section-title" id="req-arrivals">{m.req_arrivals_title()}</h2>
      <ul class="card rows">
        {#each arrivals.items as a (a.mbid)}
          <li class="row">
            <a class="cover-link" href={`/albums/${a.library.id}`} tabindex="-1" aria-hidden="true">
              <Cover albumId={a.library.id} hasCover={a.library.hasCover} rev={a.library.coverRev} size="48px" radius="12px" />
            </a>
            <div class="main">
              <a class="title" href={`/albums/${a.library.id}`}>{a.title}</a>
              <span class="meta">{[a.artist, m.req_arrival_when({ when: ago(a.importedAt, prefs.locale) }), a.source === "discovery" ? m.req_arrival_auto() : ""].filter(Boolean).join(" · ")}</span>
            </div>
            <div class="side"><StatusChip tone="ok" label={m.req_in_library()} /></div>
          </li>
        {/each}
      </ul>
      <MoreRows list={arrivals} />
      <p class="muted hint">{m.req_arrivals_hint()}</p>
    </section>
  {/if}
</div>

{#snippet thumb(r: AcqRequest)}
  {#if r.kind === "album" && r.releaseGroupMbid}
    <Cover albumId={r.id} hasCover={online} src={releaseCoverUrl(r.releaseGroupMbid)} size="48px" radius="12px" />
  {:else}
    <NameTile name={r.title} size="48px" />
  {/if}
{/snippet}
