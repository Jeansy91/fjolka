<script lang="ts">
  // Singles or EPs that were removed automatically after an import. They can be brought back.
  import { m } from "../../lib/paraglide/messages.js";
  import type { CleanupAutoKind, CleanupRemovedSingle } from "../../lib/api";
  import { prefs } from "../../lib/prefs.svelte";

  let {
    kind,
    items,
    disabled,
    onrestore,
  }: {
    kind: CleanupAutoKind;
    items: CleanupRemovedSingle[];
    disabled: boolean;
    onrestore: (id: number) => void;
  } = $props();

  const dateFmt = $derived(new Intl.DateTimeFormat(prefs.locale, { dateStyle: "medium" }));
</script>

{#if items.length === 0}
  <p class="muted empty">{kind === "eps" ? m.cl_eps_removed_empty() : m.cl_singles_removed_empty()}</p>
{:else}
  <p class="muted small">{kind === "eps" ? m.cl_eps_restore_hint() : m.cl_singles_restore_hint()}</p>
  <ul>
    {#each items as s (s.id)}
      <li>
        <div class="body">
          <span class="title">{s.title}</span>
          <span class="muted small">{s.artist}</span>
          <span class="small">
            {m.cl_singles_now_on()}
            {#if s.albumId > 0}<a href={`/albums/${s.albumId}`}>{s.album}</a>{:else}{s.album}{/if}
          </span>
          <span class="muted small num">{dateFmt.format(new Date(s.removedAt))}</span>
        </div>
        <button type="button" class="btn btn-secondary" {disabled} aria-label={m.cl_singles_restore_aria({ title: s.title })} onclick={() => onrestore(s.id)}>
          {m.cl_singles_restore()}
        </button>
      </li>
    {/each}
  </ul>
{/if}

<style>
  p {
    margin: 0;
  }
  .small {
    font-size: 13px;
  }
  .empty {
    padding: 8px 0;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  li {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px 16px;
    padding: 12px 4px;
    border-top: 1px solid var(--fj-line);
  }
  li:first-child {
    border-top: 0;
  }
  .body {
    flex: 1 1 200px;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
    overflow-wrap: anywhere;
  }
  .title {
    font-weight: 600;
  }
  a {
    text-decoration: underline;
  }
</style>
