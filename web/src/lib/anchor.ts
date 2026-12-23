// Where a popup goes next to the button that opened it (viewport coordinates).

export interface Spot {
  left: number;
  top: number;
  /** The popup scrolls inside this height. */
  maxHeight: number;
}

/**
 * Left edges aligned if that fits, else right edges, clamped to the viewport.
 * Below the anchor, or above it when there isn't room below.
 */
export function anchorSpot(
  anchor: { left: number; right: number; top: number; bottom: number },
  size: { width: number; height: number },
  view: { width: number; height: number },
  gap = 4,
  edge = 8,
): Spot {
  const maxLeft = view.width - edge - size.width;
  const fitsRight = anchor.left >= edge && anchor.left <= maxLeft;
  const left = Math.max(edge, Math.min(fitsRight ? anchor.left : anchor.right - size.width, maxLeft));

  const below = view.height - anchor.bottom - gap - edge;
  const above = anchor.top - gap - edge;
  const flip = below < size.height && above > below;
  const maxHeight = Math.min(Math.max(120, flip ? above : below), view.height - 2 * edge);
  const height = Math.min(size.height, maxHeight);
  const top = flip ? anchor.top - gap - height : anchor.bottom + gap;
  return { left, top: Math.max(edge, Math.min(top, view.height - edge - height)), maxHeight };
}
