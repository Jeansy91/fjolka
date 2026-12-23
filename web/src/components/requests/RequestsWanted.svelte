<script lang="ts">
  // Tab "Gesucht": the wanted albums with what is happening to them.
  import { untrack } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { api, releaseCoverUrl, type ListFilter, type WantedAlbum } from "../../lib/api";
  import { etaText, isLive, isImporting, progressKnown, wantedChip } from "../../lib/downloads";
  import { ago, fileSize } from "../../lib/format";
  import { PagedItems } from "../../lib/paged.svelte";
  import { prefs } from "../../lib/prefs.svelte";
  import { requests } from "../../lib/requests.svelte";
  import { toast } from "../../lib/toast.svelte";
  import Cover from "../library/Cover.svelte";
  import MoreRows from "../ui/MoreRows.svelte";
  import ReleaseSearchDialog from "./ReleaseSearchDialog.svelte";
  import StatusChip from "../ui/StatusChip.svelte";

  let { admin, online, configured, onchange }: { admin: boolean; online: boolean; configured: boolean; onchange: () => void } = $props();

  let filter = $state<ListFilter>("");
  const list = new PagedItems<WantedAlbum>((limit, cursor) => api.wanted({ filter, limit, cursor }));
  $effect(() => {
    filter;
    untrack(() => list.reset());
  });
  const filters = $derived<{ id: ListFilter; label: string }[]>([
    { id: "", label: m.req_filter_all() },
    { id: "active", label: m.req_filter_active() },
    { id: "failed", label: m.req_filter_failed() },
    { id: "done", label: m.req_filter_done() },
  ]);

  // While something is being searched or downloaded, look again every few seconds.
  const busy = $derived(!!list.items?.some((w) => w.status === "searching" || (w.status === "wanted" && w.detail === "trying_next") || (w.download && (isLive(w.download) || isImporting(w.download)))));
  $effect(() => {
    if (!busy) return;
    const timer = setInterval(() => {
      if (!document.hidden) list.refresh();
    }, 4000);
    return () => clearInterval(timer);
  });

  const reload = () => {
    list.refresh();
    onchange();
  };
  async function guarded(fn: () => Promise<unknown>) {
    try {
      await fn();
    } catch (e) {
      toast.show(requests.errorText(e));
    }
    reload();
  }

  let searchFor = $state<WantedAlbum | null>(null);
  let confirmCancel = $state<string | null>(null);
  const cancelDownload = (id: number) =>
    guarded(async () => {
      await api.cancelDownload(id, true);
      confirmCancel = null;
    });
  const retry = (w: WantedAlbum) => guarded(() => api.retryWanted(w.mbid, true));
  const removeWanted = (w: WantedAlbum) => guarded(() => api.removeWanted(w.mbid));
  const grabbed = () => {
    searchFor = null;
    reload();
  };
  const percent = (f: number) => Math.round(f * 100);
  const speedText = (bytes: number) => (bytes > 0 ? `${fileSize(bytes, prefs.locale)}/s` : "");
</script>

<div class="panel">
  <section aria-labelledby="req-wanted">
    <h2 class="section-title" id="req-wanted">{m.req_wanted()}</h2>
    {#if admin && !configured && (list.items?.length || filter)}
      <p class="note">{m.dl_setup_hint()} <a class="link" href="/admin/downloads">{m.dl_setup_link()}</a></p>
    {/if}
    <div class="filters" role="group" aria-label={m.req_filter_label()}>
      {#each filters as f (f.id)}
        <button type="button" aria-pressed={filter === f.id} onclick={() => (filter = f.id)}>{f.label}</button>
      {/each}
    </div>
    {#if list.items?.length}
      <ul class="card rows">
        {#each list.items as w (w.mbid)}
          {@const chip = wantedChip(w, admin)}
          {@const d = w.download}
          <li class="row wrow">
            <Cover albumId={w.mbid.charCodeAt(0) + w.mbid.charCodeAt(1)} hasCover={online} src={releaseCoverUrl(w.mbid)} size="48px" radius="12px" />
            <div class="main">
              <span class="title">{w.title}</span>
              <span class="meta">{[w.artist, w.year, w.upgrade ? m.req_upgrade_tag() : "", w.source === "discovery" ? m.req_source_discovery() : "", w.source === "catalog" ? m.req_source_catalog() : "", w.requestedBy ? m.req_by({ name: w.requestedBy.name }) : ""].filter(Boolean).join(" · ")}</span>
              {#if d && (d.status === "downloading" || d.status === "queued")}
                {#if progressKnown(d)}
                  <div class="dl-progress" role="progressbar" aria-label={m.dl_progress_aria({ title: w.title })} aria-valuemin="0" aria-valuemax="100" aria-valuenow={percent(d.progress)}>
                    <span style:width="{percent(d.progress)}%"></span>
                  </div>
                  <span class="meta small">{[d.formatLabel, speedText(d.speed), d.eta > 0 ? m.dl_eta({ time: etaText(d.eta) }) : ""].filter(Boolean).join(" · ")}</span>
                {:else}
                  <span class="meta small">{[d.formatLabel, m.dl_progress_unknown()].filter(Boolean).join(" · ")}</span>
                {/if}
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
                {#if !d || d.status === "failed" || d.status === "set_aside"}
                  <button type="button" class="btn btn-secondary" aria-label={m.dl_manual_search_aria({ title: w.title })} onclick={() => (searchFor = w)}>{m.dl_manual_search()}</button>
                {/if}
                <button type="button" class="btn btn-quiet" aria-label={m.req_remove_aria({ name: w.title })} onclick={() => removeWanted(w)}>{m.req_remove()}</button>
              {/if}
            </div>
          </li>
        {/each}
      </ul>
      <MoreRows {list} />
    {:else if list.items}
      <p class="muted">{filter ? m.req_filter_empty() : m.req_wanted_empty()}</p>
    {:else if list.failed}
      <MoreRows {list} />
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
