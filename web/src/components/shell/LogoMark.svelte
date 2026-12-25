<script lang="ts">
  // The Fjolka mark: a play button as a mountain with the midnight sun rising behind it, themed.
  let { size = 30 }: { size?: number } = $props();
</script>

<svg viewBox="0 0 64 64" width={size} height={size} aria-hidden="true">
  <rect width="64" height="64" rx="15" fill="var(--fj-block)" />
  <path
    d="M15 19 C15 15 18.5 13.5 21.8 15.4 L50 31.5 Q56.1 35 50 38.5 L21.8 54.6 C18.5 56.5 15 55 15 51 Z"
    fill="var(--fj-on-block)"
  />
  <path d="M29.52 17.27 A11.5 11.5 0 1 1 49.40 28.62 Z" fill="#fff" />
</svg>

<style>
  svg {
    flex: none;
    display: block;
  }
</style>
