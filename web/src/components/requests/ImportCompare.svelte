<script lang="ts">
  // How the files of an album fit the tracks of a release, side by side.
  // Used by the import review and by the downloads folder dialog.
  import { m } from "../../lib/paraglide/messages.js";
  import type { ImportRow } from "../../lib/api";
  import { lengthText } from "../../lib/downloads";

  /** `flat`: a flat fill instead of the hairline around the table. */
  let { rows, discs, flat = false }: { rows: ImportRow[]; discs: number; flat?: boolean } = $props();

  const number = (r: ImportRow) => (r.track ? (discs > 1 ? `${r.disc}-${String(r.track).padStart(2, "0")}` : String(r.track).padStart(2, "0")) : "–");
  const drift = (r: ImportRow) => (r.fileMs && r.lengthMs ? Math.abs(r.fileMs - r.lengthMs) > 5000 : false);
</script>

<div class="table" class:flat role="group" aria-label={m.imp_tracklist_aria()}>
  <div class="thead" aria-hidden="true">
    <span>#</span><span>{m.imp_col_release()}</span><span>{m.imp_col_file()}</span>
  </div>
  <ol class="tracks">
    {#each rows as r, i (i)}
      <li class:miss={!r.file} class:extra={!r.title}>
        <span class="n num">{number(r)}</span>
        <span class="mb">
          {#if r.title}
            <span class="t">{r.title}</span><span class="len num">{lengthText(r.lengthMs)}</span>
          {:else}
            <span class="t none">{m.imp_row_extra()}</span>
          {/if}
        </span>
        <span class="fl">
          {#if r.file}
            <span class="t file">{r.file}</span><span class="len num" class:drift={drift(r)}>{lengthText(r.fileMs)}</span>
          {:else}
            <span class="t none">{m.imp_row_missing()}</span>
          {/if}
        </span>
      </li>
    {/each}
  </ol>
</div>

<style>
  .table {
    border-radius: 14px;
    box-shadow: inset 0 0 0 1px var(--fj-line);
    overflow: hidden;
  }
  .thead,
  .tracks li {
    display: grid;
    grid-template-columns: 48px minmax(0, 1fr) minmax(0, 1fr);
    gap: 4px 14px;
    padding: 9px 16px;
    align-items: baseline;
  }
  .thead {
    background: var(--fj-bg);
    font-size: 13px;
    font-weight: 600;
    color: var(--fj-muted);
  }
  .tracks {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .tracks li {
    border-top: 1px solid var(--fj-line);
    font-size: 14px;
  }
  .tracks li.miss {
    background: var(--fj-alt-tint);
  }
  .tracks li.extra {
    background: var(--fj-tint);
  }
  .n {
    color: var(--fj-muted);
  }
  .mb,
  .fl {
    display: flex;
    justify-content: space-between;
    gap: 10px;
    min-width: 0;
  }
  .t {
    overflow-wrap: anywhere;
    min-width: 0;
  }
  .t.file {
    color: var(--fj-muted);
    font-size: 13px;
  }
  .t.none {
    font-weight: 600;
  }
  .len {
    color: var(--fj-muted);
    flex-shrink: 0;
  }
  .len.drift {
    color: var(--fj-text);
    font-weight: 700;
    text-decoration: underline wavy var(--fj-line);
  }
  .table.flat {
    box-shadow: none;
    background: var(--fj-bg);
    flex-shrink: 0;
  }
  .flat .thead {
    background: var(--fj-track);
  }
  @media (max-width: 720px) {
    .thead {
      display: none;
    }
    .tracks li {
      grid-template-columns: 40px minmax(0, 1fr);
      padding: 10px 14px;
    }
    .tracks li .fl {
      grid-column: 2;
    }
  }
</style>
