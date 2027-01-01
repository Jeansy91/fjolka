<script lang="ts">
  // "Import prüfen" (admin): downloads that are finished but that the importer
  // won't file without a decision. Shows why, the releases it compared with and
  // how the files fit their tracks.
  import { m } from "../../lib/paraglide/messages.js";
  import { api, releaseCoverUrl, type ImportCandidate, type ImportItem } from "../../lib/api";
  import { importReasonText } from "../../lib/downloads";
  import { toast } from "../../lib/toast.svelte";
  import { requests } from "../../lib/requests.svelte";
  import Cover from "../library/Cover.svelte";
  import ImportCompare from "./ImportCompare.svelte";
  import MusicBrainzLink from "../library/MusicBrainzLink.svelte";
  import ReleasePicker from "./ReleasePicker.svelte";
  import RowMenu from "./RowMenu.svelte";
  import ReleaseSearchDialog from "./ReleaseSearchDialog.svelte";
  import StatusChip from "../ui/StatusChip.svelte";

  let { items, online = true, onchange }: { items: ImportItem[]; online?: boolean; onchange: () => void } = $props();

  // The release shown for each download; the best one until somebody picks another.
  let picked = $state<Record<number, string>>({});
  let confirmDiscard = $state<number | null>(null);
  let busy = $state<number | null>(null);
  let searchFor = $state<ImportItem | null>(null);

  function grabbed() {
    searchFor = null;
    onchange();
  }

  const candidates = (it: ImportItem) => it.report.candidates ?? [];
  function shown(it: ImportItem): ImportCandidate | undefined {
    const list = candidates(it);
    return list.find((c) => c.mbid === picked[it.id]) ?? list.find((c) => c.best) ?? list[0];
  }

  async function act(it: ImportItem, fn: () => Promise<unknown>, done?: string) {
    busy = it.id;
    try {
      await fn();
      if (done) toast.show(done);
    } catch (e) {
      toast.show(requests.errorText(e));
    } finally {
      busy = null;
      confirmDiscard = null;
      onchange();
    }
  }

  const label = (c: ImportCandidate) => [c.date?.slice(0, 4), c.country, c.format, c.disambiguation].filter(Boolean).join(" · ");
</script>

