<script lang="ts">
  // A small status label. The tone picks the colours: `ok` is the theme
  // colour, `info` and `wait` are soft tints, `muted` an outline.
  let { tone = "muted", label }: { tone?: "ok" | "info" | "wait" | "muted"; label: string } = $props();
</script>

<span class="chip {tone}">{label}</span>

<style>
  .chip {
    display: inline-flex;
    align-items: center;
    height: 26px;
    padding: 0 11px;
    border-radius: 13px;
    font-size: 13px;
    font-weight: 600;
    white-space: nowrap;
    width: fit-content;
  }
  .ok {
    background: var(--fj-block);
    color: var(--fj-on-block);
  }
  .info {
    background: var(--fj-tint);
    color: var(--fj-text);
  }
  .wait {
    background: var(--fj-alt-tint);
    color: var(--fj-text);
  }
  .muted {
    box-shadow: inset 0 0 0 1px var(--fj-line);
    color: var(--fj-muted);
  }
</style>
