<script lang="ts">
  // One album-like group of files in the downloads folder.
  import { m } from "../../lib/paraglide/messages.js";
  import type { LeftoverItem, LeftoverView } from "../../lib/api";
  import { fileSize } from "../../lib/format";
  import { leftoverAlbum, leftoverArtist, leftoverErrorText, leftoverName, leftoverPath, leftoverReason, trackCount } from "../../lib/leftovers";
  import { prefs } from "../../lib/prefs.svelte";
  import { focusOnShow } from "../../lib/focus";

  let {
    item: it,
    view,
    manyRoots,
    selectable,
    selected,
    busy,
    canImport,
    canMove,
    asking,
    ontoggle,
    onimport,
    onopen,
    onignore,
    onrestore,
    onask,
    ondelete,
  }: {
    item: LeftoverItem;
    view: LeftoverView;
    manyRoots: boolean;
    selectable: boolean;
    selected: boolean;
    busy: boolean;
    canImport: boolean;
    canMove: boolean;
    /** The delete question is shown. */
    asking: boolean;
    ontoggle: () => void;
    onimport: () => void;
    onopen: () => void;
    onignore: (on: boolean) => void;
    onrestore: () => void;
    onask: (on: boolean) => void;
    ondelete: () => void;
  } = $props();

  const name = $derived(leftoverName(it));
  const year = $derived(String(it.year || it.match?.date || "").slice(0, 4).replace(/^0$/, ""));
  const format = $derived(it.formatLabel || it.format);
  const open = $derived(view === "fits" || view === "better" || view === "duplicate" || view === "unsure" || view === "unknown" || view === "audiobook");
  const aria = (action: string) => m.lo_a_aria({ action, name });
</script>

<li class="item">
  {#if selectable}
    <input type="checkbox" class="pick" checked={selected} onchange={ontoggle} aria-label={m.lo_select_item({ name })} />
  {/if}
  <div class="body">
    <p class="name"><strong>{leftoverArtist(it)} – {leftoverAlbum(it)}</strong>{#if year}<span class="muted num">{` · ${year}`}</span>{/if}</p>
    <p class="muted small num">{[trackCount(it.files), format, fileSize(it.size, prefs.locale)].filter(Boolean).join(" · ")}</p>
    <p class="mono muted">{leftoverPath(it, manyRoots)}</p>
    {#if it.library && view !== "imported"}
      <p class="compare small">
        <span><span class="muted">{m.lo_here()}</span> {[format, trackCount(it.files)].filter(Boolean).join(", ")}</span>
        <span class="muted" aria-hidden="true">·</span>
        <span><span class="muted">{m.lo_in_library()}</span> {[it.library.formatLabel || it.library.format, trackCount(it.library.tracks)].filter(Boolean).join(", ")}</span>
        <a href={`/albums/${it.library.albumId}`} aria-label={aria(m.lo_open_album())}>{m.lo_open_album()}</a>
      </p>
    {:else if it.library}
      <p class="compare small"><a href={`/albums/${it.library.albumId}`} aria-label={aria(m.lo_open_album())}>{m.lo_open_album()}</a></p>
    {/if}
    {#if view === "unsure" && it.reasons?.length}
      <ul class="reasons">
        {#each it.reasons as r, i (i)}
          <li>{leftoverReason(r)}</li>
        {/each}
      </ul>
    {/if}
    {#if it.error}
      <p class="error">{leftoverErrorText(it.error)}{#if it.errorDetail}<span class="muted"> ({it.errorDetail})</span>{/if}</p>
    {/if}

    {#if asking}
      <div class="confirm" role="alertdialog" aria-label={m.lo_confirm_delete_one({ name })}>
        <span>{m.lo_confirm_delete_one({ name })}</span>
        <div class="buttons">
          <button type="button" class="btn btn-primary" disabled={busy} onclick={ondelete}>{m.lo_yes_delete()}</button>
          <button type="button" class="btn btn-quiet" use:focusOnShow onclick={() => onask(false)}>{m.cancel()}</button>
        </div>
      </div>
    {:else if open || view === "ignored" || view === "trash"}
      <div class="buttons actions">
        {#if view === "fits" || view === "better"}
          {@const label = view === "fits" ? m.lo_a_import() : m.lo_a_replace()}
          <button type="button" class="btn btn-primary btn-row" disabled={busy || !canImport} aria-label={aria(label)} onclick={onimport}>{label}</button>
        {:else if view === "duplicate"}
          <button type="button" class="btn btn-primary btn-row" disabled={busy || !canMove} aria-label={aria(m.lo_a_delete())} onclick={() => onask(true)}>{m.lo_a_delete()}</button>
        {:else if view === "unsure" || view === "unknown" || view === "audiobook"}
          {@const label = view === "unknown" ? m.lo_a_assign() : m.lo_a_check()}
          <button type="button" class="btn btn-primary btn-row" disabled={busy} aria-label={aria(label)} onclick={onopen}>{label}</button>
        {:else if view === "ignored"}
          <button type="button" class="btn btn-flat btn-row" disabled={busy} aria-label={aria(m.lo_a_unignore())} onclick={() => onignore(false)}>{m.lo_a_unignore()}</button>
        {:else}
          <button type="button" class="btn btn-flat btn-row" disabled={busy || !canMove} aria-label={aria(m.lo_a_restore())} onclick={onrestore}>{m.lo_a_restore()}</button>
        {/if}
        {#if view === "fits" || view === "better" || view === "duplicate"}
          <button type="button" class="btn btn-quiet btn-row" disabled={busy} aria-label={aria(m.lo_a_check())} onclick={onopen}>{m.lo_a_check()}</button>
        {/if}
        {#if open}
          <button type="button" class="btn btn-quiet btn-row" disabled={busy} aria-label={aria(m.lo_a_ignore())} onclick={() => onignore(true)}>{m.lo_a_ignore()}</button>
          {#if view !== "duplicate"}
            <button type="button" class="btn btn-quiet btn-row" disabled={busy || !canMove} aria-label={aria(m.lo_a_delete())} onclick={() => onask(true)}>{m.lo_a_delete()}</button>
          {/if}
        {/if}
      </div>
    {/if}
  </div>
</li>

<style>
  .item {
    display: flex;
    align-items: flex-start;
    gap: 12px;
    padding: 14px 4px;
    border-top: 1px solid var(--fj-line);
  }
  .item:first-child {
    border-top: 0;
  }
  .pick {
    width: 20px;
    height: 20px;
    margin-top: 1px;
    accent-color: var(--fj-text);
    flex-shrink: 0;
  }
  .body {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  p {
    margin: 0;
    overflow-wrap: anywhere;
  }
  .name {
    font-size: 15px;
  }
  .small {
    font-size: 13px;
  }
  .mono {
    font-family: ui-monospace, "SFMono-Regular", Menlo, Consolas, monospace;
    font-size: 12.5px;
  }
  .compare {
    display: flex;
    flex-wrap: wrap;
    gap: 2px 8px;
  }
  .compare a {
    font-weight: 600;
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .reasons {
    list-style: none;
    margin: 2px 0 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 4px;
  }
  .reasons li,
  .error {
    background: var(--fj-alt-tint);
    border-radius: 10px;
    padding: 4px 10px;
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  .error {
    align-self: flex-start;
    font-weight: 600;
  }
  .actions {
    margin-top: 6px;
  }
  .confirm {
    margin-top: 6px;
  }
</style>
