import { test } from "node:test";
import assert from "node:assert/strict";
import { scenePalette } from "./scenePalette.ts";

const COLORS = {
  paper: "#f5f3ec",
  ink: "#1a1915",
  muted: "#5f5c53",
  faint: "#66635a",
  input: "#85816f",
  accent: "#095bb9",
};

test("the scene sits on the page's own paper, with no grid drawn on it", () => {
  const palette = scenePalette(COLORS, false);
  assert.equal(palette.background, "#f5f3ec");
  assert.equal(palette.grid, palette.background);
  assert.equal(palette.dark, false);
  assert.equal(scenePalette(COLORS, true).dark, true);
});

test("figures go from quiet to ink, and only the accent adds a hue", () => {
  const palette = scenePalette(COLORS, false);
  assert.equal(palette.fish.length, 5);
  assert.equal(palette.fish[0], "#85816f");
  assert.equal(palette.fish[4], "#1a1915");
  assert.equal(palette.eye, "#095bb9");
  assert.deepEqual(palette.heat, [9, 91, 185]);
});

test("short hex and stray spaces from CSS are read", () => {
  assert.deepEqual(scenePalette({ ...COLORS, accent: " #08f " }, true).heat, [0, 136, 255]);
});
