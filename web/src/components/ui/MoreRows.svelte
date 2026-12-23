<script lang="ts">
  // The foot of a list that is loaded in pages: how much is shown and a button for the next page.
  import { m } from "../../lib/paraglide/messages.js";
  import type { PagedItems } from "../../lib/paged.svelte";

  let { list }: { list: PagedItems<unknown> } = $props();
  const shown = $derived(list.items?.length ?? 0);
</script>

{#if list.failed}
  <p class="foot muted">
    {m.load_error()}
    <button type="button" class="btn btn-secondary" onclick={() => list.more()}>{m.retry()}</button>
  </p>
{:else if list.hasMore}
  <div class="foot">
    <span class="muted num">{m.req_shown({ shown: String(shown), total: String(list.total) })}</span>
    <button type="button" class="btn btn-secondary" disabled={list.loading} onclick={() => list.more()}>{m.load_more()}</button>
  </div>
{/if}

<style>
  .foot {
    display: flex;
    align-items: center;
    justify-content: center;
    flex-wrap: wrap;
    gap: 8px 16px;
    margin: 0;
    font-size: 14px;
  }
</style>
