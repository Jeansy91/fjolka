<script lang="ts" generics="T">
  import type { Snippet } from "svelte";
  import { m } from "../lib/paraglide/messages.js";
  import { number } from "../lib/format";
  import { prefs } from "../lib/prefs.svelte";

  let {
    items,
    key,
    item,
    rows = 2,
  }: {
    items: T[];
    key: (it: T) => string | number;
    item: Snippet<[T]>;
    rows?: number;
  } = $props();

  // Fallback until the grid is measured, so the first paint does not flash.
  const FALLBACK = 12;

  let grid = $state<HTMLElement>();
  let cols = $state(0);
  let expanded = $state(false);

  // Collapse again when the list is replaced (e.g. another artist).
  $effect(() => {
    items;
    expanded = false;
  });

  $effect(() => {
    const el = grid;
    if (!el) return;
    const measure = () => {
      const n = getComputedStyle(el).gridTemplateColumns.split(" ").filter(Boolean).length;
      if (n > 0) cols = n;
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  });

  // Phones show two columns or fewer: one more row keeps the section useful.
  const limit = $derived(cols ? cols * (cols <= 2 ? rows + 1 : rows) : FALLBACK);
  const more = $derived(items.length > limit);
  const shown = $derived(expanded || !more ? items : items.slice(0, limit));
</script>

<div class="album-grid" bind:this={grid}>
  {#each shown as it (key(it))}
    {@render item(it)}
  {/each}
</div>
{#if more}
  <div class="toggle">
    {#if expanded}
      <button type="button" class="btn btn-quiet" onclick={() => (expanded = false)}>{m.show_less()}</button>
    {:else}
      <button type="button" class="btn btn-secondary" onclick={() => (expanded = true)}>{m.show_all({ count: number(items.length, prefs.locale) })}</button>
    {/if}
  </div>
{/if}

<style>
  .toggle {
    display: flex;
    justify-content: center;
    margin-top: 20px;
  }
  .btn-quiet {
    background: transparent;
    color: var(--fj-text);
  }
</style>
