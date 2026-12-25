<script lang="ts">
  // Duplicates of the library cleanup: the two files side by side (stacked on
  // phones). One is kept, the other goes to the trash.
  import { m } from "../../lib/paraglide/messages.js";
  import type { CleanupItem, CleanupKeep, CleanupResolution } from "../../lib/api";
  import { fileOf, folderPairs, formatLabel, type FolderPair } from "../../lib/cleanupDuplicates";
  import { duration, fileSize } from "../../lib/format";
  import { prefs } from "../../lib/prefs.svelte";

  let {
    items,
    disabled,
    onresolve,
    onignore,
  }: {
    items: CleanupItem[];
    disabled: boolean;
    onresolve: (r: CleanupResolution) => void;
    onignore: (id: number) => void;
  } = $props();

  const sides: CleanupKeep[] = ["source", "target"];
  const sideLabel = { source: () => m.cl_dup_source(), target: () => m.cl_dup_target() };
  const pairs = $derived(folderPairs(items));

  // What waits for a confirmation: a whole folder pair, or one item whose files
  // differ in length.
  let asked = $state<{ keep: CleanupKeep; pair?: string; id?: number } | null>(null);
  const keyOf = (p: FolderPair) => JSON.stringify([p.from, p.to]);

  function keep(it: CleanupItem, side: CleanupKeep) {
    if (it.duplicate?.lengthDiffers) asked = { id: it.id, keep: side };
    else onresolve({ ids: [it.id], keep: side });
  }
  function confirmItem(id: number, side: CleanupKeep) {
    asked = null;
    onresolve({ ids: [id], keep: side, differentLength: true });
  }
  function confirmPair(p: FolderPair, side: CleanupKeep) {
    asked = null;
    onresolve({ from: p.from, to: p.to, keep: side });
  }
</script>

