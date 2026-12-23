<script lang="ts">
  import type { Mix } from "../../lib/api";
  import Cover from "../library/Cover.svelte";

  // The covers of a mix as a 2x2 collage. With fewer than four albums the
  // first ones repeat on the diagonal, with one album it fills the square.
  let { mix, size = "100%", radius = "20px" }: { mix: Pick<Mix, "albums" | "id">; size?: string; radius?: string } = $props();

  const albums = $derived(mix.albums.slice(0, 4));
  const cells = $derived(
    albums.length >= 4
      ? albums
      : albums.length === 3
        ? [albums[0], albums[1], albums[2], albums[0]]
        : albums.length === 2
          ? [albums[0], albums[1], albums[1], albums[0]]
          : albums.length === 1
            ? [albums[0]]
            : [],
  );
</script>

<div class="collage" style:width={size} style:border-radius={radius} class:single={cells.length <= 1}>
  {#each cells as a, i (i)}
    <div class="cell">
      <Cover albumId={a.id} hasCover={a.hasCover} rev={a.coverRev} radius="0" sizes={cells.length === 1 ? "260px" : "130px"} />
    </div>
  {:else}
    <div class="cell empty"></div>
  {/each}
</div>

<style>
  .collage {
    aspect-ratio: 1 / 1;
    overflow: hidden;
    display: grid;
    grid-template-columns: 1fr 1fr;
    grid-template-rows: 1fr 1fr;
    gap: 2px;
    background: var(--fj-surface);
    flex-shrink: 0;
  }
  .collage.single {
    grid-template-columns: 1fr;
    grid-template-rows: 1fr;
  }
  .cell {
    min-width: 0;
    min-height: 0;
    overflow: hidden;
  }
  .cell :global(.cover) {
    width: 100% !important;
    height: 100%;
    aspect-ratio: auto;
  }
  .empty {
    background: var(--fj-track);
  }
</style>
