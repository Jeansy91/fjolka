import { test } from "node:test";
import assert from "node:assert/strict";
import { CENTER, MAP_HEIGHT, dots, positionAt, radiusAt, ringStep, stopAt } from "./rangeMap.ts";

const WIDTHS = [350, 436, 800];

/** Dots per area for each of the five zones, from the center outward. */
function densities(width: number): number[] {
  const area = [0, 0, 0, 0, 0];
  // The part of the map that dots are placed in, sampled pixel by pixel.
  for (let x = 8.5; x < width - 8; x++) {
    for (let y = 10.5; y < MAP_HEIGHT - 10; y++) {
      if (Math.hypot(x - CENTER.x, y - CENTER.y) >= 24) area[stopAt(x, y, width)]++;
    }
  }
  const count = [0, 0, 0, 0, 0];
  for (const dot of dots(width)) count[stopAt(dot.x, dot.y, width)]++;
  return count.map((n, i) => n / area[i]);
}

test("the same width gives the same dots", () => {
  assert.ok(dots(436).length > 0);
  assert.deepEqual(dots(436), dots(436));
});

test("dots get rarer further out", () => {
  for (const width of WIDTHS) {
    const d = densities(width);
    for (let i = 1; i < d.length; i++) assert.ok(d[i] < d[i - 1], `width ${width}, zone ${i}: ${d.join(", ")}`);
  }
});

test("dots do not touch the ring lines", () => {
  for (const width of WIDTHS) {
    for (const dot of dots(width)) {
      for (let i = 0; i < 4; i++) {
        // The line is 2 px wide, so it ends 1 px either side of the radius.
        assert.ok(Math.abs(dot.d - radiusAt(i, width)) > dot.r + 1);
      }
    }
  }
});

test("taps, drags and the disc agree at the rings", () => {
  for (const width of WIDTHS) {
    for (let stop = 0; stop <= 4; stop++) {
      const radius = radiusAt(stop, width);
      const x = CENTER.x + radius;
      assert.ok(Math.abs(positionAt(x, width) - stop) < 1e-9);
      assert.equal(stopAt(x - 0.01, CENTER.y, width), stop);
      if (stop < 4) assert.equal(stopAt(x + 0.01, CENTER.y, width), stop + 1);
    }
  }
});

test("positions stay between the first and the last stop", () => {
  assert.equal(positionAt(-100, 436), 0);
  assert.equal(positionAt(10_000, 436), 4);
  assert.equal(stopAt(CENTER.x, CENTER.y, 436), 0);
  assert.equal(stopAt(10_000, 0, 436), 4);
});

test("the last stop covers the whole map", () => {
  for (const width of WIDTHS) {
    assert.ok(radiusAt(4, width) >= Math.hypot(width - CENTER.x, MAP_HEIGHT / 2));
    assert.ok(ringStep(width) > 0);
  }
});

test("no width, no dots", () => {
  assert.deepEqual(dots(0), []);
});
