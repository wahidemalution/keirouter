import { ListOrdered, Repeat2, type LucideIcon } from "lucide-react";
import type { Chain, ChainFallbackPrice, ChainFallbackPricePayload, ChainStep, ChainStepPayload, Provider } from "../../lib/api";
// Explicit extension: the node:test runner (npm test) resolves ESM literally.
import { ICONS } from "../../lib/icons.ts";

export const CHAIN_MODEL_KIND = "llm";

export type ChainStrategy = "priority" | "round_robin" | "latency" | "cost";

export const CACHE_WRITE_FACTOR = 1.25;
export const CACHE_READ_FACTOR = 0.1;

export type StepPriceSource = "market" | "static" | "discount";

export interface DraftChainStep {
  id: string;
  provider: string;
  model: string;
  marketSlug: string;
  inputPerM: number;
  outputPerM: number;
  cacheWritePerM: number;
  cacheReadPerM: number;
  // Static price fields hold the raw input text; "" means unset (cache rates
  // derive from input, markup follows the chain).
  priceSource: StepPriceSource;
  staticInputPerM: string;
  staticOutputPerM: string;
  staticCacheReadPerM: string;
  staticCacheWritePerM: string;
  stepMarkup: string;
  // A discount step reuses the static fields as the models.dev list price.
  // discountPercent is what the customer gets off it; costMultiplier is the
  // operator's cost as a fraction of list ("" = cost equals customer price).
  discountPercent: string;
  costMultiplier: string;
  // displayName is the provider name the portal shows; "" keeps the default.
  displayName: string;
  // Per-image cost in USD as raw text; "" = unset. The 2K cost falls back to
  // the base cost on the server.
  imageCost: string;
  imageCost2k: string;
  // accountId pins the step to one API key of its provider; "" = any key.
  accountId: string;
}

// deriveCacheRates recomputes cache write/read from the input rate, but keeps a
// field the operator edited by hand. A field is "auto" when it is unset (0) or
// still equals the formula result for the previous input; a manual override is
// left untouched.
export const deriveCacheRates = (
  input: number,
  prev: { cacheWritePerM: number; cacheReadPerM: number; prevInput?: number },
): { cacheWritePerM: number; cacheReadPerM: number } => {
  const oldInput = prev.prevInput ?? input;
  const autoWrite = prev.cacheWritePerM === 0 || prev.cacheWritePerM === +(oldInput * CACHE_WRITE_FACTOR).toFixed(8);
  const autoRead = prev.cacheReadPerM === 0 || prev.cacheReadPerM === +(oldInput * CACHE_READ_FACTOR).toFixed(8);
  return {
    cacheWritePerM: autoWrite ? +(input * CACHE_WRITE_FACTOR).toFixed(8) : prev.cacheWritePerM,
    cacheReadPerM: autoRead ? +(input * CACHE_READ_FACTOR).toFixed(8) : prev.cacheReadPerM,
  };
};

export const isRoundRobinStrategy = (strategy: string) =>
  strategy === "round_robin" || strategy === "round-robin";

export const normalizeChainStrategy = (strategy: string): ChainStrategy => {
  if (isRoundRobinStrategy(strategy)) return "round_robin";
  if (strategy === "latency" || strategy === "cost") return strategy;
  return "priority";
};

export const strategyLabel = (strategy: string) => {
  switch (normalizeChainStrategy(strategy)) {
    case "round_robin": return "Round robin";
    case "latency": return "Latency";
    case "cost": return "Cost";
    default: return "Priority";
  }
};

// strategyIcon gives each strategy one glyph, used by the editor picker and
// the strategy badge in the chain list.
export const strategyIcon = (strategy: string): LucideIcon => {
  switch (normalizeChainStrategy(strategy)) {
    case "round_robin": return Repeat2;
    case "latency": return ICONS.latency;
    case "cost": return ICONS.spend;
    default: return ListOrdered;
  }
};

