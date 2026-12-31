<script lang="ts">
  // The large view of the import history: one cover after the other, to tick
  // off, replace or retouch. Arrow keys go to the previous and next album.
  import { onMount, untrack } from "svelte";
  import { MediaQuery } from "svelte/reactivity";
  import { m } from "../../lib/paraglide/messages.js";
  import { coverUrl, type ImportHistoryItem, type ImportReviewItem } from "../../lib/api";
  import { issueText, knownIssues, sourceText, squareHelps } from "../../lib/coverIssues";
  import { covers } from "../../lib/covers.svelte";
  import { number } from "../../lib/format";
  import { nextOpen } from "../../lib/importHistory";
  import type { PagedItems } from "../../lib/paged.svelte";
  import { prefs } from "../../lib/prefs.svelte";
  import CoverPicker from "../library/CoverPicker.svelte";
  import RetouchDialog from "../library/RetouchDialog.svelte";
  import SquareCoverDialog from "../library/SquareCoverDialog.svelte";
  import Icon from "../ui/Icon.svelte";
  import Modal from "../ui/Modal.svelte";

  let {
    list,
    start,
    total,
    missed,
    loadMore,
    review,
    reopen,
    reload,
    onclose,
  }: {
    list: PagedItems<ImportHistoryItem>;
    /** Album to begin with. */
    start: number;
    total: number;
    /** Covers that changed meanwhile and couldn't be ticked. */
    missed: number;
    loadMore: () => Promise<void>;
    review: (targets: ImportReviewItem[], reviewed: boolean) => Promise<unknown>;
    reopen: (albumId: number) => void;
    reload: () => void;
    onclose: () => void;
  } = $props();

  /** Load the next page when this many loaded albums are left. */
  const AHEAD = 4;

  let dialog: Modal;
  let primary = $state<HTMLButtonElement>();
  let currentId = $state(untrack(() => start));
  let finished = $state(false);
  let moving = $state(false);
  /** The album whose cover was just replaced: the primary button leads on. */
  let replaced = $state<number | null>(null);
  let picking = $state<ImportHistoryItem | null>(null);
  let retouching = $state<ImportHistoryItem | null>(null);
  let squaring = $state<ImportHistoryItem | null>(null);
  /** URL of the full-size cover that has arrived. */
  let loaded = $state("");
  const phone = new MediaQuery("(max-width: 720px)");

  const items = $derived(list.items ?? []);
  const index = $derived(items.findIndex((i) => i.albumId === currentId));
  const item = $derived(index >= 0 ? items[index] : undefined);
  const rev = $derived(item ? (covers.rev(item.albumId, item.rev) ?? item.rev) : 0);
  const full = $derived(item?.hasCover ? coverUrl(item.albumId, undefined, rev) : "");

  onMount(() => primary?.focus());

  // After a reload the album may be gone: go on with the first open one.
  $effect(() => {
    if (finished || index >= 0 || list.items === null) return;
    const i = nextOpen(items);
    if (i >= 0) currentId = items[i].albumId;
    else if (list.hasMore && !list.failed) loadMore();
    else finished = true;
  });

  $effect(() => {
    if (index >= items.length - AHEAD && list.hasMore && !list.failed) untrack(loadMore);
  });

  // Preload the cover that comes next.
  $effect(() => {
    if (index < 0) return;
    const i = nextOpen(items, index);
    const next = items[i >= 0 ? i : index + 1];
    if (next?.hasCover) new Image().src = coverUrl(next.albumId, undefined, covers.rev(next.albumId, next.rev));
  });

  function show(i: number) {
    currentId = items[i].albumId;
    replaced = null;
  }

  async function step(by: -1 | 1) {
    if (moving || index < 0) return;
    moving = true;
    if (by > 0 && index === items.length - 1 && list.hasMore) await loadMore();
    if (items[index + by]) show(index + by);
    moving = false;
  }

  /** The next open album, loading more where needed; skipped ones come at the end. */
  async function advance() {
    if (moving) return;
    moving = true;
    let i = nextOpen(items, index);
    while (i < 0 && list.hasMore && !list.failed) {
      await loadMore();
      i = nextOpen(items, index);
    }
    if (i < 0) i = nextOpen(items);
    if (i >= 0) show(i);
    else if (!list.failed) finished = true;
    moving = false;
  }

  function main() {
    if (!item || moving) return;
    if (replaced === item.albumId) {
      advance();
    } else if (item.reviewed) {
      review([{ albumId: item.albumId, rev }], false);
    } else {
      review([{ albumId: item.albumId, rev }], true);
      advance();
    }
  }

  /** The cover was replaced or retouched: show the new one and tick it off. */
  function changed(albumId: number, coverRev: number, hasCover: boolean) {
    covers.set(albumId, coverRev);
    const target = items.find((i) => i.albumId === albumId);
    if (!target) return;
    // The old tick belonged to the old cover.
    reopen(albumId);
    Object.assign(target, { rev: coverRev, hasCover, width: 0, height: 0, format: "", source: "", issues: [] });
    replaced = albumId;
    review([{ albumId, rev: coverRev }], true);
  }

  function onkeydown(e: KeyboardEvent) {
    if (e.key !== "ArrowLeft" && e.key !== "ArrowRight") return;
    if (picking || retouching || squaring || finished || e.defaultPrevented || e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return;
    if ((e.target as Element | null)?.closest?.("input, textarea, select, [contenteditable], [role=listbox], [role=slider]")) return;
    e.preventDefault();
    step(e.key === "ArrowLeft" ? -1 : 1);
  }

  const n = (v: number) => number(v, prefs.locale);
  const dateFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium", timeStyle: "short" }));
  const kindText = { download: m.ih_kind_download, upgrade: m.ih_kind_upgrade, folder: m.ih_kind_folder, added: m.ih_kind_added };
  const meta = $derived(
    item
      ? [item.width && item.height ? `${n(item.width)} × ${n(item.height)}` : "", item.format.toUpperCase(), sourceText(item.source)].filter(Boolean).join(" · ")
      : "",
  );
  const logo = $derived(item?.issues.some((i) => i.code === "parental_advisory") ?? false);
  const uneven = $derived((item?.hasCover && item.issues.some((i) => squareHelps(i.code))) ?? false);
  const leads = $derived(!!item && replaced === item.albumId);
  const position = $derived(!finished && index >= 0 ? m.ih_position({ current: n(index + 1), total: n(total) }) : "");
</script>

<svelte:window {onkeydown} />

{#snippet actions()}
  <div class="acts">
    {#if finished}
      <button type="button" class="btn btn-primary wide" onclick={() => dialog.close()}>{m.ih_done_close()}</button>
    {:else}
      <div class="row">
        <button type="button" class="nav prev" aria-label={m.ih_previous()} disabled={index <= 0} onclick={() => step(-1)}><Icon name="chevron" size={24} /></button>
        <button
          bind:this={primary}
          type="button"
          class="btn main"
          class:btn-primary={leads || !item?.reviewed}
          class:checked={!leads && item?.reviewed}
          aria-pressed={leads ? undefined : (item?.reviewed ?? false)}
          disabled={!item}
          onclick={main}
        >
          {#if leads}
            {m.ih_next_open()} <Icon name="arrow" size={20} />
          {:else}
            <Icon name="check" size={20} />
            {item?.reviewed ? m.ih_checked() : m.ih_ok()}
          {/if}
        </button>
        <button type="button" class="nav next" aria-label={m.ih_next()} disabled={index < 0 || (index >= items.length - 1 && !list.hasMore)} onclick={() => step(1)}><Icon name="chevron" size={24} /></button>
      </div>
      <div class="row">
        <button type="button" class="btn btn-secondary other" disabled={!item} onclick={() => (picking = item ?? null)}>{m.ih_replace()}</button>
        {#if uneven}
          <button type="button" class="btn btn-secondary other" onclick={() => (squaring = item ?? null)}>{m.square_action()}</button>
        {/if}
        {#if logo}
          <button type="button" class="btn btn-secondary other" onclick={() => (retouching = item ?? null)}>{m.retouch_remove_logo()}</button>
        {/if}
      </div>
    {/if}
  </div>
{/snippet}

{#snippet changedNote()}
  {#if missed > 0}
    <p class="note" role="alert">
      {missed === 1 ? m.ih_missed_one() : m.ih_missed_other({ count: n(missed) })}
      <button
        type="button"
        class="link"
        onclick={() => {
          finished = false;
          reload();
        }}>{m.ih_reload()}</button>
    </p>
  {/if}
{/snippet}

<Modal bind:this={dialog} sheet class="review" title={m.ih_review_title()} subtitle={position} width={1040} footer={phone.current ? actions : undefined} {onclose}>
  {#if finished}
    <div class="end" role="status">
      <span class="end-mark"><Icon name="check" size={36} /></span>
      <h3>{m.ih_done_title()}</h3>
      {#if missed === 0}<p class="muted">{m.ih_done_text()}</p>{/if}
    </div>
    {@render changedNote()}
    {#if !phone.current}{@render actions()}{/if}
  {:else if item}
    <div class="layout">
      <div class="stage">
        {#if full}
          {#key full}
            {#if loaded !== full}<img src={coverUrl(item.albumId, 512, rev)} alt="" />{/if}
            <img class="full" class:on={loaded === full} src={full} alt={m.retouch_cover_alt({ title: item.title })} onload={() => (loaded = full)} />
          {/key}
        {:else}
          <span class="muted none">{m.ih_no_cover()}</span>
        {/if}
      </div>
      <div class="side">
        <div class="info" aria-live="polite">
          <a class="title" href={`/albums/${item.albumId}`} onclick={() => dialog.close()}>{item.title}</a>
          <a class="artist" href={`/artists/${item.artistId}`} onclick={() => dialog.close()}>{item.artist}</a>
          <p class="muted">{kindText[item.kind]?.()} · {dateFmt.format(new Date(item.importedAt))}</p>
          {#if meta}<p class="muted num">{meta}</p>{/if}
          {#if knownIssues(item.issues).length > 0}
            <ul class="chips">
              {#each knownIssues(item.issues) as i (i.code)}
                <li class="chip" class:problem={i.severity === "problem"}>{issueText(i)}</li>
              {/each}
            </ul>
          {/if}
        </div>
        {@render changedNote()}
        {#if list.failed}
          <p class="note" role="alert">
            {m.ih_load_failed()}
            <button type="button" class="link" onclick={loadMore}>{m.ih_retry()}</button>
          </p>
        {/if}
        {#if !phone.current}{@render actions()}{/if}
      </div>
    </div>
  {:else}
    <p class="muted" role="status">{m.ih_loading()}</p>
    {#if list.failed}
      <p class="note" role="alert">
        {m.ih_load_failed()}
        <button type="button" class="link" onclick={reload}>{m.ih_retry()}</button>
      </p>
    {/if}
  {/if}
</Modal>

{#if picking}
  {@const p = picking}
  <CoverPicker albumId={p.albumId} title={p.title} hasRelease={p.hasRelease} onclose={() => ((picking = null), primary?.focus())} onchanged={(c) => changed(p.albumId, c.coverRev, c.hasCover)} />
{/if}

{#if squaring}
  {@const p = squaring}
  <SquareCoverDialog
    albumId={p.albumId}
    title={`${p.title} – ${p.artist}`}
    rev={Math.max(p.rev, covers.rev(p.albumId, p.rev) ?? 0)}
    onclose={() => ((squaring = null), primary?.focus())}
    onchanged={(c) => changed(p.albumId, c.coverRev, c.hasCover)}
  />
{/if}

{#if retouching}
  {@const p = retouching}
  <RetouchDialog
    albumId={p.albumId}
    title={`${p.title} – ${p.artist}`}
    onclose={() => ((retouching = null), primary?.focus())}
    onchanged={(c) => c.kind === "applied" && changed(p.albumId, c.coverRev, true)}
  />
{/if}

<style>
  :global(.modal.review) {
    --modal-max-height: min(94dvh, 920px);
    --modal-max-height-phone: 96dvh;
    --modal-body-bottom: 24px;
    --modal-body-bottom-phone: 12px;
  }
  .layout {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 320px;
    gap: 24px;
    align-items: start;
  }
  .stage {
    position: relative;
    justify-self: center;
    /* As large as the dialog is high. */
    width: min(100%, calc(min(94dvh, 920px) - 120px));
    aspect-ratio: 1;
    border-radius: var(--fj-radius-cover);
    background: var(--fj-track);
    overflow: hidden;
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .stage img {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    object-fit: contain;
  }
  .stage .full {
    opacity: 0;
  }
  .stage .full.on {
    opacity: 1;
  }
  .none {
    font-size: 18px;
    font-weight: 600;
  }
  .side {
    display: flex;
    flex-direction: column;
    gap: 20px;
    min-width: 0;
  }
  .info {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 4px;
    overflow-wrap: anywhere;
  }
  .info p {
    margin: 0;
    font-size: 14px;
  }
  .title {
    font-size: 20px;
    font-weight: 700;
    line-height: 1.2;
  }
  .artist {
    font-size: 16px;
  }
  .title:hover,
  .artist:hover {
    text-decoration: underline;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    list-style: none;
    margin: 6px 0 0;
    padding: 0;
  }
  .chip {
    padding: 4px 12px;
    border-radius: 14px;
    font-size: 13px;
    background: var(--fj-bg);
  }
  .chip.problem {
    background: var(--fj-tint);
    font-weight: 600;
  }
  .note {
    margin: 0;
    background: var(--fj-tint);
    padding: 10px 14px;
    border-radius: 12px;
    font-size: 14px;
  }
  .link {
    min-height: 40px;
    padding: 0 4px;
    border: 0;
    background: transparent;
    font-weight: 700;
    text-decoration: underline;
  }
  .acts {
    display: flex;
    flex-direction: column;
    gap: 10px;
    width: 100%;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .main {
    flex: 1;
    height: 48px;
  }
  .checked {
    background: var(--fj-block);
    color: var(--fj-on-block);
  }
  .other {
    flex: 1;
    white-space: normal;
    line-height: 1.2;
    padding: 0 12px;
    font-size: 14px;
  }
  .wide {
    width: 100%;
  }
  .nav {
    width: 48px;
    height: 48px;
    flex-shrink: 0;
    padding: 0;
    border: 0;
    border-radius: 24px;
    background: var(--fj-bg);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .nav:disabled {
    opacity: 0.4;
    cursor: default;
  }
  .prev :global(svg) {
    transform: rotate(90deg);
  }
  .next :global(svg) {
    transform: rotate(-90deg);
  }
  .end {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 10px;
    padding: 32px 0;
    text-align: center;
  }
  .end p {
    margin: 0;
  }
  .end-mark {
    width: 72px;
    height: 72px;
    border-radius: 36px;
    background: var(--fj-block);
    color: var(--fj-on-block);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  @media (max-width: 720px) {
    .layout {
      grid-template-columns: minmax(0, 1fr);
      gap: 14px;
    }
    .stage {
      /* Full width, smaller only on screens too short for it, info and actions. */
      width: min(100%, max(200px, calc(96dvh - 370px)));
    }
    .side {
      gap: 12px;
    }
  }
</style>
