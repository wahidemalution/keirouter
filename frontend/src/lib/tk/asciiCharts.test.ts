import assert from "node:assert/strict";
import { test } from "node:test";
import { condense, fillDays, niceTick, pie, plot, sliceAt, sparkline } from "./asciiCharts.ts";

test("niceTick keeps the given significant figures", () => {
  assert.equal(niceTick(1369.37, 1400, 3), 1370);
  assert.equal(niceTick(0.12345, 0.2, 2), 0.12);
  assert.equal(niceTick(0, 0, 3), 0);
});

test("plot draws a flat line on its row and fills down to the bottom", () => {
  const [layer] = plot([[5, 5]], 4, 5, 10);
  assert.deepEqual(layer.line, ["    ", "    ", "____", "    ", "    "]);
  assert.deepEqual(layer.fill.map((row) => row.map((c) => c?.char ?? " ").join("")), ["    ", "    ", "    ", "▒▒▒▒", "░░░░"]);
});

test("plot keeps every line inside the grid, whatever the values", () => {
  for (const data of [[0, 100, 0], [0, 0, 0], [50], [200, -5]]) {
    for (const layer of plot([data], 9, 6, 100)) {
      assert.equal(layer.line.length, 6);
      assert.ok(layer.line.every((row) => row.length === 9));
      assert.ok(layer.line.join("").trim() !== "");
    }
  }
});

test("plot never fills one whole cell for two stacked series", () => {
  const layers = plot([[2, 6, 3, 8], [5, 9, 4, 10]], 24, 12, 10);
  for (let y = 0; y < 12; y++) {
    for (let x = 0; x < 24; x++) {
      const cells = layers.map((l) => l.fill[y][x]).filter((c) => c !== null);
      assert.ok(cells.length < 2 || cells.every((c) => c.clip), `cell ${x},${y}`);
    }
  }
});

test("sparkline starts at 0 and copes with no values", () => {
  assert.equal(sparkline([0, 50, 100]), "▁▅█");
  assert.equal(sparkline([0, 0]), "▁▁");
  assert.equal(sparkline([100, 100]), "██");
  assert.equal(sparkline([]), "");
});

test("condense averages into equal stretches", () => {
  assert.deepEqual(condense([1, 3, 5, 7], 2), [2, 6]);
  assert.deepEqual(condense([1, 2], 5), [1, 2]);
  assert.equal(condense(Array(91).fill(4), 16).length, 16);
});

test("pie gives each slice its share of the dots", () => {
  const dots = (rows: string[]) =>
    Array.from(rows.join("")).reduce((n, ch) => n + (ch.charCodeAt(0) - 0x2800).toString(2).replaceAll("0", "").length, 0);
  const { slices, ends } = pie([75, 25], 22, 0.6);
  assert.deepEqual(ends, [0.75, 1]);
  const share = dots(slices[0]) / (dots(slices[0]) + dots(slices[1]));
  assert.ok(Math.abs(share - 0.75) < 0.03, `share ${share}`);
  assert.equal(sliceAt(ends, 0.8), 1);
  assert.equal(sliceAt(ends, 1), 1);
});

test("fillDays adds the days without requests, up to today", () => {
  const now = Date.UTC(2026, 11, 2, 5);
  const out = fillDays([{ date: "2026-11-30", requests: 4 }], 3, now, (date) => ({ date, requests: 0 }));
  assert.deepEqual(out, [
    { date: "2026-11-29", requests: 0 },
    { date: "2026-11-30", requests: 4 },
    { date: "2026-12-01", requests: 0 },
    { date: "2026-12-02", requests: 0 },
  ]);
});