// strategyDescription is the one-line explanation shown under the strategy
// picker. Keep it short: the route preview shows the actual order.
export const strategyDescription = (strategy: string) => {
  switch (normalizeChainStrategy(strategy)) {
    case "round_robin": return "Rotates the first model on each request.";
    case "latency": return "Fastest measured model first; unmeasured ones after.";
    case "cost": return "Cheapest priced model first; unpriced ones after.";
    default: return "Tries models in the order listed.";
  }
};

export const isLLMProvider = (provider: Provider) =>
  !provider.service_kinds?.length || provider.service_kinds.includes(CHAIN_MODEL_KIND);

export const providerIcon = (provider?: Provider, providerID?: string) =>
  provider?.icon || (providerID ? `/providers/${providerID}.png` : "");

const numText = (v?: number | null) => (v === undefined || v === null ? "" : String(v));

const draftPriceSource = (step?: Partial<ChainStep>): StepPriceSource => {
  if (!((step?.static_input_per_m ?? 0) > 0 || (step?.static_output_per_m ?? 0) > 0)) return "market";
  return step?.discount_percent === undefined || step?.discount_percent === null ? "static" : "discount";
};

export const makeDraftStep = (step?: Partial<ChainStep> & { provider: string; model: string }): DraftChainStep => ({
  id: crypto.randomUUID(),
  provider: step?.provider ?? "",
  model: step?.model ?? "",
  marketSlug: step?.market_slug ?? "",
  inputPerM: 0,
  outputPerM: 0,
  cacheWritePerM: 0,
  cacheReadPerM: 0,
  priceSource: draftPriceSource(step),
  staticInputPerM: step?.static_input_per_m ? String(step.static_input_per_m) : "",
  staticOutputPerM: step?.static_output_per_m ? String(step.static_output_per_m) : "",
  staticCacheReadPerM: numText(step?.static_cache_read_per_m),
  staticCacheWritePerM: numText(step?.static_cache_write_per_m),
  stepMarkup: numText(step?.markup_percent),
  discountPercent: numText(step?.discount_percent),
  costMultiplier: numText(step?.cost_multiplier),
  displayName: step?.display_name ?? "",
  imageCost: step?.static_per_image ? String(step.static_per_image) : "",
  imageCost2k: numText(step?.static_per_image_2k),
  accountId: step?.account_id ?? "",
});

// imageSellPrice is what the customer pays per image: cost × (1 + markup/100).
// The step markup wins; null inherits the chain/global markup. Rounded to 9
// decimals so 0.0042 × 1.5 does not print as 0.006300000000000001.
export const imageSellPrice = (costUsd: number, markupPct: number | null, chainMarkupPct: number): number =>
  Math.round(costUsd * (1 + (markupPct ?? chainMarkupPct) / 100) * 1e9) / 1e9;

// formatImagePrice prints a per-image USD price as the gateway bills it, in
// whole micro-dollars with a fraction rounded up (the 1e-6 slack absorbs
// float noise), with an Indonesian decimal comma: 0.0084 -> $0,0084,
// 0.012345 -> $0,012345. It never shows less than the bill.
export const formatImagePrice = (usd: number): string => {
  if (!Number.isFinite(usd) || usd <= 0) return "$0,00";
  const micro = Math.ceil(usd * 1e6 - 1e-6);
  const text = (micro / 1e6).toFixed(6).replace(/0+$/, "").replace(/\.$/, "");
  const [int, frac = ""] = text.split(".");
  return `$${int},${frac.padEnd(2, "0")}`;
};

// imageFamily mirrors the gateway's imageFamily: the image model family of a
// model id, matched on the part after the last "/"; "" for any other model.
export const imageFamily = (model: string): string => {
  const id = model.toLowerCase().split("/").pop() ?? "";
  if (id.startsWith("gpt-image")) return "gpt-image";
  if (id.startsWith("grok-imagine")) return "grok-imagine";
  if (id.startsWith("gemini-") && id.includes("image")) return "gemini-image";
  return "";
};

