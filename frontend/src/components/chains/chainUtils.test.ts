import { test } from "node:test";
import assert from "node:assert/strict";
import { autoMarketSlug, imageSellPrice, formatImagePrice, checkImageCost, imageMarkupProblem, imageStepProblem, imageFamily, showsImagePrice, deriveCacheRates, resolveSurplusProvider, discountStepPreview, estimateFromOfficial, percentOfOfficial, stepOfficialPrice, reconcileDraftEstimate, EMPTY_FALLBACK_PRICE, fallbackPriceDraft, fallbackPricePayload, fallbackPricePreview, makeDraftStep, staticStepPreview, stepKey, stepPayload, surplusProviderOf, toDraftSteps, cnyDraftToUSD } from "./chainUtils.ts";

test("deriveCacheRates derives write 1.25x and read 0.1x from input", () => {
  assert.deepEqual(deriveCacheRates(2, { cacheWritePerM: 0, cacheReadPerM: 0 }), {
    cacheWritePerM: 2.5,
    cacheReadPerM: 0.2,
  });
});

test("deriveCacheRates preserves a manual override that differs from the old derivation", () => {
  assert.deepEqual(
    deriveCacheRates(4, { cacheWritePerM: 9, cacheReadPerM: 0.2, prevInput: 2 }),
    { cacheWritePerM: 9, cacheReadPerM: 0.4 },
  );
});

test("deriveCacheRates re-derives a field that still equals the old formula", () => {
  assert.deepEqual(
    deriveCacheRates(4, { cacheWritePerM: 2.5, cacheReadPerM: 0.2, prevInput: 2 }),
    { cacheWritePerM: 5, cacheReadPerM: 0.4 },
  );
});

test("makeDraftStep drops any pricing carried on the step payload", () => {
  const step = makeDraftStep({
    provider: "openai",
    model: "gpt-4o",
    input_per_m: 9,
    output_per_m: 9,
    cache_write_per_m: 9,
    cache_read_per_m: 9,
  } as unknown as Parameters<typeof makeDraftStep>[0]);
  assert.equal(step.inputPerM, 0);
  assert.equal(step.outputPerM, 0);
  assert.equal(step.cacheWritePerM, 0);
  assert.equal(step.cacheReadPerM, 0);
});

test("toDraftSteps maps steps without reading step pricing", () => {
  const steps = toDraftSteps({
    id: "c1",
    name: "priced",
    strategy: "priority",
    input_per_m: 2.5,
    output_per_m: 10,
    cache_write_per_m: 3.125,
    cache_read_per_m: 0.25,
    steps: [{ provider: "openai", model: "gpt-4o", position: 0, input_per_m: 9, output_per_m: 9, cache_write_per_m: 9, cache_read_per_m: 9 }],
  } as unknown as Parameters<typeof toDraftSteps>[0]);
  assert.equal(steps.length, 1);
  assert.equal(steps[0].provider, "openai");
  assert.equal(steps[0].inputPerM, 0);
  assert.equal(steps[0].outputPerM, 0);
  assert.equal(steps[0].cacheWritePerM, 0);
  assert.equal(steps[0].cacheReadPerM, 0);
});

const close = (a: number, b: number) => assert.ok(Math.abs(a - b) < 1e-9, `${a} != ${b}`);

const staticDraft = (over: Record<string, string> = {}) => ({
  ...makeDraftStep({ provider: "openai", model: "gpt-4o" }),
  priceSource: "static" as const,
  staticInputPerM: "0.5",
  staticOutputPerM: "2",
  ...over,
});

test("staticStepPreview inherits the chain markup when the step markup is empty", () => {
  const p = staticStepPreview(staticDraft(), 30);
  assert.equal(p.ok, true);
  if (!p.ok) return;
  assert.equal(p.markup, 30);
  close(p.inputPerM, 0.65);
  close(p.outputPerM, 2.6);
  close(p.cacheReadPerM, 0.065);
  close(p.cacheWritePerM, 0.8125);
});

test("staticStepPreview uses the step markup and cache override", () => {
  const p = staticStepPreview(staticDraft({ stepMarkup: "10", staticCacheReadPerM: "0.2" }), 30);
  assert.equal(p.ok, true);
  if (!p.ok) return;
  assert.equal(p.markup, 10);
  close(p.inputPerM, 0.55);
  close(p.cacheReadPerM, 0.22);
  close(p.cacheWritePerM, 0.6875);
});

