<script lang="ts">
  // The Fjolka mark: fir tree of EQ bars with a light at the top, themed.
  let { size = 30 }: { size?: number } = $props();
</script>

<svg viewBox="0 0 64 64" width={size} height={size} aria-hidden="true">
  <rect width="64" height="64" rx="15" fill="var(--fj-block)" />
  <g fill="var(--fj-on-block)">
    <rect x="11" y="40" width="7" height="12" rx="3.5" />
    <rect x="19.75" y="30" width="7" height="22" rx="3.5" />
    <rect x="28.5" y="26" width="7" height="26" rx="3.5" />
    <rect x="37.25" y="30" width="7" height="22" rx="3.5" />
    <rect x="46" y="40" width="7" height="12" rx="3.5" />
  </g>
  <rect x="28.5" y="10" width="7" height="9" rx="3.5" fill="#fff" />
</svg>

<style>
  svg {
    flex: none;
    display: block;
  }
</style>
