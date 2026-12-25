import { test } from "node:test";
import assert from "node:assert/strict";
import { clampCentre, clampZoom, MAX_STRETCH, MAX_ZOOM, pixelSquare, resultSide, squareSide } from "./squareCrop.ts";

test("zoom stays between the whole short edge and the maximum", () => {
  assert.equal(clampZoom(0.2), 1);
  assert.equal(clampZoom(2), 2);
  assert.equal(clampZoom(99), MAX_ZOOM);
  assert.equal(squareSide(700, 600, 1), 600);
  assert.equal(squareSide(700, 600, 2), 300);
  assert.equal(squareSide(0, 0, 1), 1);
});

test("the square stays inside the picture", () => {
  assert.deepEqual(clampCentre(0, 0, 600, 700, 600), { x: 300, y: 300 });
  assert.deepEqual(clampCentre(999, 999, 600, 700, 600), { x: 400, y: 300 });
  assert.deepEqual(clampCentre(350, 200, 300, 700, 600), { x: 350, y: 200 });
});

test("whole pixels never leave the picture", () => {
  assert.deepEqual(pixelSquare(350, 300, 600, 700, 600), { x: 50, y: 0, size: 600 });
  // Rounding up at the right edge must not go past it.
  assert.deepEqual(pixelSquare(700 - 99.75, 99.75, 199.5, 700, 600), { x: 500, y: 0, size: 200 });
  for (let zoom = 1; zoom <= MAX_ZOOM; zoom += 0.13) {
    const side = squareSide(701, 333, zoom);
    const c = clampCentre(9999, -5, side, 701, 333);
    const p = pixelSquare(c.x, c.y, side, 701, 333);
    assert.ok(p.size >= 1 && p.x >= 0 && p.y >= 0 && p.x + p.size <= 701 && p.y + p.size <= 333, JSON.stringify(p));
  }
});

test("the stored size follows the mode and the maximum cover size", () => {
  assert.equal(resultSide("crop", 700, 600, 600, 0), 600);
  assert.equal(resultSide("crop", 700, 600, 400, 500), 400);
  assert.equal(resultSide("crop", 1400, 1200, 1200, 500), 500);
  assert.equal(resultSide("stretch", 700, 600, 600, 0), 700);
  assert.equal(resultSide("stretch", 700, 600, 600, 500), 500);
  assert.equal(resultSide("stretch", 20000, 100, 100, 0), MAX_STRETCH);
});
