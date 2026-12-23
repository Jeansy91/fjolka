<script lang="ts">
  // A small notice for something that is not set up: what is missing and what adding it gives.
  import type { Snippet } from "svelte";
  import Icon from "./Icon.svelte";

  let { title, children }: { title: string; children: Snippet } = $props();
</script>

<div class="hint">
  <span class="icon" aria-hidden="true"><Icon name="info" size={20} /></span>
  <div class="text">
    <strong>{title}</strong>
    <p>{@render children()}</p>
  </div>
</div>

<style>
  .hint {
    display: flex;
    gap: 12px;
    align-items: flex-start;
    padding: 12px 14px;
    border-radius: 14px;
    background: var(--fj-alt-tint);
    font-size: 14px;
  }
  .icon {
    display: inline-flex;
    flex-shrink: 0;
    margin-top: 1px;
    color: var(--fj-text);
  }
  .text {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  p {
    margin: 0;
    color: var(--fj-muted);
    line-height: 1.5;
  }
  .text :global(code) {
    font-size: 13px;
    padding: 1px 6px;
    border-radius: 6px;
    background: var(--fj-surface);
    color: var(--fj-text);
    overflow-wrap: anywhere;
  }
</style>