test("staticStepPreview reports a missing output price", () => {
  const p = staticStepPreview(staticDraft({ staticOutputPerM: "" }), 30);
  assert.deepEqual(p, { ok: false, error: "Enter an input and output price above 0." });
});

test("staticStepPreview rejects negative prices and out-of-range markup", () => {
  assert.deepEqual(staticStepPreview(staticDraft({ staticCacheReadPerM: "-1" }), 0), { ok: false, error: "Prices must be 0 or more." });
  assert.deepEqual(staticStepPreview(staticDraft({ stepMarkup: "2000" }), 0), { ok: false, error: "Markup must be between 0 and 1000." });
});

test("stepPayload for a market step drops leftover static fields", () => {
  const draft = { ...staticDraft(), priceSource: "market" as const, marketSlug: "surplus-trusted:x" };
  const out = stepPayload(draft);
  assert.equal(out.market_slug, "surplus-trusted:x");
  assert.equal("static_input_per_m" in out, false);
  assert.equal("markup_percent" in out, false);
});

test("stepPayload for a static step clears a leftover slug", () => {
  const out = stepPayload({ ...staticDraft({ stepMarkup: "10" }), marketSlug: "y" });
  assert.deepEqual(out, {
    provider: "openai", model: "gpt-4o", display_name: "", account_id: "", market_slug: "",
    static_input_per_m: 0.5, static_output_per_m: 2,
    static_cache_read_per_m: null, static_cache_write_per_m: null, markup_percent: 10,
  });
});

test("makeDraftStep reads a static step from the API", () => {
  const d = makeDraftStep({ provider: "openai", model: "gpt-4o", static_input_per_m: 0.5, static_output_per_m: 2, markup_percent: null, static_cache_write_per_m: 1.5 });
  assert.equal(d.priceSource, "static");
  assert.equal(d.staticInputPerM, "0.5");
  assert.equal(d.staticCacheWritePerM, "1.5");
  assert.equal(d.staticCacheReadPerM, "");
  assert.equal(d.stepMarkup, "");
  assert.equal(makeDraftStep({ provider: "a", model: "b", market_slug: "s" }).priceSource, "market");
});

// The dispatcher identifies an attempt by provider, model and market slug, so
// a static step on the same provider/model as a slugless step (or another
// static step) would never be tried: the editor must flag it as a duplicate.
test("stepKey treats a static step like a slugless step on the same model", () => {
  const slug = makeDraftStep({ provider: "openai", model: "gpt-4o", market_slug: "surplus-trusted:gpt-4o" });
  const plain = makeDraftStep({ provider: "openai", model: "gpt-4o" });
  const stat = staticDraft();
  assert.notEqual(stepKey(slug), stepKey(stat));
  assert.equal(stepKey(plain), stepKey(stat));
  assert.equal(stepKey(stat), stepKey(staticDraft({ staticOutputPerM: "3" })));
});

test("stepKey ignores a slug left over on a static step", () => {
  assert.equal(stepKey({ ...staticDraft(), marketSlug: "surplus-trusted:gpt-4o" }), stepKey(makeDraftStep({ provider: "openai", model: "gpt-4o" })));
});

test("staticStepPreview rejects a zero cache override", () => {
  assert.deepEqual(staticStepPreview(staticDraft({ staticCacheReadPerM: "0" }), 0), { ok: false, error: "Cache prices must be above 0, or leave them empty." });
  assert.deepEqual(staticStepPreview(staticDraft({ staticCacheWritePerM: "0" }), 0), { ok: false, error: "Cache prices must be above 0, or leave them empty." });
});

test("autoMarketSlug pins Surplus providers by alias", () => {
  const surplus = "https://api.surplusintelligence.ai/min30/v1";
  assert.equal(surplusProviderOf({ alias: "surplus-dashscope-cn", base_url: surplus }), "dashscope-cn");
  assert.equal(surplusProviderOf({ alias: "surplus", base_url: surplus }), "");
  assert.equal(surplusProviderOf({ alias: "surplus-x", base_url: "https://example.com/v1" }), "");
  assert.equal(autoMarketSlug({ alias: "surplus-openrouter", base_url: surplus }, "kimi-k3"), "surplus-trusted@openrouter:kimi-k3");
  assert.equal(autoMarketSlug({ alias: "surplus-openrouter", base_url: surplus }, ""), "");
  assert.equal(autoMarketSlug(undefined, "kimi-k3"), "");
});

