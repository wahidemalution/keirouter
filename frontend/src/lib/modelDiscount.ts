import type { PublicModel } from "./publicApi";

type Priced = Pick<PublicModel, "price_basis" | "discount_pct" | "discount_up_to_pct">;

/**
 * The whole-percent discount a model may show, 0 when none: for a market
 * price the best case, which only some requests get; for a fixed price the
 * exact one.
 */
export function modelDiscount(model: Priced): number {
  return Math.max(0, (model.price_basis === "live" ? model.discount_up_to_pct : model.discount_pct) ?? 0);
}

/** The largest discount among models that can be called now, 0 when none. */
export function bestDiscount(models: (Priced & Pick<PublicModel, "sold_out">)[]): number {
  return Math.max(0, ...models.filter((m) => !m.sold_out).map(modelDiscount));
}