<section aria-labelledby="req-import">
  <h2 class="section-title" id="req-import">
    {m.imp_review_title()}
    <span class="count num" aria-label={String(items.length)}>{items.length}</span>
  </h2>
  <p class="muted lead">{m.imp_review_hint()}</p>
  <ul class="list">
    {#each items as it (it.id)}
      {@const cur = shown(it)}
      <li class="card item" id={`import-${it.id}`}>
        <div class="top">
          <Cover albumId={it.mbid.charCodeAt(0) + it.mbid.charCodeAt(1)} hasCover={online} src={releaseCoverUrl(it.mbid)} size="56px" radius="12px" />
          <div class="who">
            <strong class="album">{it.album}</strong>
            <span class="info">{[it.artist, it.formatLabel, m.imp_files({ n: String(it.report.files) })].filter(Boolean).join(" · ")}</span>
            {#if it.title}<span class="info rel">{it.title}</span>{/if}
          </div>
          <div class="more">
            <RowMenu name={it.album} items={[{ label: m.req_remove(), aria: m.req_remove_aria({ name: it.album }), onpick: () => act(it, () => api.removeWanted(it.mbid)) }]} />
          </div>
        </div>

        <div class="why">
          <span class="label">{m.imp_why()}</span>
          <ul>
            {#each it.report.reasons as r, i (i)}
              <li>{importReasonText(r)}</li>
            {/each}
          </ul>
        </div>

        {#if candidates(it).length}
          <div class="cands">
            <div class="cands-head">
              <span class="label" id={`cands-${it.id}`}>{m.imp_candidates()}</span>
              {#if cur}<MusicBrainzLink kind="release" mbid={cur.mbid} name={[cur.title, label(cur)].filter(Boolean).join(" · ")} />{/if}
            </div>
            <ReleasePicker candidates={candidates(it)} current={cur?.mbid ?? ""} labelledby={`cands-${it.id}`} onpick={(mbid) => (picked[it.id] = mbid)} />
          </div>
          {#if cur}
            <ImportCompare rows={cur.rows} discs={cur.discs} />
          {/if}
        {:else}
          <p class="muted">{m.imp_no_candidates()}</p>
        {/if}

        <div class="actions">
          {#if cur}
            <button type="button" class="btn btn-primary" disabled={busy === it.id || !cur.rows.some((r) => r.file && r.title)} aria-label={m.imp_import_with_aria({ title: it.album })} onclick={() => act(it, () => api.importWith(it.id, cur.mbid), m.imp_toast_queued())}>{m.imp_import_with()}</button>
          {/if}
          <button type="button" class="btn btn-secondary" disabled={busy === it.id} aria-label={m.imp_recheck_aria({ title: it.album })} onclick={() => act(it, () => api.recheckImport(it.id), m.imp_toast_queued())}>{m.imp_recheck()}</button>
          <button type="button" class="btn btn-secondary" disabled={busy === it.id} aria-label={m.imp_search_other_aria({ title: it.album })} onclick={() => (searchFor = it)}>{m.imp_search_other()}</button>
          {#if confirmDiscard === it.id}
            <span class="ask">{it.report.reasons.some((r) => r.code === "already_in_library") ? m.imp_discard_confirm_owned() : m.imp_discard_confirm()}</span>
            <button type="button" class="btn btn-secondary" disabled={busy === it.id} onclick={() => act(it, () => api.discardImport(it.id))}>{m.imp_discard_yes()}</button>
            <button type="button" class="btn btn-quiet" onclick={() => (confirmDiscard = null)}>{m.cancel()}</button>
          {:else}
            <button type="button" class="btn btn-quiet" aria-label={m.imp_discard_aria({ title: it.album })} onclick={() => (confirmDiscard = it.id)}>{m.imp_discard()}</button>
          {/if}
        </div>
        {#if cur}<p class="muted hint">{m.imp_import_with_hint()}</p>{/if}
      </li>
    {/each}
  </ul>
</section>

{#if searchFor}
  <ReleaseSearchDialog mbid={searchFor.mbid} title={searchFor.album} artist={searchFor.artist} profileId={null} onclose={() => (searchFor = null)} ongrabbed={grabbed} />
{/if}

<style>
  section {
    margin-top: 36px;
    display: flex;
    flex-direction: column;
    gap: 14px;
  }
  .section-title {
    display: flex;
    align-items: center;
    gap: 10px;
  }
  .count {
    min-width: 26px;
    height: 26px;
    padding: 0 8px;
    border-radius: 13px;
    background: var(--fj-block);
    color: var(--fj-on-block);
    font-size: 14px;
    font-weight: 700;
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }
  .lead {
    margin: 0;
    max-width: 66ch;
  }
  .list {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  .item {
    scroll-margin-top: calc(var(--fj-header-h) + 16px);
    padding: 22px 24px;
    display: flex;
    flex-direction: column;
    gap: 18px;
  }
  .top {
    display: flex;
    gap: 14px;
    align-items: center;
    min-width: 0;
  }
  .more {
    margin-left: auto;
  }
  .who {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .album {
    font-size: 18px;
    letter-spacing: -0.01em;
  }
  .info {
    color: var(--fj-muted);
    font-size: 14px;
    overflow-wrap: anywhere;
  }
  .info.rel {
    font-size: 13px;
  }
  .label {
    font-size: 13px;
    font-weight: 600;
    color: var(--fj-muted);
  }
  .why {
    display: flex;
    flex-direction: column;
    gap: 6px;
    background: var(--fj-alt-tint);
    border-radius: 14px;
    padding: 12px 16px;
  }
  .why ul {
    margin: 0;
    padding: 0 0 0 18px;
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: 15px;
    font-weight: 600;
  }
  .cands {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .cands-head {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    justify-content: space-between;
    gap: 4px 12px;
    font-size: 13px;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
  .ask {
    font-size: 14px;
    font-weight: 600;
    flex-basis: 100%;
  }
  .hint {
    margin: -8px 0 0;
    font-size: 13px;
  }
  .btn-quiet {
    background: transparent;
    color: var(--fj-text);
    padding: 0 14px;
  }
  .btn-quiet:hover {
    background: var(--fj-bg);
  }

  @media (max-width: 720px) {
    .item {
      /* The header has two rows on phones. */
      scroll-margin-top: 128px;
      padding: 18px 16px;
    }
    .actions .btn {
      flex: 1 1 auto;
    }
  }
</style>
