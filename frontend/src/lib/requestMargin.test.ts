import { test } from "node:test";
import assert from "node:assert/strict";
import { formatMarkup, requestMargin } from "./requestMargin.ts";

const base = { cost_usd: 0.000098601, upstream_cost_usd: 0.000058, reconcile_status: "reconciled", pricing_status: "priced" as const, cache_hit: false };

test("requestMargin reports markup over the upstream cost", () => {
  const m = requestMargin(base);
  assert.ok(m);
  assert.equal(formatMarkup(m.markupPct), "70%");
  assert.equal(m.profit.toFixed(6), "0.000041");
  assert.equal(m.estimated, false);
});

test("requestMargin flags costs not matched to the provider log", () => {
  assert.equal(requestMargin({ ...base, reconcile_status: "pending" })?.estimated, true);
  assert.equal(requestMargin({ ...base, reconcile_status: "unverified" })?.estimated, true);
  assert.equal(requestMargin({ ...base, reconcile_status: "over_ceiling" })?.estimated, false);
});

test("requestMargin is null when there is no cost to compare", () => {
  assert.equal(requestMargin({ ...base, upstream_cost_usd: 0 }), null);
  assert.equal(requestMargin({ ...base, upstream_cost_usd: undefined }), null);
  assert.equal(requestMargin({ ...base, cache_hit: true }), null);
  assert.equal(requestMargin({ ...base, pricing_status: "missing" }), null);
});

test("formatMarkup handles no markup and a loss", () => {
  assert.equal(formatMarkup(requestMargin({ ...base, cost_usd: 0.000058 })!.markupPct), "0%");
  assert.equal(formatMarkup(requestMargin({ ...base, cost_usd: 0.000029 })!.markupPct), "-50%");
});
