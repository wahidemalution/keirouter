import { test } from "node:test";
import assert from "node:assert/strict";
import { publicCopy } from "./publicLanguage.ts";

test("Indonesian copy uses local number and currency conventions", () => {
  const copy = publicCopy("id");
  assert.equal(copy.t("Mulai", "Get started"), "Mulai");
  assert.equal(copy.count(1000000), "1.000.000");
  assert.equal(copy.rate(0.000372), "$0,000372");
  assert.equal(copy.idr(10000), "Rp10.000");
});

test("English copy keeps USD and IDR amounts but uses English number formatting", () => {
  const copy = publicCopy("en");
  assert.equal(copy.t("Mulai", "Get started"), "Get started");
  assert.equal(copy.count(1000000), "1,000,000");
  assert.equal(copy.rate(0.000372), "$0.000372");
  assert.equal(copy.idr(10000), "IDR 10,000");
});
