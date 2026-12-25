import type { RecentActivity } from "./api";

export type RequestMargin = {
  upstream: number;
  charged: number;
  profit: number;
  /** Markup over the upstream cost, in percent. */
  markupPct: number;
  estimated: boolean;
};

type MarginFields = Pick<RecentActivity, "cost_usd" | "upstream_cost_usd" | "reconcile_status" | "pricing_status" | "cache_hit">;

// requestMargin is null when there is nothing to compare: the upstream cost is
// unknown, the request came from cache, or no price matched.
export function requestMargin(r: MarginFields): RequestMargin | null {
  const upstream = r.upstream_cost_usd ?? 0;
  if (!(upstream > 0) || r.cache_hit || r.pricing_status === "missing") return null;
  const profit = r.cost_usd - upstream;
  return {
    upstream,
    charged: r.cost_usd,
    profit,
    markupPct: (profit / upstream) * 100,
    estimated: r.reconcile_status === "pending" || r.reconcile_status === "unverified",
  };
}

export function formatMarkup(pct: number): string {
  const rounded = Math.round(pct * 10) / 10;
  return `${rounded === 0 ? 0 : rounded}%`;
}
