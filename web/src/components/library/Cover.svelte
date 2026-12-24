<script lang="ts">
  import { coverSrcset, coverUrl } from "../../lib/api";
  import { covers } from "../../lib/covers.svelte";
  import { forgetShown, rememberShown, wasShown } from "../../lib/shownImages";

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

  // A new object per image, so what follows starts over when the component is
  // reused for another album. An image shown before is there at once: no
  // placeholder, no fade, no blank frame.
  // The size belongs to it, as the browser picks another file for another one.
  const key = $derived(`${imgSrc} ${shownSizes}`);
  const image = $derived({ key, shown: wasShown(key), failed: false });
  let loaded = $derived(image.shown);
  let failed = $derived(image.failed);

  function show() {
    rememberShown(image.key);
    loaded = true;
  }

  function fail() {
    forgetShown(image.key);
    loaded = false;
    failed = true;
  }

  // For an image that is complete before its load event.
  function adopt(img: HTMLImageElement) {
    if (img.complete && img.naturalWidth > 0) show();
  }
</script>

<div class="cover" style:width={size} style:border-radius={radius} style:background={v.bg}>
  {#if !loaded}
    <div class="shape" style:border-radius={v.shape} style:background={v.fg} aria-hidden="true"></div>
  {/if}
  {#if hasCover && !failed}
    <!-- loading and decoding go before the URLs: they must be set first. -->
    <img
      loading={image.shown ? "eager" : "lazy"}
      decoding={image.shown ? "sync" : "async"}
      sizes={shownSizes}
      srcset={imgSrcset}
      src={imgSrc}
      {alt}
      class:loaded
      class:instant={image.shown}
      use:adopt
      onload={show}
      onerror={fail}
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
  img.instant {
    transition: none;
  }
</style>
