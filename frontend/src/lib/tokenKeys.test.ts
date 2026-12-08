import { test } from "node:test";
import assert from "node:assert/strict";
import {
  discountError,
  discountedIDR,
  effectiveKeyLimit,
  formatMicrosUSD,
  keyLabel,
  keyLimitError,
  keyLimitLabel,
  keyNameError,
  keyStatus,
  nextCursors,
  payMethodLabel,
  prevCursors,
  purchaseAttempt,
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

test("every contract error code gets plain words and an action", () => {
  const codes = [
    "insufficient_balance", "token_key_limit", "management_key_limit", "package_not_found", "key_not_found",
    "token_key_disabled", "payg_key_disabled", "terms_not_accepted", "not_on_sale", "idempotency_conflict",
    "idempotency_key_required", "rate_unavailable", "below_gateway_minimum", "acknowledgement_required",
    "balance_changed", "disabled_by_admin", "invalid_pay_method", "key_not_revealable", "payment_unavailable",
    "invalid_name", "invalid_cursor", "invalid_limit", "rate_limited", "json_required", "bad_origin",
    "invalid_idempotency_key", "invalid_json", "unauthorized", "family_not_on_sale", "no_active_package",
    "order_not_applicable", "internal_error",
  ];
  for (const c of codes) {
    const info = tokenErrorInfo(c, "server says");
    assert.notEqual(info.message, "server says", c);
    assert.doesNotMatch(info.message, /—/, `${c}: no em dash`);
  }
  assert.equal(tokenErrorInfo("insufficient_balance").action, "topup");
  assert.equal(tokenErrorInfo("terms_not_accepted").action, "terms");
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

test("a purchase keeps its idempotency key across retries and gets a new one when the request changes", () => {
  let n = 0;
  const gen = () => `k${++n}`;
  const a = purchaseAttempt(null, "pkg1|balance|new|", gen);
  assert.equal(a.key, "k1");
  assert.equal(purchaseAttempt(a, "pkg1|balance|new|", gen).key, "k1");
  const b = purchaseAttempt(a, "pkg2|balance|new|", gen);
  assert.equal(b.key, "k2");
  assert.equal(purchaseAttempt(null, "pkg2|balance|new|", gen).key, "k3");
});
