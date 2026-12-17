import { test } from "node:test";
import assert from "node:assert/strict";
import { bestDiscount, minDiscountBaseline, minDiscountDirty, minDiscountExempt, modelDiscount } from "./modelDiscount.ts";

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

test("a model's minimum discount editor starts from its own setting, else what it runs at", () => {
  assert.equal(minDiscountBaseline({ override_pct: 40, effective_pct: 40 }), 40);
  assert.equal(minDiscountBaseline({ override_pct: null, effective_pct: 30 }), 30);
  // An estimate-only model exempt from the key default runs at 0.
  assert.equal(minDiscountBaseline({ override_pct: null, effective_pct: 0 }), 0);
});

test("the minimum discount editor is dirty only when the value moves off its starting point", () => {
  const exempt = { override_pct: null, effective_pct: 0 };
  assert.equal(minDiscountDirty(exempt, 0), false, "an exempt row loads clean even when the key default is 30");
  assert.equal(minDiscountDirty(exempt, 30), true);
  assert.equal(minDiscountDirty(exempt, null), false, "an invalid value never arms save");
  assert.equal(minDiscountDirty({ override_pct: 40, effective_pct: 40 }, 40), false);
  assert.equal(minDiscountDirty({ override_pct: 40, effective_pct: 40 }, 30), true);
  assert.equal(minDiscountDirty({ override_pct: null, effective_pct: 30 }, 30), false);
});

test("a model is exempt from the key default when it runs at 0 under a default above 0 with no own setting", () => {
  assert.equal(minDiscountExempt({ override_pct: null, effective_pct: 0 }, 30), true);
  assert.equal(minDiscountExempt({ override_pct: null, effective_pct: 0 }, 0), false, "a default of 0 exempts nothing");
  assert.equal(minDiscountExempt({ override_pct: null, effective_pct: 30 }, 30), false);
  assert.equal(minDiscountExempt({ override_pct: 0, effective_pct: 0 }, 30), false, "an own 0 is a choice, not an exemption");
});
