<script lang="ts">
  // A playlist made for the person as a card: a 2×2 cover collage with a play button and two lines of
  // text. Used by the mixes and the theme playlists.
  import type { Snippet } from "svelte";
  import type { Mix } from "../../lib/api";
  import Icon from "../ui/Icon.svelte";
  import MixCover from "./MixCover.svelte";

  let {
    cover,
    href,
    title,
    sub,
    openLabel,
    playLabel,
    onplay,
    busy = false,
    discovery = false,
    breakTitle = false,
    badge,
  }: {
    cover: Pick<Mix, "id" | "palette" | "albums">;
    href: string;
    title: string;
    sub: string;
    openLabel: string;
    playLabel: string;
    onplay: () => void;
    busy?: boolean;
    /** The discovery mix looks different. */
    discovery?: boolean;
    /** The title may break inside a word. */
    breakTitle?: boolean;
    /** Decorative mark at the top left of the cover. */
    badge?: Snippet;
  } = $props();
</script>

<div class="mix" data-palette={cover.palette} class:discovery>
  <div class="wrap">
    <a class="face" {href} aria-label={openLabel}>
      <MixCover mix={cover} radius="18px" />
    </a>
    {#if badge}
      <span class="badge" aria-hidden="true">{@render badge()}</span>
    {/if}
    <button type="button" class="play" aria-label={playLabel} disabled={busy} onclick={onplay}>
      <Icon name="play" size={20} />
    </button>
  </div>
  <a class="text" {href} tabindex="-1" aria-hidden="true">
    <span class="title" class:anywhere={breakTitle}>{title}</span>
    <span class="sub">{sub}</span>
  </a>
</div>

<style>
  .mix {
    --accent: var(--fj-block);
    position: relative;
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding: 10px 10px 14px;
    border-radius: 26px;
    background: color-mix(in srgb, var(--accent) 20%, var(--fj-surface));
    min-width: 0;
  }
  .mix[data-palette="0"] {
    --accent: var(--fj-block);
  }
  .mix[data-palette="1"] {
    --accent: var(--fj-alt);
  }
  .mix[data-palette="2"] {
    --accent: color-mix(in srgb, var(--fj-block) 50%, var(--fj-alt));
  }
  .mix[data-palette="3"] {
    --accent: color-mix(in srgb, var(--fj-block) 55%, var(--fj-text));
  }
  .mix[data-palette="4"] {
    --accent: color-mix(in srgb, var(--fj-alt) 60%, var(--fj-text));
  }
  .mix[data-palette="5"] {
    --accent: color-mix(in srgb, var(--fj-block) 40%, var(--fj-muted));
  }
  /* The discovery mix: a dashed frame instead of a band. */
  .mix.discovery {
    --accent: var(--fj-text);
    background: var(--fj-surface);
    outline: 2px dashed var(--fj-text);
    outline-offset: -2px;
    padding-top: 16px;
  }
  .wrap {
    position: relative;
  }
  .face {
    display: block;
    border-radius: 18px;
  }
  /* Clicks go through to the cover link. */
  .badge {
    position: absolute;
    left: 10px;
    top: 10px;
    width: 44px;
    height: 44px;
    border-radius: 14px;
    background: var(--fj-block);
    color: var(--fj-on-block);
    display: flex;
    align-items: center;
    justify-content: center;
    pointer-events: none;
  }
  .face:focus-visible {
    outline: 3px solid var(--fj-text);
    outline-offset: 2px;
  }
  .text {
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: 0 6px;
    min-width: 0;
  }
  .title {
    font-size: 17px;
    font-weight: 700;
    letter-spacing: -0.01em;
  }
  /* Names people typed themselves may have no place to break. */
  .title.anywhere {
    overflow-wrap: anywhere;
  }
  .sub {
    font-size: 14px;
    line-height: 1.3;
    color: var(--fj-muted);
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    overflow: hidden;
    min-height: 2.6em;
  }
  .play {
    position: absolute;
    right: 10px;
    bottom: 10px;
    width: 48px;
    height: 48px;
    border-radius: 24px;
    border: 0;
    background: var(--fj-block);
    color: var(--fj-on-block);
    display: flex;
    align-items: center;
    justify-content: center;
    box-shadow: 0 8px 20px -8px rgb(0 0 0 / 0.5);
    opacity: 0;
    transform: translateY(6px);
    transition:
      opacity 0.15s,
      transform 0.15s;
  }
  .mix:hover .play,
  .play:focus-visible {
    opacity: 1;
    transform: none;
  }
  .play:disabled {
    cursor: progress;
  }
  /* Touch screens have no hover. */
  @media (hover: none) {
    .play {
      opacity: 1;
      transform: none;
    }
  }
</style>
