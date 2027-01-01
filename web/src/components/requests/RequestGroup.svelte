<script lang="ts">
  // A group of the wishes page. In a tab's overview it has a head that leads to
  // its own view; there the page's h1 names it.
  import type { Snippet } from "svelte";
  import { m } from "../../lib/paraglide/messages.js";
  import { groupPath, type RequestsGroup } from "../../lib/requestsPage";

  let { group, title, count, overview, children }: { group: RequestsGroup; title: string; count: number; overview: boolean; children: Snippet } = $props();
</script>

<section aria-label={title}>
  {#if overview}
    <div class="group-head">
      <h2 class="section-title">
        <a href={groupPath(group)}>{title}</a>
        {#if count}<span class="count num">{count}</span>{/if}
      </h2>
      <a class="all" href={groupPath(group)} aria-label={`${m.show_all_link()}: ${title}`}>{m.show_all_link()}</a>
    </div>
  {/if}
  {@render children()}
</section>

<style>
  .group-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
  }
  h2 {
    min-width: 0;
  }
  a {
    position: relative;
  }
  /* 44 px touch targets around the text. */
  a::before {
    content: "";
    position: absolute;
    inset: -12px 0;
  }
  a:hover {
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .all {
    font-size: 14px;
    font-weight: 600;
    color: var(--fj-muted);
    white-space: nowrap;
  }
  .all:hover {
    color: var(--fj-text);
  }
</style>
