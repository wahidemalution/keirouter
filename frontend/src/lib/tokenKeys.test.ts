import { test } from "node:test";
import assert from "node:assert/strict";
import {
  discountError,
  discountedIDR,
  effectiveKeyLimit,
  formatMicrosUSD,
  idrToMicrosUp,
  keyLabel,
  keyLimitError,
  keyLimitLabel,
  keyNameError,
  keyStatus,
  nextCursors,
  payMethodLabel,
  prevCursors,
  UNKNOWN_PURCHASE_OUTCOME,
  afterPurchase,
  charCount,
  purchaseAttempt,
  provesNotBought,
  purchaseResultOf,
  purchaseSig,
  quoteIsComplete,
  readPage,
  reasonError,
  sortFamilies,
  sourceLabel,
  tokenErrorInfo,
} from "./tokenKeys.ts";

const fam = (name: string, active: boolean) => ({ id: name, name, tokens_left: 1, tokens_total: 2, expires_at: "", active });

test("a discounted price rounds up to the rupiah, like the server", () => {
  assert.equal(discountedIDR(15000, 90), 1500);
  assert.equal(discountedIDR(259000, 10), 233100);
  assert.equal(discountedIDR(99, 10), 90);
  assert.equal(discountedIDR(150000, 0), 150000);
  assert.equal(discountedIDR(150000, 95), 15000, "clamped to 90%");
  assert.equal(discountedIDR(0, 10), 0);
});

test("a key's label falls back from name to display", () => {
  assert.equal(keyLabel({ name: " shop A ", display: "sk-…abcd" }), "shop A");
  assert.equal(keyLabel({ name: "", display: "sk-…abcd" }), "sk-…abcd");
  assert.equal(keyLabel({ name: "", display: "" }), "Unnamed key");
});

test("disabled wins over expiry, and a key without balance is empty", () => {
  assert.equal(keyStatus({ name: "", display: "", disabled: true, active: true, families: [fam("GPT", true)] }), "disabled");
  assert.equal(keyStatus({ name: "", display: "", disabled: false, active: false, families: [fam("GPT", false)] }), "expired");
  assert.equal(keyStatus({ name: "", display: "", disabled: false, active: true, families: [fam("GPT", true)] }), "active");
  assert.equal(keyStatus({ name: "", display: "", disabled: false, active: false, families: null }), "empty");
  assert.equal(keyStatus({ name: "", display: "", disabled: true, admin_disabled: true, active: true, families: [fam("GPT", true)] }), "admin_disabled");
});

test("running families sort first, then by name", () => {
  const out = sortFamilies([fam("Claude", false), fam("GPT", true), fam("Gemini", true)]).map((f) => f.name);
  assert.deepEqual(out, ["Gemini", "GPT", "Claude"]);
  assert.deepEqual(sortFamilies(null), []);
});

test("key names are trimmed and capped at 80 characters", () => {
  assert.equal(keyNameError("", false), null);
  assert.equal(keyNameError("  ", true), "Enter a name.");
  assert.equal(keyNameError("a".repeat(80), true), null);
  assert.match(keyNameError("a".repeat(81), true) ?? "", /80/);
});

test("IDR converts to USD micros the way the server quotes it", () => {
  // Rp 16.300 per USD: Rp 100.000 is 6.134969 USD, rounded up.
  assert.equal(idrToMicrosUp(100_000, 16_300_000_000), 6_134_970);
  assert.equal(idrToMicrosUp(16_300, 16_300_000_000), 1_000_000, "exact amounts do not round");
  assert.equal(idrToMicrosUp(0, 16_300_000_000), null);
  assert.equal(idrToMicrosUp(100_000, 0), null, "no rate, no figure");
  assert.equal(idrToMicrosUp(100_000, Number.NaN), null);
});

test("micros format as dollars with cents", () => {
  assert.equal(formatMicrosUSD(16_160_000), "$16.16");
  assert.equal(formatMicrosUSD(0), "$0.00");
  assert.equal(formatMicrosUSD(Number.NaN), "$0.00");
});

test("source and payment labels", () => {
  assert.equal(sourceLabel("api"), "API");
  assert.equal(sourceLabel("portal"), "Portal");
  assert.equal(payMethodLabel("balance"), "Balance");
  assert.equal(payMethodLabel("gateway"), "Payment gateway");
  assert.equal(payMethodLabel(""), "-");
});

test("a cursor page reads its array and next cursor", () => {
  assert.deepEqual(readPage({ keys: [1, 2], next_cursor: "abc" }, "keys"), { items: [1, 2], next: "abc" });
  assert.deepEqual(readPage({ keys: null }, "keys"), { items: [], next: "" });
  assert.deepEqual(readPage([3], "keys"), { items: [3], next: "" });
  assert.deepEqual(readPage(undefined, "orders"), { items: [], next: "" });
});

test("cursor stack: next pushes, previous pops, never below page 1", () => {
  let c = [""];
  c = nextCursors(c, "p2");
  assert.deepEqual(c, ["", "p2"]);
  assert.deepEqual(nextCursors(c, ""), c, "no next cursor: stay");
  c = prevCursors(c);
  assert.deepEqual(c, [""]);
  assert.deepEqual(prevCursors(c), [""]);
});

