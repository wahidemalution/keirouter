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

type MinDiscountRow = { override_pct: number | null; effective_pct: number };

/**
 * The value a model's minimum discount editor starts from: the model's own
 * setting, else what it runs at now. That is the key default, or 0 for a
 * model whose estimate is below the default and so is exempt from it.
 */
export function minDiscountBaseline(row: MinDiscountRow): number {
  return row.override_pct ?? row.effective_pct;
}

/**
 * True when the editor holds a valid value (parsed not null) that differs
 * from its starting point, so saving would change something. Comparing with
 * the key default instead would arm save on an exempt row and pin a 0.
 */
export function minDiscountDirty(row: MinDiscountRow, parsed: number | null): boolean {
  return parsed !== null && parsed !== minDiscountBaseline(row);
}

/**
 * True when a model follows the key default (no own setting) but runs at 0
 * while the default is above 0: its estimate is below the default, so the
 * default does not apply to it.
 */
export function minDiscountExempt(row: MinDiscountRow, defaultPct: number): boolean {
  return row.override_pct === null && row.effective_pct === 0 && defaultPct > 0;
}