test("resolveSurplusProvider maps aliases to the id and name Surplus uses", () => {
  const surplus = "https://api.surplusintelligence.ai/min30/v1";
  const labels = {
    bedrock: "Amazon Bedrock",
    "dashscope-cn": "Alibaba DashScope - China",
    concentrate: "Concentrate.ai",
    zai: "Z.ai",
    "0g": "0G Compute Router",
    openrouter: "OpenRouter",
    orcarouter: "OrcaRouter",
  };
  const p = (alias: string, display_name = "") => ({ alias, base_url: surplus, display_name });
  assert.deepEqual(resolveSurplusProvider(p("surplus-amazon-bedrock"), labels), { id: "bedrock", name: "Amazon Bedrock" });
  assert.deepEqual(resolveSurplusProvider(p("surplus-aws", "Surplus Amazon Bedrock"), labels), { id: "bedrock", name: "Amazon Bedrock" });
  assert.deepEqual(resolveSurplusProvider(p("surplus-dashscope-cn"), labels), { id: "dashscope-cn", name: "Alibaba DashScope - China" });
  assert.deepEqual(resolveSurplusProvider(p("surplus-concentrate-ai"), labels), { id: "concentrate", name: "Concentrate.ai" });
  assert.deepEqual(resolveSurplusProvider(p("surplus-zai", "Surplus Z.ai"), labels), { id: "zai", name: "Z.ai" });
  // "router" is in both OpenRouter and OrcaRouter: no single match, keep the alias.
  assert.deepEqual(resolveSurplusProvider(p("surplus-router"), labels), { id: "router", name: "" });
  assert.deepEqual(resolveSurplusProvider(p("surplus-unknown"), labels), { id: "unknown", name: "" });
  assert.deepEqual(resolveSurplusProvider(p("surplus-amazon-bedrock")), { id: "amazon-bedrock", name: "" });
  assert.equal(autoMarketSlug(p("surplus-amazon-bedrock"), "claude-sonnet-5", labels), "surplus-trusted@bedrock:claude-sonnet-5");
});

test("stepPayload sends the trimmed portal provider name", () => {
  const out = stepPayload({ ...makeDraftStep({ provider: "openai", model: "gpt-4o", display_name: "Fast Lane" }), displayName: "  Fast Lane  " });
  assert.equal(out.display_name, "Fast Lane");
  assert.equal(makeDraftStep({ provider: "a", model: "b", display_name: "X" }).displayName, "X");
});

test("fallbackPricePreview bills the manual price plus only the fallback markup", () => {
  const got = fallbackPricePreview({ ...EMPTY_FALLBACK_PRICE, inputPerM: "2.5", outputPerM: "10", markup: "20" }, { input_per_m: 9, output_per_m: 9 });
  assert.ok(got.ok && got.source === "manual");
  assert.equal(got.inputPerM, 3);
  assert.equal(got.outputPerM, 12);
  assert.equal(got.cacheReadPerM, 3, "empty cache read bills the full input price");
});

test("fallbackPricePreview uses models.dev with no markup when the price is empty", () => {
  const got = fallbackPricePreview(EMPTY_FALLBACK_PRICE, { input_per_m: 2.5, output_per_m: 10 });
  assert.ok(got.ok && got.source === "models.dev");
  assert.equal(got.markup, 0);
  assert.equal(got.inputPerM, 2.5);
  assert.deepEqual(fallbackPricePreview(EMPTY_FALLBACK_PRICE, null), { ok: true, source: "none" });
});

test("fallbackPricePreview refuses half a price, a zero cache rate and a bad markup", () => {
  assert.equal(fallbackPricePreview({ ...EMPTY_FALLBACK_PRICE, inputPerM: "1" }, null).ok, false);
  assert.equal(fallbackPricePreview({ ...EMPTY_FALLBACK_PRICE, inputPerM: "1", outputPerM: "2", cacheReadPerM: "0" }, null).ok, false);
  assert.equal(fallbackPricePreview({ ...EMPTY_FALLBACK_PRICE, markup: "1001" }, null).ok, false);
});

test("fallbackPricePayload sends null for empty optional fields and round-trips", () => {
  const payload = fallbackPricePayload({ ...EMPTY_FALLBACK_PRICE, inputPerM: "2.5", outputPerM: "10" });
  assert.deepEqual(payload, { input_per_m: 2.5, output_per_m: 10, cache_read_per_m: null, cache_write_per_m: null, markup_percent: null });
  assert.deepEqual(fallbackPriceDraft({ ...payload, markup_percent: 0, auto: null }), { ...EMPTY_FALLBACK_PRICE, inputPerM: "2.5", outputPerM: "10", markup: "0" });
});

