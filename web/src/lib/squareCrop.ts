// The maths of choosing a square in a picture: which part is visible at a zoom
// and centre, and what comes out of it. All lengths are pixels of the picture.

export const MAX_ZOOM = 5;
/** The longest side the server gives a stretched cover (at most 50 megapixels). */
export const MAX_STRETCH = 7071;

export const clampZoom = (zoom: number) => Math.min(Math.max(zoom, 1), MAX_ZOOM);

/** Side of the visible square; 1 while there is no picture. */
export const squareSide = (width: number, height: number, zoom: number) => (width && height ? Math.min(width, height) / zoom : 1);

/** The centre closest to x, y at which the square lies inside the picture. */
export function clampCentre(x: number, y: number, side: number, width: number, height: number) {
  const half = side / 2;
  return { x: Math.min(Math.max(x, half), width - half), y: Math.min(Math.max(y, half), height - half) };
}

/** The visible square in whole pixels, inside the picture. */
export function pixelSquare(cx: number, cy: number, side: number, width: number, height: number) {
  const size = Math.max(1, Math.min(Math.round(side), width, height));
  const at = (centre: number, length: number) => Math.min(Math.max(Math.round(centre - size / 2), 0), length - size);
  return { x: at(cx, width), y: at(cy, height), size };
}

/** Side of the stored cover; `size` is the cropped square, `maxSize` the maximum cover size (0 = no limit). */
export function resultSide(mode: "crop" | "stretch", width: number, height: number, size: number, maxSize: number) {
  const side = mode === "crop" ? size : Math.min(Math.max(width, height), MAX_STRETCH);
  return maxSize > 0 ? Math.min(side, maxSize) : side;
}
