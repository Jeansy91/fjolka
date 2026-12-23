<script lang="ts">
  // Previous/next buttons for a sideways scrolling row. Only there when the
  // row overflows; phones swipe instead.
  import { m } from "../../lib/paraglide/messages.js";
  import type { RowScroll } from "../../lib/rowScroll.svelte";
  import Icon from "./Icon.svelte";

  let { scroll }: { scroll: RowScroll } = $props();
</script>

{#if scroll.overflows}
  <div class="arrows">
    <button type="button" class="nav" aria-label={m.previous()} disabled={scroll.atStart} onclick={() => scroll.page(-1)}>
      <span class="flip"><Icon name="arrow" size={18} /></span>
    </button>
    <button type="button" class="nav" aria-label={m.next()} disabled={scroll.atEnd} onclick={() => scroll.page(1)}>
      <Icon name="arrow" size={18} />
    </button>
  </div>
{/if}

<style>
  .arrows {
    display: flex;
    gap: 8px;
    align-self: center;
  }
  .nav {
    width: 36px;
    height: 36px;
    border-radius: 50%;
    border: 0;
    padding: 0;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    background: var(--fj-surface);
    color: var(--fj-text);
    box-shadow: 0 0 0 1px var(--fj-line);
    cursor: pointer;
  }
  .nav:disabled {
    opacity: 0.35;
    cursor: default;
  }
  .flip {
    display: inline-flex;
    transform: scaleX(-1);
  }
  @media (max-width: 720px) {
    .arrows {
      display: none;
    }
  }
</style>
