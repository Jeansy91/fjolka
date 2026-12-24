<script lang="ts">
  // Under the header while the app answers from its downloads.
  import { m } from "../../lib/paraglide/messages.js";
  import { downloads } from "../../lib/downloads.svelte";
</script>

<div class="bar" role="status">
  <span>{m.off_bar()}</span>
  {#if downloads.forced}
    <button type="button" onclick={() => downloads.setSettings({ offline: false })}>{m.off_bar_off()}</button>
  {:else}
    <button type="button" onclick={() => downloads.check()}>{m.off_bar_retry()}</button>
  {/if}
</div>

<style>
  .bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    min-height: 44px;
    padding: 0 var(--fj-gutter);
    background: var(--fj-tint);
    font-size: 14px;
    font-weight: 500;
  }
  span {
    min-width: 0;
    padding: 4px 0;
  }
  button {
    flex-shrink: 0;
    min-height: 44px;
    padding: 0;
    border: 0;
    background: transparent;
    font-size: 14px;
    font-weight: 700;
    text-decoration: underline;
    text-underline-offset: 3px;
  }
</style>