test("each error code maps to its own message and action", () => {
  const cases: [string, RegExp, string][] = [
    ["insufficient_balance", /^Your balance is too low for this package\./, "topup"],
    ["token_key_limit", /^You already hold the most token keys/, "keys"],
    ["management_key_limit", /^You already have 2 management keys/, "none"],
    ["package_not_found", /^That package is no longer for sale\./, "buy"],
    ["key_not_found", /^That key no longer exists\./, "keys"],
    ["token_key_disabled", /^That token key is disabled, so it cannot be topped up\./, "keys"],
    ["payg_key_disabled", /^Your AI PAYG key is disabled/, "none"],
    ["terms_not_accepted", /^The token package terms were updated\./, "terms"],
    ["not_on_sale", /^Token packages are not on sale right now\./, "none"],
    ["idempotency_conflict", /^This purchase clashed with an earlier attempt/, "retry"],
    ["idempotency_key_required", /^The purchase request was incomplete\./, "retry"],
    ["invalid_idempotency_key", /^The purchase request was incomplete\./, "retry"],
    ["rate_unavailable", /^The exchange rate is not available right now/, "retry"],
    ["below_gateway_minimum", /^This price is below the payment gateway minimum/, "none"],
    ["acknowledgement_required", /^Tick the box to confirm/, "none"],
    ["family_not_on_sale", /^That family is not on sale any more\./, "buy"],
    ["no_active_package", /^Extra days need an active balance/, "buy"],
    ["price_changed", /^The price changed since it was shown\./, "none"],
    ["balance_changed", /^Your balance changed while this purchase was running, so nothing was charged\./, "retry"],
    ["balance_not_eligible", /^Your plan limits tokens, so its balance cannot buy token packages\./, "none"],
    ["disabled_by_admin", /^An admin disabled this key\. Only the admin can enable it again\.$/, "none"],
    ["invalid_pay_method", /^Choose to pay from your balance or through the payment gateway\.$/, "none"],
    ["key_not_revealable", /^This key cannot be shown again\. Rotate it/, "none"],
    ["payment_unavailable", /^The payment gateway is not responding right now\./, "retry"],
    ["invalid_name", /^Use a name of 1 to 80 characters/, "none"],
    ["invalid_cursor", /^This page of the list is no longer valid\./, "retry"],
    ["invalid_limit", /^The page size must be a whole number from 1 to 100\.$/, "none"],
    ["rate_limited", /^Too many requests\. Wait a minute/, "retry"],
    ["json_required", /^The request was not sent in the expected format\./, "retry"],
    ["invalid_json", /^The request was not sent in the expected format\./, "retry"],
    ["bad_origin", /^This request did not come from the portal page/, "retry"],
    ["unauthorized", /^Your session has ended\. Sign in again\.$/, "none"],
    ["order_not_applicable", /^This package can no longer be applied to that key\. Nothing was charged\./, "buy"],
    ["internal_error", /^Something went wrong on the server\./, "retry"],
  ];
  for (const [code, message, action] of cases) {
    const info = tokenErrorInfo(code, "server says");
    assert.match(info.message, message, code);
    assert.equal(info.action, action, code);
    assert.doesNotMatch(info.message, /\u2014/, `${code}: no em dash`);
  }
  assert.match(tokenErrorInfo("token_key_limit", "token key limit reached (100)").message, /\(100\)/);
  assert.match(tokenErrorInfo("token_key_limit").message, /contact the admin/);
  assert.match(tokenErrorInfo("below_gateway_minimum", "", "Rp 10.000").message, /Rp 10\.000/);
  assert.equal(tokenErrorInfo("weird", "server says").message, "server says");
  assert.equal(tokenErrorInfo(undefined, "").message, "Something went wrong. Try again.");
});

test("admin discount is a whole percent from 0 to 90", () => {
  assert.equal(discountError("0"), null);
  assert.equal(discountError("90"), null);
  assert.match(discountError("91") ?? "", /90/);
  assert.notEqual(discountError("-1"), null);
  assert.notEqual(discountError("5.5"), null);
  assert.notEqual(discountError(""), null);
});

test("admin key limit: 0 is the default, else up to 10000", () => {
  assert.equal(keyLimitError("0"), null);
  assert.equal(keyLimitError("10000"), null);
  assert.notEqual(keyLimitError("10001"), null);
  assert.notEqual(keyLimitError("abc"), null);
  assert.equal(effectiveKeyLimit(0), 100);
  assert.equal(effectiveKeyLimit(3), 3);
  assert.equal(keyLimitLabel(12, 0), "12 / 100 keys (default)");
  assert.equal(keyLimitLabel(4, 3), "4 / 3 keys");
});

test("a reason is required and capped at 500 characters", () => {
  assert.notEqual(reasonError("  "), null);
  assert.equal(reasonError("abuse report"), null);
  assert.notEqual(reasonError("x".repeat(501)), null);
});

