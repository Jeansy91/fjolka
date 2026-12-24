<script lang="ts">
  // Marks music stored in a lossless format. A flat fill without any edge; rows
  // that are tinted themselves set --fj-lossless-fill.
  import { m } from "../../lib/paraglide/messages.js";
</script>

<span class="lossless">{m.lossless()}</span>

<style>
  .lossless {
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
