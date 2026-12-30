import { test } from "node:test";
import assert from "node:assert/strict";
import { ANGLE, DRIFT, wallSize, wallTile } from "./loginWall.ts";

const sizes = [
  [360, 780],
  [768, 1024],
  [1440, 900],
  [2560, 1305],
  [3440, 1440],
  [3840, 2160],
  [1080, 1920],
];

test("the tilted wall covers every corner of the viewport at both ends of the drift", () => {
  const rad = (ANGLE * Math.PI) / 180;
  for (const [vw, vh] of sizes) {
    const { tile, gap, cols, rows } = wallSize(vw, vh);
    const halfWidth = (cols * (tile + gap) - gap) / 2;
    const halfHeight = (rows * (tile + gap) - gap) / 2;
    // Offsets of the wall centre from the viewport centre, in screen axes.
    for (const [dx, dy] of [[0, 0], [DRIFT.x, -DRIFT.y]]) {
      for (const [cx, cy] of [[-1, -1], [1, -1], [-1, 1], [1, 1]]) {
        const px = (cx * vw) / 2 - dx;
        const py = (cy * vh) / 2 - dy;
        // Turn back by the tilt to get wall coordinates.
        const x = px * Math.cos(rad) - py * Math.sin(rad);
        const y = px * Math.sin(rad) + py * Math.cos(rad);
        assert.ok(Math.abs(x) <= halfWidth, `${vw}x${vh}: x ${x} outside ${halfWidth}`);
        assert.ok(Math.abs(y) <= halfHeight, `${vw}x${vh}: y ${y} outside ${halfHeight}`);
      }
    }
  }
});

test("columns and rows are odd, so a tile sits on the centre", () => {
  for (const [vw, vh] of sizes) {
    const { cols, rows } = wallSize(vw, vh);
    assert.equal(cols % 2, 1, `${vw}x${vh}: ${cols} columns`);
    assert.equal(rows % 2, 1, `${vw}x${vh}: ${rows} rows`);
  }
});

test("phones get smaller tiles", () => {
  assert.equal(wallSize(600, 800).tile, 118);
  assert.equal(wallSize(601, 800).tile, 182);
});

test("a tile depends on its coordinates only", () => {
  for (let col = -5; col <= 5; col++) {
    for (let row = -5; row <= 5; row++) assert.deepEqual(wallTile(col, row), wallTile(col, row));
  }
});