const discountDraft = (over: Record<string, string> = {}) => ({
  ...makeDraftStep({ provider: "openai", model: "deepseek-v4-flash" }),
  priceSource: "discount" as const,
  staticInputPerM: "0.28",
  staticOutputPerM: "0.42",
  staticCacheReadPerM: "0.028",
  staticCacheWritePerM: "0.35",
  discountPercent: "90",
  ...over,
});

test("discountStepPreview bills list × (100 − discount)/100 and costs list × multiplier", () => {
  const p = discountStepPreview(discountDraft({ costMultiplier: "0.01" }));
  assert.equal(p.ok, true);
  if (!p.ok) return;
  close(p.customer.inputPerM, 0.028);
  close(p.customer.outputPerM, 0.042);
  close(p.customer.cacheReadPerM, 0.0028);
  close(p.customer.cacheWritePerM, 0.035);
  close(p.cost.inputPerM, 0.0028);
  close(p.cost.outputPerM, 0.0042);
  close(p.cost.cacheReadPerM, 0.00028);
  close(p.cost.cacheWritePerM, 0.0035);
  assert.equal(p.loss, false);
});

test("discountStepPreview keeps the factor exact", () => {
  for (const [d, f] of [["0", 1], ["90", 0.1], ["99", 0.01], ["99.5", 0.005], ["33.3", 0.667]] as const) {
    const p = discountStepPreview(discountDraft({ staticInputPerM: "1", staticOutputPerM: "1", discountPercent: d }));
    assert.equal(p.ok, true);
    if (p.ok) assert.ok(Math.abs(p.customer.inputPerM - f) < 1e-15, `${d}: ${p.customer.inputPerM}`);
  }
});

test("discountStepPreview: empty cost multiplier means cost = customer price; above it flags a loss", () => {
  const even = discountStepPreview(discountDraft());
  assert.equal(even.ok && even.cost.inputPerM === even.customer.inputPerM, true);
  const loss = discountStepPreview(discountDraft({ costMultiplier: "0.2" }));
  assert.equal(loss.ok && loss.loss, true);
});

test("discountStepPreview derives empty cache prices from the list input", () => {
  const p = discountStepPreview(discountDraft({ staticInputPerM: "2", staticCacheReadPerM: "", staticCacheWritePerM: "" }));
  assert.equal(p.ok, true);
  if (!p.ok) return;
  close(p.customer.cacheReadPerM, 0.02);
  close(p.customer.cacheWritePerM, 0.25);
});

test("discountStepPreview rejects a missing or out-of-range discount and multiplier", () => {
  assert.deepEqual(discountStepPreview(discountDraft({ discountPercent: "" })), { ok: false, error: "Enter a discount from 0 to below 100." });
  assert.deepEqual(discountStepPreview(discountDraft({ discountPercent: "100" })), { ok: false, error: "Enter a discount from 0 to below 100." });
  assert.deepEqual(discountStepPreview(discountDraft({ costMultiplier: "0" })), { ok: false, error: "Cost multiplier must be above 0 and at most 100." });
  assert.deepEqual(discountStepPreview(discountDraft({ staticOutputPerM: "" })), { ok: false, error: "Enter an input and output price above 0." });
});

test("stepPayload for a discount step sends list prices, discount and multiplier, never markup", () => {
  const out = stepPayload({ ...discountDraft({ costMultiplier: "0.01", stepMarkup: "25" }), marketSlug: "leftover" });
  assert.deepEqual(out, {
    provider: "openai", model: "deepseek-v4-flash", display_name: "", account_id: "", market_slug: "",
    static_input_per_m: 0.28, static_output_per_m: 0.42,
    static_cache_read_per_m: 0.028, static_cache_write_per_m: 0.35, markup_percent: null,
    discount_percent: 90, cost_multiplier: 0.01,
  });
});

test("makeDraftStep reads a discount step from the API", () => {
  const d = makeDraftStep({ provider: "openai", model: "m", static_input_per_m: 1, static_output_per_m: 2, discount_percent: 90, cost_multiplier: null });
  assert.equal(d.priceSource, "discount");
  assert.equal(d.discountPercent, "90");
  assert.equal(d.costMultiplier, "");
  assert.equal(stepKey(d), stepKey(staticDraft({})).replace("gpt-4o", "m"));
});

