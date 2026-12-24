<script lang="ts">
  import { m } from "../../lib/paraglide/messages.js";
  import { losslessDetail } from "../../lib/lossless";
  import { prefs } from "../../lib/prefs.svelte";

  // Marks music stored in a lossless format and names the type; renders nothing
  // for lossy music. A flat fill without any edge; rows that are tinted
  // themselves set --fj-lossless-fill.
  let { type, bitDepth, sampleRate }: { type: string | null | undefined; bitDepth?: number | null; sampleRate?: number | null } = $props();

  const label = $derived(type === "mixed" ? m.lossless() : type);
  const title = $derived.by(() => {
    if (!type) return "";
    const detail = losslessDetail(type, bitDepth, sampleRate, prefs.locale, (n) => m.lossless_bits({ bits: String(n) }));
    return detail ? m.lossless_title({ detail }) : m.lossless();
  });
</script>

{#if type}
  <span class="lossless" {title}><span aria-hidden="true">{label}</span><span class="visually-hidden">{title}</span></span>
{/if}

<style>
  .lossless {
    position: relative;
    display: inline-block;
    flex-shrink: 0;
    height: 18px;
    padding: 0 6px;
    border-radius: 6px;
    background: var(--fj-lossless-fill, var(--fj-tint));
    color: var(--fj-text);
    font-size: 11px;
    font-weight: 600;
    line-height: 18px;
    letter-spacing: 0;
    white-space: nowrap;
  }
</style>
