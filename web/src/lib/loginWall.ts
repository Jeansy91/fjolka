// The wall of tiles behind the sign-in card (LoginBackdrop.svelte): how many
// tiles cover the window, and what each of them looks like.

/** Tilt of the wall in degrees, counter-clockwise. */
export const ANGLE = 12;

/** How far the wall drifts, in screen pixels: right and up. */
export const DRIFT = { x: 72, y: 36 };

/**
 * Size of the wall for a viewport of `width` x `height` pixels, so that the
 * tilted wall covers the viewport during the whole drift. The wall starts
 * centred on the viewport. Columns and rows are odd: one tile sits on the
 * centre and a larger window only adds tiles around the outside.
 */
export function wallSize(width: number, height: number) {
  const { tile, gap } = width <= 600 ? { tile: 118, gap: 10 } : { tile: 182, gap: 16 };
  const pitch = tile + gap;
  const rad = (ANGLE * Math.PI) / 180;
  const cos = Math.cos(rad);
  const sin = Math.sin(rad);
  const neededWidth = width * cos + height * sin + 2 * (DRIFT.x * cos + DRIFT.y * sin);
  const neededHeight = width * sin + height * cos + 2 * (DRIFT.x * sin + DRIFT.y * cos);
  // Smallest odd n with n * pitch - gap >= needed.
  const count = (needed: number) => {
    const n = Math.ceil((needed + gap) / pitch);
    return n % 2 === 0 ? n + 1 : n;
  };
  return { tile, gap, cols: count(neededWidth), rows: count(neededHeight) };
}

export type Tile = { bg: string; fg: string; shape: string; kind: "shape" | "bars" | "rings" };

// Purely theme colours, no library art: the visitor is not signed in yet.
const palette = [
  { bg: "var(--fj-text)", fg: "var(--fj-block)" },
  { bg: "var(--fj-alt)", fg: "var(--fj-text)" },
  { bg: "var(--fj-tint)", fg: "var(--fj-text)" },
  { bg: "var(--fj-alt-tint)", fg: "var(--fj-block)" },
  { bg: "var(--fj-block)", fg: "var(--fj-on-block)" },
  { bg: "var(--fj-surface)", fg: "var(--fj-alt)" },
];
const shapes = ["50%", "16%", "50% 50% 0 0", "0 50% 50% 50%", "50% 0"];

/** Mixes two tile coordinates into a 32 bit seed. */
function hash(col: number, row: number) {
  let h = Math.imul(col, 0x27d4eb2d) ^ Math.imul(row, 0x165667b1) ^ 7;
  h = Math.imul(h ^ (h >>> 16), 0x85ebca6b);
  h = Math.imul(h ^ (h >>> 13), 0xc2b2ae35);
  return (h ^ (h >>> 16)) >>> 0;
}

/** Small seeded PRNG, returns numbers in [0, 1). */
function mulberry32(seed: number) {
  return () => {
    seed = (seed + 0x6d2b79f5) | 0;
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/**
 * The tile at `col`, `row`, counted from the centre tile (0, 0). It depends on
 * the coordinates only, so the page looks the same on every visit and resizing
 * the window does not reshuffle it.
 */
export function wallTile(col: number, row: number): Tile {
  const rand = mulberry32(hash(col, row));
  const r = rand();
  return {
    ...palette[Math.floor(rand() * palette.length)],
    shape: shapes[Math.floor(rand() * shapes.length)],
    kind: r < 0.14 ? "bars" : r < 0.24 ? "rings" : "shape",
  };
}
