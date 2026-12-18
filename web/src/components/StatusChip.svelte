<script lang="ts">
  // A small status label. The tone picks the colours: `ok` is the theme
  // colour, `info` and `wait` are soft tints, `neutral` a flat grey, `muted`
  // an outline. `progress` (0 to 1) fills the chip from the left like a bar.
  let {
    tone = "muted",
    label,
    title,
    progress,
  }: { tone?: "ok" | "info" | "wait" | "neutral" | "muted"; label: string; title?: string; progress?: number } = $props();
</script>

<span class="chip {tone}" {title}>
  {#if progress !== undefined}<span class="fill" aria-hidden="true" style:width="{Math.min(Math.max(progress, 0), 1) * 100}%"></span>{/if}
  <span class="text">{label}</span>
</span>

<style>
  .chip {
    position: relative;
    overflow: hidden;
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
  .text {
    position: relative;
  }
  .fill {
    position: absolute;
    inset: 0 auto 0 0;
    background: color-mix(in srgb, var(--fj-block) 28%, transparent);
    transition: width 0.6s ease;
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
  .neutral {
    background: var(--fj-track);
    color: var(--fj-muted);
  }
  .muted {
    box-shadow: inset 0 0 0 1px var(--fj-line);
    color: var(--fj-muted);
  }
  @media (prefers-reduced-motion: reduce) {
    .fill {
      transition: none;
    }
  }
</style>