{#snippet question(text: string, yes: () => void)}
  <div class="confirm" role="alertdialog" aria-label={text}>
    <span>{text}</span>
    <div class="buttons">
      <button type="button" class="btn btn-primary" {disabled} onclick={yes}>{m.cl_dup_yes()}</button>
      <button type="button" class="btn btn-quiet" onclick={() => (asked = null)}>{m.cl_cancel()}</button>
    </div>
  </div>
{/snippet}

{#each pairs as p (keyOf(p))}
  <div class="pair">
    <div class="pairhead">
      <p class="mono folders">{p.from || m.cl_dup_top()} → {p.to || m.cl_dup_top()}</p>
      <div class="buttons">
        {#each sides as side (side)}
          <button type="button" class="btn btn-quiet small-btn" {disabled} onclick={() => (asked = { pair: keyOf(p), keep: side })}>
            {side === "source" ? m.cl_dup_keep_all_source() : m.cl_dup_keep_all_target()}
          </button>
        {/each}
      </div>
    </div>
    {#if asked?.pair === keyOf(p)}
      {@const side = asked.keep}
      {@render question(side === "source" ? m.cl_dup_confirm_all_source() : m.cl_dup_confirm_all_target(), () => confirmPair(p, side))}
    {/if}

    <ul>
      {#each p.items as it (it.id)}
        {@const d = it.duplicate}
        <li>
          {#if d}
            {#if d.kind === "other_format"}<p class="note">{m.cl_dup_other_format()}</p>{/if}
            {#if d.lengthDiffers}<p class="note strong">{m.cl_dup_length()}</p>{/if}
            <div class="sides">
              {#each sides as side (side)}
                {@const f = d[side]}
                <div class="side">
                  <div class="sidehead">
                    <span class="label">{sideLabel[side]()}</span>
                    {#if d.suggest === side && !d.lengthDiffers}<span class="badge">{m.cl_dup_suggested()}</span>{/if}
                  </div>
                  <p class="mono" title={f.path}>{fileOf(f.path)}</p>
                  <dl>
                    <dt>{m.cl_dup_format()}</dt>
                    <dd class="num">{formatLabel(f, prefs.locale)}</dd>
                    <dt>{m.cl_dup_duration()}</dt>
                    <dd class="num">{f.durationMs > 0 ? duration(f.durationMs) : "?"}</dd>
                    <dt>{m.cl_dup_size()}</dt>
                    <dd class="num">{fileSize(f.size, prefs.locale)}</dd>
                    {#if f.album}
                      <dt>{m.cl_dup_album()}</dt>
                      <dd>{f.album}</dd>
                    {/if}
                  </dl>
                  <button type="button" class="btn btn-quiet small-btn" class:suggested={d.suggest === side && !d.lengthDiffers} {disabled} aria-label={`${m.cl_dup_keep()}: ${f.path}`} onclick={() => keep(it, side)}>
                    {m.cl_dup_keep()}
                  </button>
                </div>
              {/each}
            </div>
            {#if asked?.id === it.id}
              {@const side = asked.keep}
              {@render question(m.cl_dup_confirm_length(), () => confirmItem(it.id, side))}
            {/if}
          {:else}
            <p class="mono">{it.path}</p>
            <p class="note">{m.cl_dup_gone()}</p>
          {/if}
          <button type="button" class="btn btn-quiet small-btn ignore" {disabled} onclick={() => onignore(it.id)}>{m.cl_ignore()}</button>
        </li>
      {/each}
    </ul>
  </div>
{/each}

<style>
  p {
    margin: 0;
  }
  .pair {
    display: flex;
    flex-direction: column;
    gap: 10px;
    min-width: 0;
  }
  .pair + .pair {
    margin-top: 12px;
  }
  .pairhead {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px 16px;
    flex-wrap: wrap;
  }
  .folders {
    font-weight: 600;
    min-width: 0;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  li {
    display: flex;
    flex-direction: column;
    gap: 8px;
    min-width: 0;
  }
  .sides {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 8px;
  }
  @media (max-width: 640px) {
    .sides {
      grid-template-columns: minmax(0, 1fr);
    }
  }
  .side {
    background: var(--fj-bg);
    border-radius: 14px;
    padding: 12px 14px;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 8px;
    min-width: 0;
  }
  .sidehead {
    display: flex;
    align-items: center;
    gap: 8px;
    min-height: 24px;
  }
  .label {
    font-size: 13px;
    font-weight: 600;
    color: var(--fj-muted);
  }
  .badge {
    background: var(--fj-text);
    color: var(--fj-bg);
    border-radius: 12px;
    padding: 2px 10px;
    font-size: 12px;
    font-weight: 600;
  }
  .mono {
    font-family: ui-monospace, "SFMono-Regular", Menlo, Consolas, monospace;
    font-size: 13px;
    overflow-wrap: anywhere;
  }
  dl {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    gap: 2px 12px;
    margin: 0;
    font-size: 13px;
    flex: 1;
    align-content: start;
  }
  dt {
    color: var(--fj-muted);
  }
  dd {
    margin: 0;
    overflow-wrap: anywhere;
  }
  .note {
    font-size: 13px;
    background: var(--fj-tint);
    border-radius: 10px;
    padding: 4px 10px;
    align-self: flex-start;
  }
  .note.strong {
    background: var(--fj-alt-tint);
  }
  .confirm {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
    background: var(--fj-tint);
    border-radius: 14px;
    padding: 12px 16px;
    font-size: 14px;
  }
  .buttons {
    display: flex;
    gap: 8px;
    flex-wrap: wrap;
  }
  .small-btn {
    min-height: 36px;
    height: auto;
    padding: 6px 12px;
    font-size: 13px;
    max-width: 100%;
    white-space: normal;
  }
  .btn-quiet {
    background: color-mix(in srgb, var(--fj-text) 8%, transparent);
    color: var(--fj-text);
  }
  .btn-quiet:hover:not(:disabled) {
    background: color-mix(in srgb, var(--fj-text) 14%, transparent);
  }
  .btn-quiet.suggested {
    background: var(--fj-tint);
  }
  .ignore {
    align-self: flex-end;
  }
</style>
