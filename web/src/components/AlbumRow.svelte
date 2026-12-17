<script lang="ts">
  // A single horizontally scrolling row of album cards (carousel), with a
  // link to the full list and prev/next buttons on desktop.
  import { m } from "../lib/paraglide/messages.js";
  import type { Album } from "../lib/api";
  import AlbumCard from "./AlbumCard.svelte";
  import Icon from "./Icon.svelte";

  let { title, albums, href }: { title: string; albums: Album[]; href: string } = $props();

  let row = $state<HTMLElement>();
  let atStart = $state(true);
  let atEnd = $state(false);
  let overflows = $state(false);

  function update() {
    if (!row) return;
    atStart = row.scrollLeft <= 1;
    overflows = row.scrollWidth > row.clientWidth + 1;
    atEnd = row.scrollLeft + row.clientWidth >= row.scrollWidth - 1;
  }
  $effect(() => {
    albums;
    const el = row;
    if (!el) return;
    update();
    const ro = new ResizeObserver(update);
    ro.observe(el);
    return () => ro.disconnect();
  });

  function page(dir: 1 | -1) {
    row?.scrollBy({ left: dir * row.clientWidth * 0.85, behavior: "smooth" });
  }
</script>

<div class="head">
  <h2 class="section-title">{title}</h2>
  <div class="tools">
    {#if overflows}
      <a class="all" {href} aria-label={`${m.show_all_link()}: ${title}`}>{m.show_all_link()}</a>
      <button type="button" class="nav" aria-label={m.previous()} disabled={atStart} onclick={() => page(-1)}>
        <span class="flip"><Icon name="arrow" size={18} /></span>
      </button>
      <button type="button" class="nav" aria-label={m.next()} disabled={atEnd} onclick={() => page(1)}>
        <Icon name="arrow" size={18} />
      </button>
    {/if}
  </div>
</div>
<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
<ul class="row" tabindex="0" aria-label={title} bind:this={row} onscroll={update}>
  {#each albums as album (album.id)}
    <li><AlbumCard {album} /></li>
  {/each}
</ul>

<style>
  .head {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 12px;
    margin-bottom: 16px;
  }
  .head :global(.section-title) {
    margin: 0;
  }
  .tools {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .all {
    font-size: 14px;
    font-weight: 600;
    color: var(--fj-muted);
    margin-right: 4px;
    min-height: 44px;
    display: inline-flex;
    align-items: center;
  }
  .all:hover {
    color: var(--fj-text);
    text-decoration: underline;
    text-underline-offset: 3px;
  }
  .nav {
    width: 36px;
    height: 36px;
    border-radius: 50%;
    border: 0;
    padding: 0;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    background: var(--fj-surface);
    color: var(--fj-text);
    box-shadow: 0 0 0 1px var(--fj-line);
    cursor: pointer;
    align-self: center;
  }
  .nav:disabled {
    opacity: 0.35;
    cursor: default;
  }
  .flip {
    display: inline-flex;
    transform: scaleX(-1);
  }
  .row {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    gap: 16px;
    overflow-x: auto;
    scroll-snap-type: x proximity;
    scrollbar-width: none;
  }
  .row::-webkit-scrollbar {
    display: none;
  }
  .row li {
    flex: 0 0 168px;
    min-width: 0;
    scroll-snap-align: start;
  }
  @media (max-width: 720px) {
    .nav {
      display: none;
    }
    .row {
      gap: 12px;
      margin-inline: calc(var(--fj-gutter) * -1);
      padding-inline: var(--fj-gutter);
      scroll-padding-inline: var(--fj-gutter);
    }
    .row li {
      flex-basis: 140px;
    }
  }
</style>