test("imageSellPrice applies the step markup, else the chain markup", () => {
  assert.equal(imageSellPrice(0.0042, 100, 0), 0.0084);
  assert.equal(imageSellPrice(0.0042, null, 50), 0.0063);
  assert.equal(imageSellPrice(0.0042, 0, 50), 0.0042);
});

test("formatImagePrice shows the exact billed micro-dollar with a decimal comma", () => {
  assert.equal(formatImagePrice(0.0084), "$0,0084");
  assert.equal(formatImagePrice(0.008432), "$0,008432");
  assert.equal(formatImagePrice(0.04), "$0,04");
  assert.equal(formatImagePrice(1.5), "$1,50");
  // Never rounded down: the gateway bills 12,345 micro-dollars here.
  assert.equal(formatImagePrice(0.012345), "$0,012345");
  assert.equal(formatImagePrice(0.123456), "$0,123456");
  // A fraction of a micro-dollar is billed as the next one up.
  assert.equal(formatImagePrice(0.0123451), "$0,012346");
  assert.equal(formatImagePrice(0.0000015), "$0,000002");
  // Float noise (0.0042 × 1.5) is not a fraction.
  assert.equal(formatImagePrice(0.0042 * 1.5), "$0,0063");
});

test("checkImageCost rejects a 2K cost without a base cost", () => {
  assert.equal(checkImageCost({ imageCost: "", imageCost2k: "0.01" }).ok, false);
  assert.equal(checkImageCost({ imageCost: "0.004", imageCost2k: "" }).ok, true);
  assert.equal(checkImageCost({ imageCost: "-1", imageCost2k: "" }).ok, false);
});

test("imageMarkupProblem blocks a bad step markup only when an image cost is set", () => {
  for (const bad of ["abc", "-5", "1001"]) {
    assert.notEqual(imageMarkupProblem({ imageCost: "0.004", stepMarkup: bad }), "", bad);
    assert.notEqual(imageStepProblem({ imageCost: "0.004", imageCost2k: "", stepMarkup: bad }), "", bad);
  }
  assert.equal(imageMarkupProblem({ imageCost: "0.004", stepMarkup: "" }), "");
  assert.equal(imageMarkupProblem({ imageCost: "0.004", stepMarkup: "0" }), "");
  assert.equal(imageMarkupProblem({ imageCost: "0.004", stepMarkup: "1000" }), "");
  assert.equal(imageMarkupProblem({ imageCost: "", stepMarkup: "abc" }), "");
});

test("imageStepProblem mirrors the gateway's image step rules", () => {
  const base = { imageCost: "0.02", imageCost2k: "", stepMarkup: "", priceSource: "market" as const, marketSlug: "" };
  assert.equal(imageStepProblem({ ...base, model: "gpt-image-1" }), "");
  assert.equal(imageStepProblem({ ...base, model: "grok-imagine-image" }), "Model Grok wajib diisi modal 2K.");
  assert.equal(imageStepProblem({ ...base, model: "grok-imagine-image", imageCost2k: "0.05" }), "");
  assert.equal(imageStepProblem({ ...base, model: "gpt-image-1", imageCost: "100.01" }), "Modal per gambar maksimal $100.");
  assert.equal(imageStepProblem({ ...base, model: "gpt-image-1", imageCost: "100" }), "");
  assert.equal(imageStepProblem({ ...base, model: "grok-imagine-image", imageCost: "1", imageCost2k: "101" }), "Modal per gambar maksimal $100.");
  assert.match(imageStepProblem({ ...base, model: "gpt-image-1", marketSlug: "openai/gpt-image-1" }), /tidak boleh punya harga token atau market slug/);
  assert.match(imageStepProblem({ ...base, model: "gpt-image-1", priceSource: "static" }), /tidak boleh punya harga token atau market slug/);
  // A chat step (no image cost) is never flagged.
  assert.equal(imageStepProblem({ ...base, imageCost: "", model: "grok-imagine-image", priceSource: "static" }), "");
});

