// Choosing a square in a picture by dragging, zooming with the wheel and the
// arrow and +/- keys. The handlers go on the element that shows the square.
import { clampCentre, clampZoom, pixelSquare, squareSide } from "./squareCrop";

export class SquareCrop {
  /** Size of the picture; 0 until `load`. */
  width = $state(0);
  height = $state(0);
  // The visible square: its zoom and its centre in pixels of the picture.
  zoom = $state(1);
  cx = $state(0);
  cy = $state(0);
  side = $derived(squareSide(this.width, this.height, this.zoom));

  #drag: { id: number; x: number; y: number } | null = null;

  load(width: number, height: number) {
    this.width = width;
    this.height = height;
    this.cx = width / 2;
    this.cy = height / 2;
  }

  /** The square in whole pixels. */
  get pixels() {
    return pixelSquare(this.cx, this.cy, this.side, this.width, this.height);
  }

  /** Where the picture lies in the square, in percent of the square. */
  get placement() {
    const { width, height, side, cx, cy } = this;
    return { width: (width / side) * 100, height: (height / side) * 100, left: (0.5 - cx / side) * 100, top: (0.5 - cy / side) * 100 };
  }

  // Keep the square inside the picture, so that it is always covered.
  moveTo(x: number, y: number) {
    if (!this.width) return;
    const c = clampCentre(x, y, this.side, this.width, this.height);
    this.cx = c.x;
    this.cy = c.y;
  }

  setZoom(value: number) {
    this.zoom = clampZoom(value);
    this.moveTo(this.cx, this.cy);
  }

  down = (e: PointerEvent) => {
    if (this.#drag || e.button !== 0) return;
    this.#drag = { id: e.pointerId, x: e.clientX, y: e.clientY };
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
  };

  move = (e: PointerEvent) => {
    if (this.#drag?.id !== e.pointerId) return;
    const scale = this.side / (e.currentTarget as HTMLElement).clientWidth;
    this.moveTo(this.cx - (e.clientX - this.#drag.x) * scale, this.cy - (e.clientY - this.#drag.y) * scale);
    this.#drag = { id: e.pointerId, x: e.clientX, y: e.clientY };
  };

  up = (e: PointerEvent) => {
    if (this.#drag?.id === e.pointerId) this.#drag = null;
  };

  wheel = (e: WheelEvent) => {
    e.preventDefault();
    this.setZoom(this.zoom * Math.exp(-e.deltaY * (e.deltaMode === 1 ? 0.05 : 0.002)));
  };

  key = (e: KeyboardEvent) => {
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    const step = this.side * (e.shiftKey ? 0.1 : 0.02);
    // The picture follows the arrow, like when it is dragged.
    if (e.key === "ArrowLeft") this.moveTo(this.cx + step, this.cy);
    else if (e.key === "ArrowRight") this.moveTo(this.cx - step, this.cy);
    else if (e.key === "ArrowUp") this.moveTo(this.cx, this.cy + step);
    else if (e.key === "ArrowDown") this.moveTo(this.cx, this.cy - step);
    else if (e.key === "+" || e.key === "=") this.setZoom(this.zoom * 1.1);
    else if (e.key === "-") this.setZoom(this.zoom / 1.1);
    else return;
    e.preventDefault();
  };
}
