<script lang="ts">
  import { coverSrcset, coverUrl } from "../../lib/api";
  import { covers } from "../../lib/covers.svelte";

  // Shows album art, with a geometric placeholder in theme colours until
  // (or instead of, if missing) the real image is loaded.
  let {
    albumId,
    hasCover,
    rev,
    size = "100%",
    radius = "var(--fj-radius-cover)",
    alt = "",
    sizes,
    src,
    srcset,
  }: {
    albumId: number;
    hasCover: boolean;
    rev?: number;
    size?: string;
    radius?: string;
    alt?: string;
    sizes?: string;
    /** Show this image (and its srcset) instead of the cover of the album; `albumId` then only picks the placeholder. */
    src?: string;
    srcset?: string;
  } = $props();

  // How wide the image is shown, so the browser can pick a thumbnail.
  // Fixed pixel sizes speak for themselves; grids pass a hint.
  const shownSizes = $derived(sizes ?? (/^\d+px$/.test(size) ? size : "200px"));

  const variants = [
    { bg: "var(--fj-text)", fg: "var(--fj-block)", shape: "50%" },
    { bg: "var(--fj-alt)", fg: "var(--fj-text)", shape: "16%" },
    { bg: "var(--fj-tint)", fg: "var(--fj-text)", shape: "50% 50% 0 0" },
    { bg: "var(--fj-alt-tint)", fg: "var(--fj-block)", shape: "50%" },
    { bg: "var(--fj-block)", fg: "var(--fj-surface)", shape: "0 50% 50% 50%" },
  ];
  const v = $derived(variants[albumId % variants.length]);

  const version = $derived(covers.rev(albumId, rev));
  const imgSrc = $derived(src ?? coverUrl(albumId, 256, version));
  const imgSrcset = $derived(src ? srcset : coverSrcset(albumId, version));

  let loaded = $state(false);
  let failed = $state(false);
  // Reset when the component is reused for another album.
  $effect(() => {
    imgSrc;
    loaded = false;
    failed = false;
  });
</script>

<div class="cover" style:width={size} style:border-radius={radius} style:background={v.bg}>
  {#if !loaded}
    <div class="shape" style:border-radius={v.shape} style:background={v.fg} aria-hidden="true"></div>
  {/if}
  {#if hasCover && !failed}
    <img
      src={imgSrc}
      srcset={imgSrcset}
      sizes={shownSizes}
      {alt}
      loading="lazy"
      decoding="async"
      class:loaded
      onload={() => (loaded = true)}
      onerror={() => (failed = true)}
    />
  {/if}
</div>

<style>
  .cover {
    position: relative;
    aspect-ratio: 1 / 1;
    overflow: hidden;
    flex-shrink: 0;
  }
  .shape {
    position: absolute;
    width: 56%;
    height: 56%;
    left: 22%;
    top: 22%;
  }
  img {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    object-fit: cover;
    opacity: 0;
    transition: opacity 0.2s;
  }
  img.loaded {
    opacity: 1;
  }
</style>