// showsImagePrice decides whether a step gets the per-image price block: an
// image model, or any step that already holds an image price so it can be
// seen and cleared.
export const showsImagePrice = (step: Pick<DraftChainStep, "model" | "imageCost" | "imageCost2k">): boolean =>
  imageFamily(step.model) !== "" || step.imageCost.trim() !== "" || step.imageCost2k.trim() !== "";

export type ImageCostCheck = { ok: true; cost: number | null; cost2k: number | null } | { ok: false; error: string };

// imageMarkupProblem checks the step markup of an image step ("" inherits).
// It only applies while an image cost is set, so a stale markup on a chat step
// is never flagged. Returns "" when valid.
export const imageMarkupProblem = (step: Pick<DraftChainStep, "imageCost" | "stepMarkup">): string => {
  const cost = parseOptional(step.imageCost);
  if (!(cost !== undefined && cost > 0)) return "";
  const markup = parseOptional(step.stepMarkup);
  if (markup === undefined) return "";
  return Number.isFinite(markup) && markup >= 0 && markup <= 1000 ? "" : "Markup harus antara 0 dan 1000.";
};

// MAX_IMAGE_COST_USD mirrors the gateway's cap on a step's cost per image.
export const MAX_IMAGE_COST_USD = 100;

type ImageStepFields = Pick<DraftChainStep, "imageCost" | "imageCost2k" | "stepMarkup"> &
  Partial<Pick<DraftChainStep, "model" | "priceSource" | "marketSlug">>;

// imageStepProblem is the first validation error of a step's image price
// fields, or "". It mirrors the gateway: an image step has no token price
// or market slug, costs at most $100 per image, and a Grok step needs its
// 2K cost.
export const imageStepProblem = (step: ImageStepFields): string => {
  const check = checkImageCost(step);
  if (!check.ok) return check.error;
  const cost = check.cost ?? 0;
  if (cost <= 0) return "";
  if (cost > MAX_IMAGE_COST_USD || (check.cost2k ?? 0) > MAX_IMAGE_COST_USD) return "Modal per gambar maksimal $100.";
  if ((step.priceSource !== undefined && step.priceSource !== "market") || (step.marketSlug ?? "").trim() !== "") {
    return "Step gambar tidak boleh punya harga token atau market slug. Pilih Market slug dan kosongkan slug-nya.";
  }
  if (imageFamily(step.model ?? "") === "grok-imagine" && check.cost2k === null) return "Model Grok wajib diisi modal 2K.";
  return imageMarkupProblem(step);
};

// checkImageCost validates the two per-image cost inputs. Both empty is a
// normal (non-image) step.
export const checkImageCost = (step: Pick<DraftChainStep, "imageCost" | "imageCost2k">): ImageCostCheck => {
  const cost = parseOptional(step.imageCost);
  const cost2k = parseOptional(step.imageCost2k);
  if ([cost ?? 0, cost2k ?? 0].some((v) => !Number.isFinite(v) || v < 0)) return { ok: false, error: "Harga harus angka 0 atau lebih." };
  if (cost2k !== undefined && !(cost !== undefined && cost > 0 && cost2k > 0)) return { ok: false, error: "Modal 2K butuh modal per gambar, dan harus di atas 0. Kosongkan untuk memakai modal per gambar." };
  return { ok: true, cost: cost ?? null, cost2k: cost2k ?? null };
};

export type StaticStepPreview =
  | { ok: true; markup: number; inputPerM: number; outputPerM: number; cacheReadPerM: number; cacheWritePerM: number }
  | { ok: false; error: string };

// parseOptional reads an optional numeric field: "" is undefined, anything
// else must be a finite number.
const parseOptional = (raw: string): number | undefined => (raw.trim() === "" ? undefined : Number(raw));

