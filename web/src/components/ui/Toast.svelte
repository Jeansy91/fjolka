<script lang="ts">
  import { toast } from "../../lib/toast.svelte";
</script>

<div class="toast-region" role="status" aria-live="polite">
  {#if toast.message}
    <!-- svelte-ignore a11y_no_static_element_interactions (only holds the timer) -->
    <div
      class="toast"
      class:actionable={toast.action}
      onpointerenter={() => toast.hold()}
      onpointerleave={() => toast.resume()}
      onfocusin={() => toast.hold()}
      onfocusout={() => toast.resume()}
    >
      <span>{toast.message}</span>
      {#if toast.action}
        <button type="button" onclick={() => toast.act()}>{toast.action.label}</button>
      {/if}
    </div>
  {/if}
</div>

<style>
  .toast-region {
    position: fixed;
    left: 50%;
    bottom: calc(var(--fj-player-h) + 16px);
    transform: translateX(-50%);
    z-index: 60;
    width: max-content;
    max-width: calc(100vw - 32px);
    pointer-events: none;
  }
  .toast {
    background: var(--fj-text);
    color: var(--fj-bg);
    padding: 12px 20px;
    border-radius: 22px;
    font-size: 15px;
    font-weight: 600;
    white-space: nowrap;
    max-width: calc(100vw - 32px);
    overflow: hidden;
    text-overflow: ellipsis;
    box-shadow: 0 12px 32px -12px rgb(0 0 0 / 0.4);
    animation: rise 0.18s ease-out;
  }
  .actionable {
    pointer-events: auto;
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 4px 4px 4px 20px;
    border-radius: 26px;
    white-space: normal;
    line-height: 1.3;
  }
  button {
    flex-shrink: 0;
    height: 44px;
    padding: 0 16px;
    border: 0;
    border-radius: 22px;
    background: color-mix(in srgb, var(--fj-bg) 18%, transparent);
    color: inherit;
    font-weight: 700;
  }
  button:hover {
    background: color-mix(in srgb, var(--fj-bg) 30%, transparent);
  }
  button:focus-visible {
    outline: 2px solid var(--fj-bg);
    outline-offset: -4px;
  }
  @keyframes rise {
    from {
      opacity: 0;
      transform: translateY(8px);
    }
  }
</style>
