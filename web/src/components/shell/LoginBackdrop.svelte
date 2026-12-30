<script lang="ts">
  // Decorative wall of geometric "record sleeves" behind the sign-in card.
  // It grows with the window so that it always fills it; size and pattern
  // come from lib/loginWall.ts.
  import { ANGLE, DRIFT, wallSize, wallTile } from "../../lib/loginWall.ts";

  let width = $state(window.innerWidth);
  let height = $state(window.innerHeight);
  const size = $derived(wallSize(width, height));
  // Row by row, with coordinates counted from the centre tile.
  const tiles = $derived(
    Array.from({ length: size.cols * size.rows }, (_, i) => {
      const col = (i % size.cols) - (size.cols - 1) / 2;
      const row = Math.floor(i / size.cols) - (size.rows - 1) / 2;
      return { key: `${col},${row}`, ...wallTile(col, row) };
    }),
  );
</script>

<svelte:window bind:innerWidth={width} bind:innerHeight={height} />

<div class="backdrop" aria-hidden="true">
  <div
    class="wall"
    style:--cols={size.cols}
    style:--tile="{size.tile}px"
    style:--gap="{size.gap}px"
    style:--angle="{-ANGLE}deg"
    style:--drift-x="{DRIFT.x}px"
    style:--drift-y="{DRIFT.y}px"
  >
    {#each tiles as t (t.key)}
      <div class="tile" style:background={t.bg} style:--fg={t.fg}>
        {#if t.kind === "bars"}
          <div class="bars"><i></i><i></i><i></i><i></i><i></i></div>
        {:else if t.kind === "rings"}
          <div class="rings"></div>
        {:else}
          <div class="shape" style:border-radius={t.shape}></div>
        {/if}
      </div>
    {/each}
  </div>
  <div class="scrim"></div>
</div>

<style>
  .backdrop {
    position: fixed;
    inset: 0;
    overflow: hidden;
    z-index: 0;
    background: var(--fj-bg);
  }
  .wall {
    position: absolute;
    left: 50%;
    top: 50%;
    width: max-content;
    display: grid;
    grid-template-columns: repeat(var(--cols), var(--tile));
    gap: var(--gap);
    transform: translate(-50%, -50%) rotate(var(--angle));
    animation: drift 90s linear infinite alternate;
  }
  .tile {
    position: relative;
    aspect-ratio: 1;
    border-radius: 24px;
    overflow: hidden;
  }
  .shape {
    position: absolute;
    width: 56%;
    height: 56%;
    left: 22%;
    top: 22%;
    background: var(--fg);
  }
  .rings {
    position: absolute;
    inset: 20%;
    border-radius: 50%;
    background: radial-gradient(circle, var(--fg) 0 18%, transparent 19% 40%, var(--fg) 41%);
  }
  .bars {
    position: absolute;
    inset: 22% 18%;
    display: flex;
    align-items: flex-end;
    justify-content: center;
    gap: 8%;
  }
  .bars i {
    width: 12%;
    border-radius: 99px;
    background: var(--fg);
  }
  .bars i:nth-child(1),
  .bars i:nth-child(5) {
    height: 30%;
  }
  .bars i:nth-child(2),
  .bars i:nth-child(4) {
    height: 58%;
  }
  .bars i:nth-child(3) {
    height: 72%;
  }
  /* Softens the wall a little so the card stays the focus. */
  .scrim {
    position: absolute;
    inset: 0;
    background: color-mix(in srgb, var(--fj-bg) 28%, transparent);
  }
  :global(:root[data-mode="dark"]) .scrim {
    background: color-mix(in srgb, var(--fj-bg) 55%, transparent);
  }
  @keyframes drift {
    from {
      transform: translate(-50%, -50%) rotate(var(--angle));
    }
    to {
      transform: translate(calc(-50% + var(--drift-x)), calc(-50% - var(--drift-y))) rotate(var(--angle));
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .wall {
      animation: none;
    }
  }
  @media (max-width: 600px) {
    .tile {
      border-radius: 16px;
    }
  }
</style>