// staticStepPreview computes what the customer pays per 1M tokens on a
// static-price step. It mirrors the gateway's priceStaticSteps: the step
// markup wins over the inherited (chain or global) markup, and empty cache
// rates derive from the input price.
export const staticStepPreview = (step: DraftChainStep, inheritedMarkup: number): StaticStepPreview => {
  const input = parseOptional(step.staticInputPerM) ?? 0;
  const output = parseOptional(step.staticOutputPerM) ?? 0;
  const cacheRead = parseOptional(step.staticCacheReadPerM);
  const cacheWrite = parseOptional(step.staticCacheWritePerM);
  const stepMarkup = parseOptional(step.stepMarkup);
  const prices = [input, output, cacheRead ?? 0, cacheWrite ?? 0];
  if (prices.some((v) => !Number.isFinite(v) || v < 0)) return { ok: false, error: "Prices must be 0 or more." };
  if (!(input > 0 && output > 0)) return { ok: false, error: "Enter an input and output price above 0." };
  // The gateway bills a zero cache rate at the input rate, so 0 is refused
  // rather than previewed as free. Empty derives from the input price.
  if (cacheRead === 0 || cacheWrite === 0) return { ok: false, error: "Cache prices must be above 0, or leave them empty." };
  if (stepMarkup !== undefined && !(Number.isFinite(stepMarkup) && stepMarkup >= 0 && stepMarkup <= 1000)) {
    return { ok: false, error: "Markup must be between 0 and 1000." };
  }
  const markup = stepMarkup ?? inheritedMarkup;
  const mult = 1 + markup / 100;
  return {
    ok: true,
    markup,
    inputPerM: input * mult,
    outputPerM: output * mult,
    cacheReadPerM: (cacheRead ?? input * CACHE_READ_FACTOR) * mult,
    cacheWritePerM: (cacheWrite ?? input * CACHE_WRITE_FACTOR) * mult,
  };
};

export interface StepRates {
  inputPerM: number;
  outputPerM: number;
  cacheReadPerM: number;
  cacheWritePerM: number;
}

export type DiscountStepPreview =
  | { ok: true; discount: number; customer: StepRates; cost: StepRates; loss: boolean }
  | { ok: false; error: string };

// discountStepPreview computes a discount step's customer price and operator
// cost per 1M tokens. It mirrors the gateway's priceStaticSteps exactly: the
// customer pays list × (100 − discount) / 100 with no markup, the cost is
// list × multiplier (customer price when empty), and empty cache prices derive
// from the list input.
export const discountStepPreview = (step: DraftChainStep): DiscountStepPreview => {
  const input = parseOptional(step.staticInputPerM) ?? 0;
  const output = parseOptional(step.staticOutputPerM) ?? 0;
  const cacheRead = parseOptional(step.staticCacheReadPerM);
  const cacheWrite = parseOptional(step.staticCacheWritePerM);
  const discount = parseOptional(step.discountPercent);
  const multiplier = parseOptional(step.costMultiplier);
  if ([input, output, cacheRead ?? 0, cacheWrite ?? 0].some((v) => !Number.isFinite(v) || v < 0)) return { ok: false, error: "Prices must be 0 or more." };
  if (!(input > 0 && output > 0)) return { ok: false, error: "Enter an input and output price above 0." };
  if (cacheRead === 0 || cacheWrite === 0) return { ok: false, error: "Cache prices must be above 0, or leave them empty." };
  if (discount === undefined || !(Number.isFinite(discount) && discount >= 0 && discount < 100)) {
    return { ok: false, error: "Enter a discount from 0 to below 100." };
  }
  if (multiplier !== undefined && !(Number.isFinite(multiplier) && multiplier > 0 && multiplier <= 100)) {
    return { ok: false, error: "Cost multiplier must be above 0 and at most 100." };
  }
  // (100 − d) / 100 keeps 90 at exactly 0.1, as the gateway computes it.
  const bill = (100 - discount) / 100;
  const cost = multiplier ?? bill;
  const list: StepRates = {
    inputPerM: input,
    outputPerM: output,
    cacheReadPerM: cacheRead ?? input * CACHE_READ_FACTOR,
    cacheWritePerM: cacheWrite ?? input * CACHE_WRITE_FACTOR,
  };
  const scale = (f: number): StepRates => ({
    inputPerM: list.inputPerM * f,
    outputPerM: list.outputPerM * f,
    cacheReadPerM: list.cacheReadPerM * f,
    cacheWritePerM: list.cacheWritePerM * f,
  });
  return { ok: true, discount, customer: scale(bill), cost: scale(cost), loss: cost > bill };
};

