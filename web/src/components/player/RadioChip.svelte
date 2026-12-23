<script lang="ts">
  // "Radio: <seed>" with a button that ends radio mode (the current song keeps playing).
  import { m } from "../../lib/paraglide/messages.js";
  import { player } from "../../lib/player.svelte";
  import Icon from "../ui/Icon.svelte";

  let { compact = false }: { compact?: boolean } = $props();
</script>

{#if player.radio}
  <div class="chip" class:compact title={m.radio_now({ name: player.radio.label })}>
    <Icon name="radio" size={16} />
    <span class="label">{m.radio_now({ name: player.radio.label })}</span>
    <button type="button" class="stop" aria-label={m.radio_stop()} title={m.radio_stop()} onclick={() => player.stopRadio()}>
      <Icon name="close" size={14} />
    </button>
  </div>
{/if}

<style>
  .chip {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    max-width: 100%;
    min-height: 44px;
    padding: 0 4px 0 14px;
    border-radius: 22px;
    background: var(--fj-tint);
    color: var(--fj-text);
    font-size: 14px;
    font-weight: 600;
  }
  .chip.compact {
    flex: 0 1 200px;
    min-width: 110px;
    min-height: 36px;
    border-radius: 18px;
    padding-left: 12px;
  }
  .label {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .stop {
    position: relative;
    flex-shrink: 0;
    width: 36px;
    height: 36px;
    border: 0;
    border-radius: 18px;
    background: transparent;
    color: var(--fj-text);
    display: flex;
    align-items: center;
    justify-content: center;
  }
  .compact .stop {
    width: 30px;
    height: 30px;
    border-radius: 15px;
  }
  .stop::after {
    content: "";
    position: absolute;
    inset: -4px; /* a 44 px touch target */
  }
  .stop:hover {
    background: var(--fj-bg);
  }
</style>
