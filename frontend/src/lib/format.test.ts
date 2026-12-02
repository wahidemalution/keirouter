import { test } from "node:test";
import assert from "node:assert/strict";
import { formatCostUSD, formatShareLeft } from "./format.ts";

test("formatShareLeft rounds down and keeps 0% and 100% exact", () => {
  assert.equal(formatShareLeft(20, 20), "100%");
  assert.equal(formatShareLeft(999_999, 1_000_000), "99%");
  assert.equal(formatShareLeft(688, 1000), "68%");
  assert.equal(formatShareLeft(1, 1000), "<1%");
  assert.equal(formatShareLeft(0, 1000), "0%");
  assert.equal(formatShareLeft(30, 20), "100%");
  assert.equal(formatShareLeft(5, 0), "0%");
});

test("formatCostUSD keeps three significant digits for sub-cent costs", () => {
  assert.equal(formatCostUSD(0.0000121), "$0.0000121");
  assert.equal(formatCostUSD(0.0000077), "$0.0000077");
  assert.equal(formatCostUSD(0.0000001), "$0.0000001");
  assert.equal(formatCostUSD(0.00123456), "$0.00123");
});

test("formatCostUSD uses four decimals for cents and two for dollars", () => {
  assert.equal(formatCostUSD(0.0525), "$0.0525");
  assert.equal(formatCostUSD(12.3456), "$12.35");
  assert.equal(formatCostUSD(1234.5), "$1,234.50");
});

test("formatCostUSD handles zero, negatives and garbage", () => {
  assert.equal(formatCostUSD(0), "$0.00");
  assert.equal(formatCostUSD(-0.0000121), "-$0.0000121");
  assert.equal(formatCostUSD(Number.NaN), "$0.00");
});