// priceText prints a computed per-1M price without float noise:
// 0.28 × 0.01 -> "0.0028", not "0.0028000000000000004".
const priceText = (v: number): string => String(Number(v.toPrecision(12)));

// estimateFromOfficial sets a cost-lookup step's estimated rates to a percent
// of the official price. A cache rate the official listing lacks stays empty,
// so the gateway derives it from the input rate.
export const estimateFromOfficial = (
  official: { input_per_m: number; output_per_m: number; cache_read_per_m: number | null; cache_write_per_m: number | null },
  percentOfOfficial: number,
): Pick<DraftChainStep, "staticInputPerM" | "staticOutputPerM" | "staticCacheReadPerM" | "staticCacheWritePerM"> => {
  const f = percentOfOfficial / 100;
  const scaled = (v: number | null) => (v === null ? "" : priceText(v * f));
  return {
    staticInputPerM: scaled(official.input_per_m),
    staticOutputPerM: scaled(official.output_per_m),
    staticCacheReadPerM: scaled(official.cache_read_per_m),
    staticCacheWritePerM: scaled(official.cache_write_per_m),
  };
};

export interface OfficialPrice {
  input_per_m: number;
  output_per_m: number;
  cache_read_per_m: number | null;
  cache_write_per_m: number | null;
}

// stepOfficialPrice is the official price a step's estimate is measured
// against, in the step's currency (rate is CNY per USD, 1 on a USD provider).
// The chain's manual price wins over the models.dev listing. It has no cache
// rates, so those keep the listing's ratio to its input price.
export const stepOfficialPrice = (
  manual: { input: number; output: number } | null,
  listed: OfficialPrice | null,
  rate = 1,
): OfficialPrice | null => {
  if (!manual && !listed) return null;
  const cacheFactor = !manual ? rate : listed && listed.input_per_m > 0 ? (manual.input / listed.input_per_m) * rate : null;
  const cache = (v: number | null | undefined) => (v == null || cacheFactor === null ? null : Number((v * cacheFactor).toPrecision(12)));
  return {
    input_per_m: Number(((manual?.input ?? listed!.input_per_m) * rate).toPrecision(12)),
    output_per_m: Number(((manual?.output ?? listed!.output_per_m) * rate).toPrecision(12)),
    cache_read_per_m: cache(listed?.cache_read_per_m),
    cache_write_per_m: cache(listed?.cache_write_per_m),
  };
};

// percentOfOfficial is a typed rate as a percent of the official one, to one
// decimal; null when either is missing.
export const percentOfOfficial = (raw: string, official: number | null | undefined): number | null => {
  const v = parseOptional(raw);
  if (v === undefined || !Number.isFinite(v) || v <= 0 || !official) return null;
  return Number(((v / official) * 100).toFixed(1));
};

