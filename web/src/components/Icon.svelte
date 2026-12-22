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
    external: "M14 4h6v6M20 4l-9 9M18 14v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h5",
    upload: "M12 16V5M7.5 9.5L12 5l4.5 4.5M5 19.5h14",
    close: "M6 6l12 12M18 6L6 18",
    shuffle: "M4 7h3.5c2 0 3.2 1 4.3 2.7l2.4 4.6c1.1 1.7 2.3 2.7 4.3 2.7H20M4 17h3.5c1.3 0 2.2-.4 3-1.2M13.5 8.2c.8-.8 1.7-1.2 3-1.2H20M17.5 4.5 20 7l-2.5 2.5M17.5 14.5 20 17l-2.5 2.5",
    mic: "M12 3a3 3 0 0 0-3 3v5a3 3 0 0 0 6 0V6a3 3 0 0 0-3-3zM6 11a6 6 0 0 0 12 0M12 17v4",
    queue: "M4 6h12M4 11h12M4 16h7M17 14v7M13.5 17.5h7",
    playnext: "M4 6h10M4 11h10M4 16h6M15 13l5 3.5-5 3.5z",
    grip: "M9 6h.01M15 6h.01M9 12h.01M15 12h.01M9 18h.01M15 18h.01",
    volume: "M4 9v6h4l5 4V5L8 9zM16 9a4 4 0 0 1 0 6M18.5 6.5a7.5 7.5 0 0 1 0 11",
    mute: "M4 9v6h4l5 4V5L8 9zM17 9l5 6M22 9l-5 6",
    dots: "M5 12h.01M12 12h.01M19 12h.01",
    user: "M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8zM4 20c1.5-3.5 4.5-5 8-5s6.5 1.5 8 5",
    palette: "M12 3a9 9 0 1 0 0 18c1.2 0 1.8-.8 1.8-1.7 0-1.3-1-1.6-1-2.8 0-1 .8-1.5 1.8-1.5H17a4 4 0 0 0 4-4c0-4.4-4-8-9-8zM7.5 11h.01M10 7.5h.01M14.5 7.5h.01",
    lock: "M6 11h12v9H6zM8.5 11V8a3.5 3.5 0 0 1 7 0v3",
    disc: "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM12 10a2 2 0 1 0 0 4 2 2 0 0 0 0-4z",
    headphones: "M4 15v-3a8 8 0 0 1 16 0v3M4 15h3v5H5a1 1 0 0 1-1-1zM20 15h-3v5h2a1 1 0 0 0 1-1z",
    people: "M9 11a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7zM2.5 20c1-3.2 3.5-5 6.5-5s5.5 1.8 6.5 5M16 4.3a3.5 3.5 0 0 1 0 6.4M18 15c2 .6 3.3 2.4 3.8 5",
    image: "M4 5h16v14H4zM4 16l5-5 4 4 3-3 4 4M15 8.5h.01",
    radio: "M12 13.5a1.5 1.5 0 1 0 0-3 1.5 1.5 0 0 0 0 3zM8.5 16a5.5 5.5 0 0 1 0-8M15.5 8a5.5 5.5 0 0 1 0 8M5.3 19a10 10 0 0 1 0-14M18.7 5a10 10 0 0 1 0 14",
    broom: "M14.5 3.5l6 6M13 5l-7.5 7.5 6 6L19 11M5.5 12.5L3 20.5l8-2.5M8 16l-1.5 1.5",
    imagecheck: "M4 5h16v14H4zM8 12.5l2.7 2.7L16 9.8",
    chevron: "M6 9l6 6 6-6",
    plus: "M12 5v14M5 12h14",
    check: "M5 12.5l4.5 4.5L19 7.5",
    wand: "M5 19L15 9M13 3.5l1.1 2.4 2.4 1.1-2.4 1.1L13 10.5l-1.1-2.4L9.5 7l2.4-1.1zM19 12.5l.7 1.6 1.6.7-1.6.7-.7 1.6-.7-1.6-1.6-.7 1.6-.7z",
    restore: "M4 12a8 8 0 1 0 2.6-5.9M4 4v5h5",
    heart: "M12 20s-7.5-4.6-7.5-10.2A4.3 4.3 0 0 1 12 7.2a4.3 4.3 0 0 1 7.5 2.6C19.5 15.4 12 20 12 20z",
    phone: "M8 2.5h8a1.5 1.5 0 0 1 1.5 1.5v16a1.5 1.5 0 0 1-1.5 1.5H8A1.5 1.5 0 0 1 6.5 20V4A1.5 1.5 0 0 1 8 2.5zM11 18.5h2",
    devices: "M13 17H6V6a1 1 0 0 1 1-1h11a1 1 0 0 1 1 1v2M3 17h10v2H3zM16 11h5v9h-5zM18.5 17.5h.01",
    laptop: "M5 6.5A1.5 1.5 0 0 1 6.5 5h11A1.5 1.5 0 0 1 19 6.5V16H5zM2.5 19h19",
    tablet: "M6 3h12a1 1 0 0 1 1 1v16a1 1 0 0 1-1 1H6a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1zM11 18h2",
    trash: "M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13M10 11v5M14 11v5",
    link: "M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1",
    copy: "M9 9h10v11H9zM5 15V4h10",
    inbox: "M4 13l2.2-7.5A1.5 1.5 0 0 1 7.6 4.5h8.8a1.5 1.5 0 0 1 1.4 1L20 13v5.5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1zM4 13h4.5l1 2.5h5l1-2.5H20",
    download: "M12 4v11M7.5 10.5L12 15l4.5-4.5M5 19.5h14",
    clock: "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM12 7v5l3 2",
    pencil: "M4 20l1-4.5L16.5 4a2 2 0 0 1 3 3L8 18.5zM14.5 6l3.5 3.5",
    info: "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM12 11v5.5M12 7.6h.01",
    sparkle: "M10.5 4l1.7 4.8 4.8 1.7-4.8 1.7-1.7 4.8-1.7-4.8L4 10.5l4.8-1.7zM18.5 3v4M16.5 5h4M18 15.5v4M16 17.5h4",
    cast: "M3 8V6.5A1.5 1.5 0 0 1 4.5 5h15A1.5 1.5 0 0 1 21 6.5v11a1.5 1.5 0 0 1-1.5 1.5H14M3 12.5A8.5 8.5 0 0 1 11.5 21M3 16.5A4.5 4.5 0 0 1 7.5 21M3 21h.01",
    tv: "M4 5h16a1 1 0 0 1 1 1v10a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V6a1 1 0 0 1 1-1zM8 21h8M12 17v4",
    speaker: "M7 3h10a1 1 0 0 1 1 1v16a1 1 0 0 1-1 1H7a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1zM12 12a3 3 0 1 0 0 6 3 3 0 0 0 0-6zM12 7.5h.01",
    speakers: "M3 7h7v13H3zM14 4h7v13h-7zM6.5 13a2 2 0 1 0 0 4 2 2 0 0 0 0-4zM17.5 10a2 2 0 1 0 0 4 2 2 0 0 0 0-4zM6.5 10h.01M17.5 7h.01",
    airplay: "M7 17H4.5A1.5 1.5 0 0 1 3 15.5v-9A1.5 1.5 0 0 1 4.5 5h15A1.5 1.5 0 0 1 21 6.5v9a1.5 1.5 0 0 1-1.5 1.5H17M12 14l5.5 6.5h-11z",
    language: "M4 5h9M8.5 3v2M6 5c1 4 3.5 7 7 8.5M11 5c-1 4-3.5 7-7 8.5M13 21l4-10 4 10M14.5 17.5h5",
  } as const;
  export type IconName = keyof typeof paths;
  const filled = new Set<IconName>(["play", "pause", "next", "prev"]);
</script>

<script lang="ts">
  let { name, size = 18, solid }: { name: IconName; size?: number; solid?: boolean } = $props();
  const isFilled = $derived(solid ?? filled.has(name));
</script>

<svg
  width={size}
  height={size}
  viewBox="0 0 24 24"
  aria-hidden="true"
  fill={isFilled ? "currentColor" : "none"}
  stroke={isFilled && !solid ? "none" : "currentColor"}
  stroke-width="2"
  stroke-linecap="round"
  stroke-linejoin="round"
>
  <path d={paths[name]} />
</svg>
