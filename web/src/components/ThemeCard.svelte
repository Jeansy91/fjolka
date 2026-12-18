<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import type { Theme } from "../lib/api";
    import Icon from "./Icon.svelte";
  import MixCover from "./MixCover.svelte";

  let { theme, onplay, busy = false }: { theme: Theme; onplay: () => void; busy?: boolean } = $props();
  const sub = $derived(theme.terms.length ? theme.terms.slice(0, 2).join(" · ") : m.track_count({ count: String(theme.trackCount) }));
</script>

<div class="mix" data-palette={theme.palette}>
  <div class="wrap">
    <a class="face" href={`/themes/${theme.id}`} aria-label={m.theme_open({ name: theme.name })}>
      <MixCover mix={theme} radius="18px" />
    </a>
    <button type="button" class="play" aria-label={m.theme_play({ name: theme.name })} disabled={busy} onclick={onplay}>
      <Icon name="play" size={20} />
    </button>
  </div>
  <a class="text" href={`/themes/${theme.id}`} tabindex="-1" aria-hidden="true">
    <span class="title">{theme.name}</span>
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
  .wrap {
    position: relative;
  }
  .face {
    display: block;
    border-radius: 18px;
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
