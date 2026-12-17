<script lang="ts">
  // Decorative wall of geometric "record sleeves" behind the sign-in card.
  // Purely theme colours, no library art: the visitor is not signed in yet.
  // The pattern is deterministic so the page looks the same on every visit.
  type Tile = { bg: string; fg: string; shape: string; kind: "shape" | "bars" | "rings" };

  const palette = [
    { bg: "var(--fj-text)", fg: "var(--fj-block)" },
    { bg: "var(--fj-alt)", fg: "var(--fj-text)" },
    { bg: "var(--fj-tint)", fg: "var(--fj-text)" },
    { bg: "var(--fj-alt-tint)", fg: "var(--fj-block)" },
    { bg: "var(--fj-block)", fg: "var(--fj-on-block)" },
    { bg: "var(--fj-surface)", fg: "var(--fj-alt)" },
  ];
  const shapes = ["50%", "16%", "50% 50% 0 0", "0 50% 50% 50%", "50% 0"];

  const COLS = 9;
  const ROWS = 6;
  const tiles: Tile[] = [];
  let seed = 7;
  const rand = () => (seed = (seed * 16807) % 2147483647) / 2147483647;
  for (let i = 0; i < COLS * ROWS; i++) {
    const r = rand();
    tiles.push({
      ...palette[Math.floor(rand() * palette.length)],
      shape: shapes[Math.floor(rand() * shapes.length)],
      kind: r < 0.14 ? "bars" : r < 0.24 ? "rings" : "shape",
    });
  }
</script>

<div class="backdrop" aria-hidden="true">
  <div class="wall" style:--cols={COLS}>
    {#each tiles as t, i (i)}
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
    width: calc(var(--cols) * 196px);
    display: grid;
    grid-template-columns: repeat(var(--cols), 1fr);
    gap: 16px;
    transform: translate(-50%, -50%) rotate(-12deg);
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
    to {
      transform: translate(-46%, -53%) rotate(-12deg);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .wall {
      animation: none;
    }
  }
  @media (max-width: 600px) {
    .wall {
      width: calc(var(--cols) * 128px);
      gap: 10px;
    }
    .tile {
      border-radius: 16px;
    }
  }
</style>
