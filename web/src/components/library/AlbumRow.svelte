<script lang="ts">
  // A single horizontally scrolling row of album cards (carousel), with a
  // link to the full list and prev/next buttons on desktop.
  import { m } from "../../lib/paraglide/messages.js";
  import type { Album } from "../../lib/api";
  import { RowScroll } from "../../lib/rowScroll.svelte";
  import AlbumCard from "./AlbumCard.svelte";
  import RowArrows from "../ui/RowArrows.svelte";

  let { title, albums, href }: { title: string; albums: Album[]; href: string } = $props();

  const scroll = new RowScroll();
</script>

<div class="head">
  <h2 class="section-title">{title}</h2>
  <div class="tools">
    {#if scroll.overflows}
      <a class="all" {href} aria-label={`${m.show_all_link()}: ${title}`}>{m.show_all_link()}</a>
    {/if}
    <RowArrows {scroll} />
  </div>
</div>
<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
<ul class="row fade-row bleeds" tabindex="0" aria-label={title} {@attach scroll.attach}>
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
  .row {
    list-style: none;
    /* Room for the focus rings of the cards. */
    margin: -5px;
    padding: 5px;
    scroll-padding-inline: var(--fj-fade-width);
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
