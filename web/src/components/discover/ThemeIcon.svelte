<script lang="ts">
  // The icon of a theme playlist, drawn like ui/Icon.svelte. Decorative: the name next to it says it.
  import { themeIconPath } from "../../lib/themeIcons";

  let { name, size = 18 }: { name: string | null | undefined; size?: number } = $props();
</script>

<svg
  width={size}
  height={size}
  viewBox="0 0 24 24"
  aria-hidden="true"
  fill="none"
  stroke="currentColor"
  stroke-width="2"
  stroke-linecap="round"
  stroke-linejoin="round"
>
  <path d={themeIconPath(name)} />
</svg>