test("imageFamily mirrors the gateway rule", () => {
  assert.equal(imageFamily("gpt-image-1"), "gpt-image");
  assert.equal(imageFamily("openai/GPT-Image-2"), "gpt-image");
  assert.equal(imageFamily("xai/grok-imagine-image"), "grok-imagine");
  assert.equal(imageFamily("google/gemini-2.5-flash-image"), "gemini-image");
  assert.equal(imageFamily("gemini-2.5-pro"), "");
  assert.equal(imageFamily("gpt-image/other"), "");
  assert.equal(imageFamily("gpt-4o"), "");
});

test("showsImagePrice shows for image models or a saved price", () => {
  assert.equal(showsImagePrice({ model: "gpt-image-1", imageCost: "", imageCost2k: "" }), true);
  assert.equal(showsImagePrice({ model: "gpt-4o", imageCost: "", imageCost2k: "" }), false);
  assert.equal(showsImagePrice({ model: "gpt-4o", imageCost: "0.004", imageCost2k: "" }), true);
});

test("stepPayload carries image costs and makeDraftStep reads them back", () => {
  const draft = makeDraftStep({ provider: "p", model: "m", static_per_image: 0.004, static_per_image_2k: 0.008 });
  assert.equal(draft.imageCost, "0.004");
  assert.equal(draft.imageCost2k, "0.008");
  const payload = stepPayload(draft);
  assert.equal(payload.static_per_image, 0.004);
  assert.equal(payload.static_per_image_2k, 0.008);
  assert.equal("static_per_image" in stepPayload(makeDraftStep({ provider: "p", model: "m" })), false);
});

test("stepKey keeps steps pinned to different keys apart", () => {
  const lite = { ...staticDraft(), accountId: "acc-lite" };
  const native = { ...staticDraft(), accountId: "acc-native" };
  assert.notEqual(stepKey(lite), stepKey(native));
  assert.equal(stepKey(lite), stepKey({ ...staticDraft(), accountId: "acc-lite" }));
});

test("stepPayload sends the pinned account and makeDraftStep reads it back", () => {
  const d = makeDraftStep({ provider: "wegoo", model: "ds", account_id: "acc-lite", static_input_per_m: 1, static_output_per_m: 4 });
  assert.equal(d.accountId, "acc-lite");
  assert.equal(stepPayload(d).account_id, "acc-lite");
  assert.equal(stepPayload(makeDraftStep({ provider: "a", model: "b" })).account_id, "");
});

test("cnyDraftToUSD divides every entered CNY price by the rate", () => {
  const d = staticDraft({ staticInputPerM: "1.2", staticOutputPerM: "4.8", staticCacheReadPerM: "0.6", staticCacheWritePerM: "", imageCost: "0.3" });
  const usd = cnyDraftToUSD(d, 6);
  assert.equal(usd.staticInputPerM, "0.2");
  assert.equal(usd.staticOutputPerM, "0.8");
  assert.equal(usd.staticCacheReadPerM, "0.1");
  assert.equal(usd.staticCacheWritePerM, "");
  assert.equal(usd.imageCost, "0.05");
  assert.equal(cnyDraftToUSD(staticDraft({ staticInputPerM: "abc" }), 6).staticInputPerM, "abc");
});

test("estimateFromOfficial scales the official price to a percent, leaving a missing cache rate empty", () => {
  const out = estimateFromOfficial({ input_per_m: 10, output_per_m: 40, cache_read_per_m: 1, cache_write_per_m: null }, 20);
  assert.deepEqual(out, { staticInputPerM: "2", staticOutputPerM: "8", staticCacheReadPerM: "0.2", staticCacheWritePerM: "" });
});

test("estimateFromOfficial prints no float noise", () => {
  const out = estimateFromOfficial({ input_per_m: 0.28, output_per_m: 0.42, cache_read_per_m: 0.028, cache_write_per_m: 0.35 }, 20);
  assert.deepEqual(out, { staticInputPerM: "0.056", staticOutputPerM: "0.084", staticCacheReadPerM: "0.0056", staticCacheWritePerM: "0.07" });
});

test("reconcileDraftEstimate turns a discount draft into a static estimate, multiplier first", () => {
  const withMult = reconcileDraftEstimate(discountDraft({ costMultiplier: "0.01" }));
  assert.equal(withMult.priceSource, "static");
  assert.equal(withMult.staticInputPerM, "0.0028");
  assert.equal(withMult.staticOutputPerM, "0.0042");
  assert.equal(withMult.staticCacheReadPerM, "0.00028");
  assert.equal(withMult.staticCacheWritePerM, "0.0035");
  assert.equal(withMult.discountPercent, "");
  assert.equal(withMult.costMultiplier, "");
  const byDiscount = reconcileDraftEstimate(discountDraft({ staticCacheReadPerM: "", staticCacheWritePerM: "" }));
  assert.equal(byDiscount.staticInputPerM, "0.028");
  assert.equal(byDiscount.staticOutputPerM, "0.042");
  assert.equal(byDiscount.staticCacheReadPerM, "");
  assert.equal(byDiscount.staticCacheWritePerM, "");
});

