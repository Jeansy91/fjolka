<script lang="ts">
  import { toast } from "../../lib/toast.svelte";
</script>

<div class="toast-region" role="status" aria-live="polite">
  {#if toast.message}
    <div class="toast">{toast.message}</div>
  {/if}
</div>

<style>
  .toast-region {
    position: fixed;
    left: 50%;
    bottom: calc(var(--fj-player-h) + 16px);
    transform: translateX(-50%);
    z-index: 60;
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
  @keyframes rise {
    from {
      opacity: 0;
      transform: translateY(8px);
    }
  }
</style>