// reconcileDraftEstimate mirrors the gateway's ReconcileEstimate for a draft:
// on a cost-lookup provider a discount step becomes a plain static estimate.
// Rates scale by the cost multiplier whenever set (any number, as in Go),
// else by (100 − discount)/100; an unreadable discount scales by 1. A 0
// result is then refused by the static price check. Empty cache rates stay
// empty. Discount,
// multiplier and markup are cleared, as a stored discount step has no markup.
// Any other draft is returned as is.
export const reconcileDraftEstimate = (step: DraftChainStep): DraftChainStep => {
  if (step.priceSource !== "discount") return step;
  const discount = parseOptional(step.discountPercent);
  const multiplier = parseOptional(step.costMultiplier);
  let factor = 1;
  if (multiplier !== undefined && Number.isFinite(multiplier)) factor = multiplier;
  else if (discount !== undefined && Number.isFinite(discount) && discount >= 0 && discount < 100) factor = (100 - discount) / 100;
  const scale = (raw: string) => {
    const v = parseOptional(raw);
    return v === undefined || !Number.isFinite(v) ? raw : priceText(v * factor);
  };
  return {
    ...step,
    priceSource: "static",
    staticInputPerM: scale(step.staticInputPerM),
    staticOutputPerM: scale(step.staticOutputPerM),
    staticCacheReadPerM: scale(step.staticCacheReadPerM),
    staticCacheWritePerM: scale(step.staticCacheWritePerM),
    stepMarkup: "",
    discountPercent: "",
    costMultiplier: "",
  };
};

// stepKey identifies a route step for duplicate checks. It mirrors the
// dispatcher's attempt key (provider, model, market slug): two steps may share
// a provider/model only when their market slugs differ (surplus-untrusted
// then surplus-trusted). A static step sends no slug, so it collides with a
// slugless or another static step on the same provider/model.
export const stepKey = (step: Pick<DraftChainStep, "provider" | "model" | "marketSlug"> & Partial<DraftChainStep>): string => {
  const slug = step.priceSource === "static" || step.priceSource === "discount" ? "" : (step.marketSlug ?? "").trim();
  // Steps pinned to different keys are different channels, never duplicates.
  return `${step.provider}/${step.model}|${slug}|${step.accountId ?? ""}`;
};

// stepPayload builds the API step for the chosen price source only, so a
// value left over from the other source is never sent (the API rejects a
// step with both a slug and a static price). On a cost-lookup provider the
// API refuses discount fields, so a discount draft is sent as its estimate.
export const stepPayload = (draft: DraftChainStep, costLookup = false): ChainStepPayload => {
  const step = costLookup ? reconcileDraftEstimate(draft) : draft;
  const image = checkImageCost(step);
  const imageCost = image.ok ? (image.cost ?? 0) : 0;
  const base = {
    provider: step.provider,
    model: step.model,
    display_name: step.displayName.trim(),
    account_id: step.accountId ?? "",
    // Left out when unset: the server reads a missing price as 0, no image step.
    ...(imageCost > 0 ? { static_per_image: imageCost, static_per_image_2k: image.ok ? image.cost2k : null } : {}),
  };
  if (step.priceSource === "market") {
    // An image step has no per-token price but still takes its own markup.
    const markup = imageCost > 0 ? parseOptional(step.stepMarkup) : undefined;
    return { ...base, market_slug: step.marketSlug ?? "", ...(markup !== undefined ? { markup_percent: markup } : {}) };
  }
  const prices = {
    ...base,
    market_slug: "",
    static_input_per_m: parseOptional(step.staticInputPerM) ?? 0,
    static_output_per_m: parseOptional(step.staticOutputPerM) ?? 0,
    static_cache_read_per_m: parseOptional(step.staticCacheReadPerM) ?? null,
    static_cache_write_per_m: parseOptional(step.staticCacheWritePerM) ?? null,
  };
  if (step.priceSource === "static") return { ...prices, markup_percent: parseOptional(step.stepMarkup) ?? null };
  // Markup never applies to a discount step, so a leftover one is not sent.
  return {
    ...prices,
    markup_percent: null,
    discount_percent: parseOptional(step.discountPercent) ?? null,
    cost_multiplier: parseOptional(step.costMultiplier) ?? null,
  };
};

export const toDraftSteps = (chain?: Chain) =>
  chain?.steps.map((step) => makeDraftStep(step)) ?? [makeDraftStep()];

export const isValidChainName = (name: string) => /^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$/.test(name);

