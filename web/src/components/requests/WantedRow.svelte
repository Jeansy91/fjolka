<script lang="ts">
  // A wanted album: what is happening to it and what an admin can do.
  import { m } from "../../lib/paraglide/messages.js";
  import { api, releaseCoverUrl, type WantedAlbum } from "../../lib/api";
  import { etaText, importErrorText, isLive, progressKnown, wantedChip } from "../../lib/downloads";
  import { ago, fileSize } from "../../lib/format";
  import { prefs } from "../../lib/prefs.svelte";
  import Cover from "../library/Cover.svelte";
  import StatusChip from "../ui/StatusChip.svelte";
  import type { Board } from "./board.svelte";
  import RowMenu from "./RowMenu.svelte";

  let {
    board,
    wanted: w,
    online,
    details = false,
  }: {
    board: Board;
    wanted: WantedAlbum;
    online: boolean;
    /** Also the release being loaded (admins, the group's own view). */
    details?: boolean;
  } = $props();

  const admin = $derived(board.admin);
  const d = $derived(w.download);
  const live = $derived(!!d && isLive(d));
  const failed = $derived(w.status === "failed");
  const chip = $derived(wantedChip(w, admin));
  const percent = $derived(d ? Math.round(d.progress * 100) : 0);
  const speed = $derived(d && d.speed > 0 ? `${fileSize(d.speed, prefs.locale)}/s` : "");

  const meta = $derived(
    [
      w.artist,
      w.year,
      w.upgrade ? m.req_upgrade_tag() : "",
      w.source === "discovery" ? m.req_source_discovery() : "",
      w.source === "catalog" ? m.req_source_catalog() : "",
      w.requestedBy ? m.req_by({ name: w.requestedBy.name }) : "",
      w.status === "wanted" && w.detail !== "waits_for_album" && w.nextSearchAt && w.attempts > 0 ? m.req_next_search({ when: ago(w.nextSearchAt, prefs.locale) }) : "",
    ]
      .filter(Boolean)
      .join(" · "),
  );
  const release = $derived(
    details && d
      ? [d.title, d.indexer, d.client ? m.dl_via({ client: d.client }) : "", d.size ? fileSize(d.size, prefs.locale) : ""].filter(Boolean).join(" · ")
      : "",
  );

  let confirmCancel = $state(false);
  const cancelDownload = (id: number) =>
    board.guarded(async () => {
      await api.cancelDownload(id, true);
      confirmCancel = false;
    });
  const retry = () => board.guarded(() => api.retryWanted(w.mbid, true));

  const menu = $derived([
    ...(live ? [{ label: m.dl_cancel(), aria: m.dl_cancel_aria({ title: w.title }), onpick: () => (confirmCancel = true) }] : []),
    ...(!d || d.status === "failed" || d.status === "set_aside"
      ? [{ label: m.dl_manual_search(), aria: m.dl_manual_search_aria({ title: w.title }), onpick: () => (board.searchFor = w) }]
      : []),
    { label: m.req_remove(), aria: m.req_remove_aria({ name: w.title }), onpick: () => board.guarded(() => api.removeWanted(w.mbid)) },
  ]);
</script>

<li class="row">
  <Cover albumId={w.mbid.charCodeAt(0) + w.mbid.charCodeAt(1)} hasCover={online} src={releaseCoverUrl(w.mbid)} size="48px" radius="12px" />
  <div class="main">
    <span class="title">{w.title}</span>
    <span class="meta">{meta}</span>
    {#if d && live}
      {#if progressKnown(d)}
        <div class="dl-progress" role="progressbar" aria-label={m.dl_progress_aria({ title: w.title })} aria-valuemin="0" aria-valuemax="100" aria-valuenow={percent}>
          <span style:width="{percent}%"></span>
        </div>
        <span class="meta small">{[d.formatLabel, speed, d.eta > 0 ? m.dl_eta({ time: etaText(d.eta) }) : ""].filter(Boolean).join(" · ")}</span>
      {:else}
        <span class="meta small">{[d.formatLabel, m.dl_progress_unknown()].filter(Boolean).join(" · ")}</span>
      {/if}
    {:else if d && d.status === "completed"}
      <span class="meta small">{[d.formatLabel, m.dl_waiting_import()].filter(Boolean).join(" · ")}</span>
      {#if admin && d.error}<span class="meta small err wrap">{importErrorText(d.error)}</span>{/if}
    {:else if d && (d.status === "importing" || d.status === "import_blocked")}
      <span class="meta small">{[d.formatLabel, admin && d.status === "import_blocked" ? m.dl_s_import_blocked() : m.dl_s_importing()].filter(Boolean).join(" · ")}</span>
    {:else if w.status === "wanted" && w.detail === "waits_for_album"}
      <span class="meta small wrap">{m.dl_waits_for_album()}</span>
    {:else if failed}
      <span class="meta small wrap">{w.detail === "cancelled" ? m.dl_reason_cancelled() : m.dl_reason_failed()}</span>
    {/if}
    {#if release}<span class="meta small wrap">{release}</span>{/if}
    {#if confirmCancel && d}
      <div class="confirm">
        <span>{m.dl_cancel_confirm()}</span>
        <button type="button" class="btn btn-secondary" onclick={() => cancelDownload(d.id)}>{m.dl_cancel_confirm_yes()}</button>
        <button type="button" class="btn btn-quiet" onclick={() => (confirmCancel = false)}>{m.cancel()}</button>
      </div>
    {/if}
  </div>
  {#if !failed || admin}
    <div class="side">
      {#if !failed}<StatusChip tone={chip.tone} label={chip.label} />{/if}
      {#if admin}
        {#if failed}
          <button type="button" class="btn btn-secondary" aria-label={m.dl_retry_aria({ title: w.title })} onclick={retry}>{m.dl_retry()}</button>
        {/if}
        <RowMenu name={w.title} items={menu} />
      {/if}
    </div>
  {/if}
</li>
