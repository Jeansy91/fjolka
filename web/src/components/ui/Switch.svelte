<script lang="ts">
  // An on/off switch, 52 x 32 px inside a 44 px touch target. The label is
  // the text next to it: pass its element id as `labelledby`.
  let {
    checked,
    labelledby,
    disabled = false,
    onchange,
  }: { checked: boolean; labelledby: string; disabled?: boolean; onchange: (on: boolean) => void } = $props();
</script>

<button type="button" class="switch" role="switch" aria-checked={checked} aria-labelledby={labelledby} {disabled} onclick={() => onchange(!checked)}>
  <span class="knob"></span>
</button>

<style>
  .switch {
    position: relative;
    width: 52px;
    height: 32px;
    flex-shrink: 0;
    border: 0;
    border-radius: 16px;
    background: var(--fj-track);
    padding: 0;
    transition: background 0.15s;
  }
  /* A 44 px tall touch target around the 32 px switch. */
  .switch::before {
    content: "";
    position: absolute;
    inset: -6px -2px;
  }
  .switch[aria-checked="true"] {
    background: var(--fj-block);
  }
  .switch:disabled {
    opacity: 0.5;
  }
  .knob {
    position: absolute;
    top: 4px;
    left: 4px;
    width: 24px;
    height: 24px;
    border-radius: 12px;
    background: var(--fj-surface);
    box-shadow: 0 1px 3px rgb(0 0 0 / 0.3);
    transition: transform 0.15s;
  }
  .switch[aria-checked="true"] .knob {
    transform: translateX(20px);
  }
</style>
