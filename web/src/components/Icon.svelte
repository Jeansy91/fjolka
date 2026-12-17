<script lang="ts" module>
  // Stroke icons drawn on a 24px grid.
  const paths = {
    play: "M7 4.5v15l12-7.5z",
    pause: "M6 4h4v16H6zM14 4h4v16h-4z",
    next: "M5 5l10 7-10 7zM16 5h3v14h-3z",
    prev: "M19 5L9 12l10 7zM5 5h3v14H5z",
    search: "M11 4a7 7 0 1 0 0 14 7 7 0 0 0 0-14zM20 20l-4-4",
    moon: "M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5z",
    sun: "M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8zM12 2v2M12 20v2M2 12h2M20 12h2M5 5l1.5 1.5M17.5 17.5L19 19M5 19l1.5-1.5M17.5 6.5L19 5",
    arrow: "M5 12h14M13 6l6 6-6 6",
    close: "M6 6l12 12M18 6L6 18",
    volume: "M4 9v6h4l5 4V5L8 9zM16 9a4 4 0 0 1 0 6M18.5 6.5a7.5 7.5 0 0 1 0 11",
    mute: "M4 9v6h4l5 4V5L8 9zM17 9l5 6M22 9l-5 6",
    language: "M4 5h9M8.5 3v2M6 5c1 4 3.5 7 7 8.5M11 5c-1 4-3.5 7-7 8.5M13 21l4-10 4 10M14.5 17.5h5",
  } as const;
  export type IconName = keyof typeof paths;
  const filled = new Set<IconName>(["play", "pause", "next", "prev"]);
</script>

<script lang="ts">
  let { name, size = 18 }: { name: IconName; size?: number } = $props();
</script>

<svg
  width={size}
  height={size}
  viewBox="0 0 24 24"
  aria-hidden="true"
  fill={filled.has(name) ? "currentColor" : "none"}
  stroke={filled.has(name) ? "none" : "currentColor"}
  stroke-width="2"
  stroke-linecap="round"
  stroke-linejoin="round"
>
  <path d={paths[name]} />
</svg>