// surplusProviderOf returns the Surplus provider a keirouter provider is
// pinned to, by the naming convention alias "surplus-<provider>" on a Surplus
// base URL; "" for any other provider, the unpinned "surplus" one included.
export const surplusProviderOf = (provider?: Pick<Provider, "alias" | "base_url">): string => {
  if (!provider?.base_url?.includes("surplusintelligence.ai")) return "";
  const alias = provider.alias.trim().toLowerCase();
  return alias.startsWith("surplus-") ? alias.slice("surplus-".length) : "";
};

// SurplusLabels maps a Surplus provider id (bedrock) to the name Surplus
// shows for it (Amazon Bedrock), as read from a model's order book.
export type SurplusLabels = Record<string, string>;

const squash = (s: string) => s.toLowerCase().replace(/[^a-z0-9]/g, "");

// resolveSurplusProvider finds the Surplus provider id and name a pinned
// keirouter provider stands for. The alias suffix is tried as an id first,
// then the alias and display name are compared with each Surplus id and name
// (surplus-amazon-bedrock and "Surplus Amazon Bedrock" both match bedrock =
// Amazon Bedrock). Without labels, or with no single match, the alias suffix
// is kept as the id and the name is "".
export const resolveSurplusProvider = (
  provider: Pick<Provider, "alias" | "base_url"> & Partial<Pick<Provider, "display_name">> | undefined,
  labels?: SurplusLabels,
): { id: string; name: string } => {
  const alias = surplusProviderOf(provider);
  if (!alias || !labels) return { id: alias, name: "" };
  if (labels[alias]) return { id: alias, name: labels[alias] };
  const wants = [squash(alias), squash((provider?.display_name ?? "").replace(/^\s*surplus\b/i, ""))].filter(Boolean);
  const ids = Object.keys(labels);
  const unique = (found: string[]) => (found.length === 1 ? { id: found[0], name: labels[found[0]] } : null);
  const exact = unique(ids.filter((id) => wants.includes(squash(id)) || wants.includes(squash(labels[id]))));
  if (exact) return exact;
  // Partial match, e.g. amazon-bedrock holds bedrock. Short ids are skipped so
  // "0g" or "ai" never match by accident.
  const partial = unique(ids.filter((id) => {
    const sid = squash(id);
    const sname = squash(labels[id]);
    return wants.some((w) => (sid.length >= 4 && w.includes(sid)) || (w.length >= 4 && sname.includes(w)));
  }));
  return partial ?? { id: alias, name: "" };
};

// autoMarketSlug is the slug a step on a pinned Surplus provider routes by:
// surplus-trusted@<provider>:<model>; "" when it has none. With labels the
// provider part is the id Surplus uses, not the alias suffix.
export const autoMarketSlug = (
  provider: Pick<Provider, "alias" | "base_url"> & Partial<Pick<Provider, "display_name">> | undefined,
  model: string,
  labels?: SurplusLabels,
): string => {
  const surplus = resolveSurplusProvider(provider, labels).id;
  return surplus && model.trim() ? `surplus-trusted@${surplus}:${model.trim()}` : "";
};

// FallbackPriceDraft is the editor state of a chain's final fallback price.
export type FallbackPriceDraft = { inputPerM: string; outputPerM: string; cacheReadPerM: string; cacheWritePerM: string; markup: string };

export const EMPTY_FALLBACK_PRICE: FallbackPriceDraft = { inputPerM: "", outputPerM: "", cacheReadPerM: "", cacheWritePerM: "", markup: "" };

const draftNumber = (v: number | null | undefined) => (v === null || v === undefined || v === 0 ? "" : String(v));

export const fallbackPriceDraft = (price: ChainFallbackPrice | null | undefined): FallbackPriceDraft =>
  price
    ? {
        inputPerM: draftNumber(price.input_per_m),
        outputPerM: draftNumber(price.output_per_m),
        cacheReadPerM: draftNumber(price.cache_read_per_m),
        cacheWritePerM: draftNumber(price.cache_write_per_m),
        markup: price.markup_percent === null || price.markup_percent === undefined ? "" : String(price.markup_percent),
      }
    : EMPTY_FALLBACK_PRICE;