test("reconcileDraftEstimate leaves a static or market draft as it is", () => {
  const s = staticDraft({ stepMarkup: "10" });
  assert.equal(reconcileDraftEstimate(s), s);
  const m = makeDraftStep({ provider: "openai", model: "gpt-4o", market_slug: "x" });
  assert.equal(reconcileDraftEstimate(m), m);
});

test("stepPayload on a cost-lookup provider never sends a discount or cost multiplier", () => {
  const out = stepPayload(discountDraft({ costMultiplier: "0.01" }), true);
  assert.equal("discount_percent" in out, false);
  assert.equal("cost_multiplier" in out, false);
  assert.deepEqual(out, {
    provider: "openai", model: "deepseek-v4-flash", display_name: "", account_id: "", market_slug: "",
    static_input_per_m: 0.0028, static_output_per_m: 0.0042,
    static_cache_read_per_m: 0.00028, static_cache_write_per_m: 0.0035, markup_percent: null,
  });
  const loaded = makeDraftStep({ provider: "openai", model: "m", static_input_per_m: 1, static_output_per_m: 2, discount_percent: 0, cost_multiplier: null });
  const sent = stepPayload(loaded, true);
  assert.equal("discount_percent" in sent, false);
  assert.equal("cost_multiplier" in sent, false);
  assert.equal(sent.static_input_per_m, 1);
});

test("stepPayload on a cost-lookup provider keeps a static step's markup", () => {
  const out = stepPayload(staticDraft({ stepMarkup: "10" }), true);
  assert.equal(out.markup_percent, 10);
  assert.equal("discount_percent" in out, false);
});

test("reconcileDraftEstimate uses any set multiplier, as the gateway does, even 0", () => {
  const zero = reconcileDraftEstimate(discountDraft({ costMultiplier: "0" }));
  assert.equal(zero.staticInputPerM, "0");
  assert.equal(zero.staticOutputPerM, "0");
  const big = reconcileDraftEstimate(discountDraft({ staticInputPerM: "1", staticOutputPerM: "2", staticCacheReadPerM: "", staticCacheWritePerM: "", costMultiplier: "1.5" }));
  assert.equal(big.staticInputPerM, "1.5");
  assert.equal(big.staticOutputPerM, "3");
});

const listed = { input_per_m: 0.15, output_per_m: 0.6, cache_read_per_m: 0.003, cache_write_per_m: null };

test("stepOfficialPrice prefers the chain's manual price and keeps the listing's cache ratio", () => {
  assert.deepEqual(stepOfficialPrice(null, listed), listed);
  const manual = stepOfficialPrice({ input: 0.3, output: 1.2 }, listed);
  assert.deepEqual(manual, { input_per_m: 0.3, output_per_m: 1.2, cache_read_per_m: 0.006, cache_write_per_m: null });
  assert.deepEqual(estimateFromOfficial(manual!, 10), { staticInputPerM: "0.03", staticOutputPerM: "0.12", staticCacheReadPerM: "0.0006", staticCacheWritePerM: "" });
});

test("stepOfficialPrice works without a listing and converts to CNY", () => {
  assert.deepEqual(stepOfficialPrice({ input: 0.3, output: 1.2 }, null), { input_per_m: 0.3, output_per_m: 1.2, cache_read_per_m: null, cache_write_per_m: null });
  assert.equal(stepOfficialPrice(null, null), null);
  assert.deepEqual(stepOfficialPrice({ input: 0.3, output: 1.2 }, listed, 7), { input_per_m: 2.1, output_per_m: 8.4, cache_read_per_m: 0.042, cache_write_per_m: null });
});

test("percentOfOfficial reads a typed rate against the official one", () => {
  assert.equal(percentOfOfficial("0.0225", 0.3), 7.5);
  assert.equal(percentOfOfficial("", 0.3), null);
  assert.equal(percentOfOfficial("abc", 0.3), null);
  assert.equal(percentOfOfficial("0.03", undefined), null);
});
