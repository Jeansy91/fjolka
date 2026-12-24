// Geometry of the discovery range map: "you" at the left, rings around it, and
// songs as dots that get rarer the further out they are. Pure functions, the same
// width always gives the same picture.

export const MAP_HEIGHT = 132;
export const CENTER = { x: 22, y: MAP_HEIGHT / 2 };
const FIRST_RING = 58;

export interface Dot {
  x: number;
  y: number;
  r: number;
  /** Distance from the center. */
  d: number;
}

/** Distance between two rings; the fifth stop reaches past the far corners. */
export function ringStep(width: number): number {
  return Math.max(1, (width - CENTER.x - FIRST_RING) / 3.8);
}

/** Radius that a position (0..4, also between stops) reaches. */
export function radiusAt(position: number, width: number): number {
  return FIRST_RING + position * ringStep(width);
}

/** Position (0..4) whose edge lies at x: the edge follows the finger. */
export function positionAt(x: number, width: number): number {
  return clamp((x - CENTER.x - FIRST_RING) / ringStep(width), 0, 4);
}

/** Stop whose zone contains the point, for taps. */
export function stopAt(x: number, y: number, width: number): number {
  const d = Math.hypot(x - CENTER.x, y - CENTER.y);
  return clamp(Math.ceil((d - FIRST_RING) / ringStep(width)), 0, 4);
}

export function dots(width: number): Dot[] {
  const out: Dot[] = [];
  if (width <= 0) return out;
  const random = seeded(11);
  const reach = width - CENTER.x;
  const rings = [0, 1, 2, 3].map((i) => radiusAt(i, width));
  const tries = Math.round(width * 12);
  for (let i = 0; i < tries; i++) {
    const x = random() * (width - 16) + 8;
    const y = random() * (MAP_HEIGHT - 20) + 10;
    const size = random();
    const d = Math.hypot(x - CENTER.x, y - CENTER.y);
    const far = Math.min(1, d / reach);
    const r = 2.8 + size * 2.6;
    if (d < 24 || rings.some((ring) => Math.abs(d - ring) < r + 2.5)) continue;
    // Tight around the center, wide apart at the edge.
    const gap = 11 + 37 * far ** 1.3;
    if (out.every((o) => Math.hypot(o.x - x, o.y - y) >= gap)) out.push({ x, y, r, d });
  }
  return out;
}

function clamp(v: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, v));
}

function seeded(seed: number): () => number {
  let s = seed;
  return () => (s = (s * 16807) % 2147483647) / 2147483647;
}
