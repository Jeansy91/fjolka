<script lang="ts">
  // The songs of an imported playlist that are not in the library yet: loading, missing (with a button
  // to wish for the album) or not found. Collapsible and paged, rows aligned with TrackRow.
  import { m } from "../../lib/paraglide/messages.js";
  import { api, type ImportTrack, type PlaylistImport } from "../../lib/api";
  import { requests } from "../../lib/requests.svelte";
  import Icon from "../ui/Icon.svelte";
  import LoadMore from "../ui/LoadMore.svelte";
  import StatusChip from "../ui/StatusChip.svelte";

  let { imp }: { imp: PlaylistImport } = $props();

  const PAGE = 50;
  let open = $state(true);
  let items = $state<ImportTrack[]>([]);
  let total = $state(0);
  let loaded = $state(false);
  let failed = $state(false);
  let fetching = $state(false);
  let wished = $state<Record<string, "queued" | "requested">>({});
  let wishing = $state<string | null>(null);

  const count = $derived(imp.counts.missing + imp.counts.queued + imp.counts.notFound);
  const sig = $derived(`${imp.id}:${imp.counts.missing}:${imp.counts.queued}:${imp.counts.notFound}`);

  // The first page again whenever the numbers change (a song arrived, the matching went on).
  $effect(() => {
    sig;
    const ctrl = new AbortController();
    failed = false;
    api
      .playlistImport(imp.id, { status: "missing,queued,not_found", limit: PAGE, offset: 0 }, ctrl.signal)
      .then((r) => {
        items = r.tracks.items;
        total = r.tracks.total;
        loaded = true;
      })
      .catch((e) => {
        if (e.name !== "AbortError") failed = true;
      });
    return () => ctrl.abort();
  });

  async function more() {
    if (fetching || !loaded || items.length >= total) return;
    fetching = true;
    try {
      const r = await api.playlistImport(imp.id, { status: "missing,queued,not_found", limit: PAGE, offset: items.length });
      items = [...items, ...r.tracks.items];
      total = r.tracks.total;
    } catch {
      failed = true;
    } finally {
      fetching = false;
    }
  }

  async function wish(t: ImportTrack) {
    const rg = t.releaseGroup;
    if (!rg || wishing) return;
    wishing = rg.mbid;
    const req = await requests.submit("album", rg.mbid, rg.title);
    wishing = null;
    if (req) wished[rg.mbid] = req.status === "approved" ? "queued" : "requested";
  }

  type Shown = { label: string; tone: "info" | "wait" | "muted" };
  function shown(t: ImportTrack): Shown {
    const w = t.releaseGroup ? wished[t.releaseGroup.mbid] : undefined;
    if (w === "requested") return { label: m.pimport_status_requested(), tone: "wait" };
    if (w === "queued" || t.status === "queued") return { label: m.pimport_status_queued(), tone: "wait" };
    if (t.status === "missing") return { label: m.pimport_status_missing(), tone: "info" };
    return { label: m.pimport_status_notfound(), tone: "muted" };
  }
  const canWish = (t: ImportTrack) => requests.usable && t.status === "missing" && !!t.releaseGroup && !wished[t.releaseGroup.mbid];
</script>

{#if count > 0}
  <section class="missing">
    <button type="button" class="head" aria-expanded={open} aria-controls="pimport-missing-list" onclick={() => (open = !open)}>
      <span class="chev" class:open aria-hidden="true"><Icon name="chevron" size={20} /></span>
      <span class="head-text">
        <span class="section-title">{m.pimport_section({ count: String(count) })}</span>
        <span class="muted hint">{imp.playlistId ? m.pimport_section_hint() : m.pimport_section_hint_likes()}</span>
      </span>
    </button>

    {#if open}
      <div id="pimport-missing-list">
        {#if failed && items.length === 0}
          <p class="muted fail">{m.pimport_section_failed()}</p>
        {:else}
          <ol class="card list">
            {#each items as t (t.position)}
              {@const s = shown(t)}
              <li class="row">
                <span class="no num muted small">{t.position + 1}</span>
                <span class="tile" aria-hidden="true"><Icon name="disc" size={20} /></span>
                <span class="t">
                  <span class="title">{t.title}</span>
                  <span class="muted small by">{[t.artists.join(", "), t.album || t.releaseGroup?.title].filter(Boolean).join(" · ")}</span>
                  <span class="chip-inline"><StatusChip tone={s.tone} label={s.label} /></span>
                </span>
                <span class="chip-side"><StatusChip tone={s.tone} label={s.label} /></span>
                {#if canWish(t)}
                  <button
                    type="button"
                    class="wish"
                    disabled={wishing !== null}
                    aria-label={m.pimport_wish_aria({ album: t.releaseGroup?.title ?? t.album })}
                    title={m.pimport_wish()}
                    onclick={() => wish(t)}
                  >
                    <Icon name="plus" size={16} />
                    <span class="wish-text">{m.pimport_wish()}</span>
                  </button>
                {/if}
              </li>
            {/each}
          </ol>
          {#if items.length < total}
            {#if failed}
              <p class="muted fail more-failed">{m.pimport_section_failed()}</p>
              <button
                type="button"
                class="btn btn-secondary"
                onclick={() => {
                  failed = false;
                  more();
                }}>{m.retry()}</button
              >
            {:else}
              <LoadMore onvisible={more} loading={fetching} />
            {/if}
          {/if}
        {/if}
      </div>
    {/if}
  </section>
{/if}

<style>
  .missing {
    margin-top: 28px;
  }
  .head {
    width: 100%;
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 56px;
    padding: 4px 8px 4px 4px;
    margin-bottom: 8px;
    border: 0;
    border-radius: 16px;
    background: transparent;
    text-align: left;
  }
  .head:hover {
    background: var(--fj-tint);
  }
  .chev {
    width: 36px;
    height: 36px;
    flex-shrink: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    transform: rotate(-90deg);
    transition: transform 0.15s;
  }
  .chev.open {
    transform: none;
  }
  .head-text {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .hint {
    font-size: 14px;
    line-height: 1.35;
  }
  .fail {
    margin: 0 0 0 8px;
  }
  .more-failed {
    margin-block: 16px 8px;
  }

  .list {
    list-style: none;
    margin: 0;
    padding: 12px;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 6px 12px;
    min-height: 58px;
    border-radius: 14px;
  }
  .small {
    font-size: 13px;
  }
  .no {
    width: 28px;
    flex-shrink: 0;
    text-align: right;
  }
  .tile {
    width: 44px;
    height: 44px;
    flex-shrink: 0;
    border-radius: 10px;
    background: var(--fj-track);
    color: var(--fj-muted);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .t {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .title {
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .by {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .chip-inline {
    display: none;
  }
  .wish {
    height: 44px;
    padding: 0 16px 0 12px;
    border: 0;
    border-radius: 22px;
    background: var(--fj-tint);
    color: var(--fj-text);
    font-size: 14px;
    font-weight: 600;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    white-space: nowrap;
    flex-shrink: 0;
  }
  .wish:hover:not(:disabled) {
    background: var(--fj-block);
    color: var(--fj-on-block);
  }
  .wish:disabled {
    opacity: 0.5;
    cursor: default;
  }
  @media (max-width: 720px) {
    .list {
      padding: 6px;
    }
    .no,
    .chip-side {
      display: none;
    }
    .chip-inline {
      display: block;
      margin-top: 3px;
    }
    .wish {
      width: 44px;
      padding: 0;
      justify-content: center;
    }
    .wish-text {
      display: none;
    }
  }
</style>
