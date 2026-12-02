import { test } from "node:test";
import assert from "node:assert/strict";
import { bestDiscount, modelDiscount } from "./modelDiscount.ts";

test("a market price shows its best case, a fixed price its exact discount", () => {
  assert.equal(modelDiscount({ price_basis: "live", discount_up_to_pct: 90, discount_pct: 40 }), 90);
  assert.equal(modelDiscount({ price_basis: "fixed", discount_up_to_pct: 90, discount_pct: 40 }), 40);
  assert.equal(modelDiscount({ price_basis: "live", discount_up_to_pct: null, discount_pct: 40 }), 0);
  assert.equal(modelDiscount({ price_basis: "fixed", discount_pct: -5 }), 0);
  assert.equal(modelDiscount({}), 0);
});

test("the best discount skips sold-out models", () => {
  assert.equal(
    bestDiscount([
      { sold_out: true, price_basis: "live", discount_up_to_pct: 99 },
      { sold_out: false, price_basis: "live", discount_up_to_pct: 72 },
      { sold_out: false, price_basis: "fixed", discount_pct: 80 },
    ]),
    80,
  );
  assert.equal(bestDiscount([]), 0);
});
