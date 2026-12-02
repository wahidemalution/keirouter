import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link, useLocation } from "react-router-dom";
import { fetchPortalStatus, type PortalTokenOrder, type TokenPackageOffer } from "../../lib/api";
import { vendorOf } from "../../lib/modelVendor";
import { portal } from "../../lib/portalRoutes";
import { Empty, LoadError, PageHeader, PanelCard, ProviderIcon, formatDateTime, Spinner } from "./components";

export const TOKEN_STATUS_QK = ["portal-token-status"] as const;
export const TOKEN_PACKAGES_QK = ["portal-token-packages"] as const;
export const TOKEN_ORDERS_QK = ["portal-token-orders"] as const;

/** Primary-button look for a router link. */
export const LINK_BUTTON =
  "inline-flex min-h-11 items-center justify-center gap-2 border border-transparent bg-action px-5 py-2 text-[14px] font-semibold text-action-fg transition-colors hover:bg-action-hover active:opacity-75 focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500 focus-visible:ring-offset-2 focus-visible:ring-offset-canvas [&_svg]:size-4 [&_svg]:shrink-0";

export function formatDate(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "-";
  return new Intl.DateTimeFormat("en-GB", { day: "numeric", month: "short", year: "numeric" }).format(d);
}

export function formatIDR(n: number): string {
  return new Intl.NumberFormat("id-ID", { style: "currency", currency: "IDR", maximumFractionDigits: 0 }).format(n);
}

export const ORDER_TONE: Record<PortalTokenOrder["status"], "success" | "warning" | "danger" | "neutral"> = {
  completed: "success",
  manual: "success",
  pending: "warning",
  failed: "danger",
  expired: "neutral",
  cancelled: "neutral",
};

/** paid_at arrives as a zero time until the order is paid. */
export function paidAtLabel(v?: string | null): string {
  if (!v || new Date(v).getFullYear() < 2000) return "-";
  return formatDateTime(v);
}

/**
 * Discount of a tokens package against the per-token price of the smallest
 * tokens package; 0 for that package itself and for days packages.
 */
export function discountPct(p: TokenPackageOffer, base?: TokenPackageOffer): number {
  if (p.kind !== "tokens" || !base || p.id === base.id || p.tokens <= 0 || base.tokens <= 0) return 0;
  const pct = Math.round((1 - p.price_idr / p.tokens / (base.price_idr / base.tokens)) * 100);
  return pct > 0 ? pct : 0;
}

/**
 * Token packages are bought by a portal user with a credit key, so the token
 * pages render their content only once that key exists.
 */
export function RequireCreditKey({ title, children }: { title: string; children: ReactNode }) {
  const { data, isLoading } = useQuery({ queryKey: ["portal-status"], queryFn: fetchPortalStatus, retry: false });
  // The key page sends the user back here, with the chosen package, once they
  // have a key.
  const { pathname, search } = useLocation();

  if (isLoading) return <Spinner />;
  if (!data) return <LoadError message="Failed to load portal status" />;
  if (!data.has_key) {
    return (
      <div className="tk-page">
        <PageHeader title={title} />
        <Empty
          title="No API key yet"
          hint="Create an API key before you buy a token package."
          action={
            <Link to={portal("/key")} state={{ returnTo: pathname + search }} className={LINK_BUTTON}>
              Create an API key
            </Link>
          }
        />
      </div>
    );
  }
  return <>{children}</>;
}

/** The models a token key may call, as a list like the one on /token-pack. */
export function AllowedModelsCard({ models }: { models: string[] }) {
  if (models.length === 0) return null;
  return (
    <PanelCard title="Models" subtitle="The token key only works with these models">
      <ul className="divide-y divide-line border-t border-line">
        {models.map((m) => {
          const maker = vendorOf({ name: m }).id;
          return (
            <li key={m} className="flex min-h-14 items-center gap-3 px-4 py-2.5 lg:px-6">
              {/* Without a known maker, the icon falls back to the model's initials. */}
              <ProviderIcon provider={maker === "other" ? m : maker} className="h-8 w-8" />
              <span className="min-w-0 font-mono text-[14px] text-fg [overflow-wrap:anywhere]">{m}</span>
            </li>
          );
        })}
      </ul>
    </PanelCard>
  );
}