test("the purchase signature is package, pay method, target key and new name", () => {
  const base = { packageId: "p1", payMethod: "balance" as const };
  const sig = purchaseSig(base);
  assert.equal(purchaseSig({ ...base, newName: "" }), sig);
  assert.notEqual(purchaseSig({ ...base, packageId: "p2" }), sig);
  assert.notEqual(purchaseSig({ ...base, coupon: "HEMAT20" }), sig);
  assert.notEqual(purchaseSig({ ...base, payMethod: "gateway" }), sig);
  assert.notEqual(purchaseSig({ ...base, keyId: "k1" }), sig);
  assert.notEqual(purchaseSig({ ...base, newName: "a" }), sig);
  assert.equal(purchaseSig({ ...base, newName: " a " }), purchaseSig({ ...base, newName: "a" }));
  // A name does not count for a top-up.
  assert.equal(purchaseSig({ ...base, keyId: "k1", newName: "x" }), purchaseSig({ ...base, keyId: "k1" }));
});

test("a retry of the same choice keeps its idempotency key; a changed choice gets a new one", () => {
  let n = 0;
  const gen = () => `k${++n}`;
  const s1 = purchaseSig({ packageId: "p1", payMethod: "balance" });
  const a = purchaseAttempt(null, s1, gen);
  assert.equal(a.key, "k1");
  assert.equal(purchaseAttempt(a, s1, gen).key, "k1");
  assert.equal(purchaseAttempt(a, purchaseSig({ packageId: "p2", payMethod: "balance" }), gen).key, "k2");
});

test("purchase results: network failures and unproven 5xx are unknown", () => {
  assert.deepEqual(purchaseResultOf(undefined, undefined), { kind: "unknown" });
  assert.deepEqual(purchaseResultOf(500, "internal_error"), { kind: "unknown" });
  assert.deepEqual(purchaseResultOf(502, undefined), { kind: "unknown" });
  assert.deepEqual(purchaseResultOf(504, undefined), { kind: "unknown" });
  assert.deepEqual(purchaseResultOf(503, "not_on_sale"), { kind: "refused", code: "not_on_sale" });
  assert.deepEqual(purchaseResultOf(503, "rate_unavailable"), { kind: "refused", code: "rate_unavailable" });
  assert.deepEqual(purchaseResultOf(502, "payment_unavailable"), { kind: "refused", code: "payment_unavailable" });
  assert.deepEqual(purchaseResultOf(409, "price_changed"), { kind: "refused", code: "price_changed" });
  assert.equal(UNKNOWN_PURCHASE_OUTCOME.action, "orders");
  assert.match(UNKNOWN_PURCHASE_OUTCOME.message, /could not confirm this purchase/);
});

test("the attempt is dropped only on success and idempotency_conflict", () => {
  const a = { sig: "s", key: "k" };
  assert.equal(afterPurchase(a, { kind: "success" }), null);
  assert.equal(afterPurchase(a, { kind: "refused", code: "idempotency_conflict" }), null);
  for (const code of ["balance_changed", "price_changed", "insufficient_balance", "terms_not_accepted"]) {
    assert.equal(afterPurchase(a, { kind: "refused", code }), a, code);
  }
  assert.equal(afterPurchase(a, { kind: "unknown" }), a);
  assert.equal(afterPurchase(null, { kind: "unknown" }), null);
});

test("names count characters, not UTF-16 units", () => {
  const emoji = "\u{1F600}".repeat(80);
  assert.equal(charCount(emoji), 80);
  assert.equal(keyNameError(emoji, true), null);
  assert.match(keyNameError(emoji + "a", true) ?? "", /at most 80/);
});

test("quoteIsComplete: a gateway price_changed quote built without a rate is not cached", () => {
  const q = { package_id: "p", normal_idr: 59000, pay_idr: 59000, discount_pct: 0, pay_micros: 0, rate_micros: 0, balance_micros: 0, balance_after_micros: 0, gateway_allowed: true };
  assert.equal(quoteIsComplete(q), false);
  assert.equal(quoteIsComplete({ ...q, pay_micros: 3_687_500, rate_micros: 16_000_000_000, balance_micros: 5_000_000 }), true);
  // A real quote may hold an empty balance; the rate is what tells.
  assert.equal(quoteIsComplete({ ...q, pay_micros: 3_687_500, rate_micros: 16_000_000_000 }), true);
});

test("token action errors can be displayed in Indonesian without changing their action codes", () => {
  const english = tokenErrorInfo("insufficient_balance");
  const indonesian = tokenErrorInfo("insufficient_balance", "", undefined, "id");
  assert.equal(indonesian.action, english.action);
  assert.match(indonesian.message, /Saldo tidak mencukupi/);
  assert.equal(tokenErrorInfo("unknown_code", "Upstream error", undefined, "id").message, "Upstream error");
});

test("only refusals sent after the replay lookup prove that nothing was bought", () => {
  for (const code of ["coupon_already_used", "coupon_pending", "price_changed", "insufficient_balance"]) assert.equal(provesNotBought(code), true, code);
  for (const code of [undefined, "rate_limited", "internal_error", "turnstile_failed"]) assert.equal(provesNotBought(code), false, code);
});