export type FallbackPricePreview =
  | { ok: true; source: "manual" | "models.dev"; markup: number; inputPerM: number; outputPerM: number; cacheReadPerM: number; cacheWritePerM: number }
  | { ok: true; source: "none" }
  | { ok: false; error: string };

// fallbackPricePreview mirrors the gateway's priceChainFallback: the stored
// price, else the models.dev price, plus only the fallback's own markup. An
// empty cache read rate bills the full input price.
export const fallbackPricePreview = (draft: FallbackPriceDraft, auto: { input_per_m: number; output_per_m: number } | null): FallbackPricePreview => {
  const input = parseOptional(draft.inputPerM);
  const output = parseOptional(draft.outputPerM);
  const cacheRead = parseOptional(draft.cacheReadPerM);
  const cacheWrite = parseOptional(draft.cacheWritePerM);
  const markup = parseOptional(draft.markup) ?? 0;
  if ([input ?? 0, output ?? 0, cacheRead ?? 0, cacheWrite ?? 0].some((v) => !Number.isFinite(v) || v < 0)) return { ok: false, error: "Prices must be 0 or more." };
  if (!(Number.isFinite(markup) && markup >= 0 && markup <= 1000)) return { ok: false, error: "Markup must be between 0 and 1000." };
  if (cacheRead === 0 || cacheWrite === 0) return { ok: false, error: "Cache prices must be above 0, or leave them empty." };
  const manual = (input ?? 0) > 0 || (output ?? 0) > 0;
  if (manual && !((input ?? 0) > 0 && (output ?? 0) > 0)) return { ok: false, error: "Enter both an input and output price, or leave both empty." };
  const base = manual ? { input: input as number, output: output as number } : auto ? { input: auto.input_per_m, output: auto.output_per_m } : null;
  if (!base) return { ok: true, source: "none" };
  const mult = 1 + markup / 100;
  return {
    ok: true,
    source: manual ? "manual" : "models.dev",
    markup,
    inputPerM: base.input * mult,
    outputPerM: base.output * mult,
    cacheReadPerM: (cacheRead ?? base.input) * mult,
    cacheWritePerM: (cacheWrite ?? base.input * CACHE_WRITE_FACTOR) * mult,
  };
};

// fallbackPricePayload is the API body for the fallback price.
export const fallbackPricePayload = (draft: FallbackPriceDraft): ChainFallbackPricePayload => ({
  input_per_m: parseOptional(draft.inputPerM) ?? 0,
  output_per_m: parseOptional(draft.outputPerM) ?? 0,
  cache_read_per_m: parseOptional(draft.cacheReadPerM) ?? null,
  cache_write_per_m: parseOptional(draft.cacheWritePerM) ?? null,
  markup_percent: parseOptional(draft.markup) ?? null,
});

// cnyDraftToUSD is the step as the server prices it on a CNY provider: every
// entered CNY price divided by rate (CNY per USD, buffer applied). Text that
// is not a number is left as is so the usual validation still reports it.
export const cnyDraftToUSD = (step: DraftChainStep, rate: number): DraftChainStep => {
  const conv = (text: string): string => {
    const n = Number(text);
    if (text.trim() === "" || !Number.isFinite(n) || rate <= 0) return text;
    return String(Number((n / rate).toFixed(9)));
  };
  return {
    ...step,
    staticInputPerM: conv(step.staticInputPerM),
    staticOutputPerM: conv(step.staticOutputPerM),
    staticCacheReadPerM: conv(step.staticCacheReadPerM),
    staticCacheWritePerM: conv(step.staticCacheWritePerM),
    imageCost: conv(step.imageCost),
    imageCost2k: conv(step.imageCost2k),
  };
};
