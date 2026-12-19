import { getPublicLanguage, publicCopy } from "../../lib/publicLanguage";
import { copy, usePublicLanguage } from "../../lib/portalCopy";
import { useEffect, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link, useLocation } from "react-router-dom";
import { fetchPortalStatus, PortalAPIError, type PaymentOrder, type TokenPackageOffer } from "../../lib/api";
import { nextCursors, prevCursors, tokenErrorInfo, type TokenErrorInfo } from "../../lib/tokenKeys";
import { portal } from "../../lib/portalRoutes";
import { Button, Modal, ModalFooter } from "../../components/ui";
import { Empty, IdField, LoadError, PageHeader, TEXT_LINK, formatDateTime, Spinner } from "./components";

export const TOKEN_STATUS_QK = ["portal-token-status"] as const;
export const TOKEN_PACKAGES_QK = ["portal-token-packages"] as const;
export const TOKEN_ORDERS_QK = ["portal-token-orders"] as const;
export const TOKEN_KEYS_QK = ["portal-token-keys"] as const;
export const MANAGEMENT_KEYS_QK = ["portal-management-keys"] as const;

/** Primary-button look for a router link. */
export const LINK_BUTTON =
  "inline-flex min-h-11 items-center justify-center gap-2 border border-transparent bg-action px-5 py-2 text-[14px] font-semibold text-action-fg transition-colors hover:bg-action-hover active:opacity-75 focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500 focus-visible:ring-offset-2 focus-visible:ring-offset-canvas [&_svg]:size-4 [&_svg]:shrink-0";

export function formatDate(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "-";
  return new Intl.DateTimeFormat(copy("id-ID", "en-GB"), { day: "numeric", month: "short", year: "numeric" }).format(d);
}

export function formatIDR(n: number): string {
  return publicCopy(getPublicLanguage()).idr(n);
}

export const ORDER_TONE: Record<PaymentOrder["status"], "success" | "warning" | "danger" | "neutral"> = {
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
  usePublicLanguage();
  const { data, isLoading } = useQuery({ queryKey: ["portal-status"], queryFn: fetchPortalStatus, retry: false });
  // The key page sends the user back here, with the chosen package, once they
  // have a key.
  const { pathname, search } = useLocation();

  if (isLoading) return <Spinner />;
  if (!data) return <LoadError message={copy("Gagal memuat status portal", "Failed to load portal status")} />;
  if (!data.has_key) {
    return (
      <div className="tk-page">
        <PageHeader title={title} />
        <Empty
          title={copy("Belum punya API key", "No API key yet")}
          hint={copy("Buat API key sebelum membeli Paket Token.", "Create an API key before you buy a token package.")}
          action={
            <Link to={portal("/key")} state={{ returnTo: pathname + search }} className={LINK_BUTTON}>
              {copy("Buat API key", "Create an API key")}</Link>
          }
        />
      </div>
    );
  }
  return <>{children}</>;
}

/** The value once it has stopped changing for ms, for search boxes that query the server. */
export function useDebounced<T>(value: T, ms = 300): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return v;
}

/**
 * Pages of a cursor list. A new resetKey (such as a new search) starts again
 * at page 1.
 */
export function useCursorStack(resetKey: string) {
  const [state, setState] = useState({ key: resetKey, cursors: [""] });
  const cursors = state.key === resetKey ? state.cursors : [""];
  return {
    cursor: cursors[cursors.length - 1],
    page: cursors.length,
    next: (c: string) => setState({ key: resetKey, cursors: nextCursors(cursors, c) }),
    prev: () => setState({ key: resetKey, cursors: prevCursors(cursors) }),
  };
}

/** Plain words for a refused token request. */
export function errorInfo(e: unknown, minGatewayIDR?: string): TokenErrorInfo {
  const code = e instanceof PortalAPIError ? e.code : undefined;
  return tokenErrorInfo(code, e instanceof Error ? e.message : "", minGatewayIDR, getPublicLanguage());
}

/** A refused request, with a link to what fixes it. */
export function ErrorNote({ info }: { info: TokenErrorInfo }) {
  usePublicLanguage();
  return (
    <p role="alert" className="border-b border-line bg-warn/10 px-4 py-3 text-[13px] leading-relaxed text-fg lg:px-6">
      {info.message}
      {info.action === "topup" && (
        <>
          {" "}
          <Link to={portal("/topup")} className={TEXT_LINK}>{copy("Isi saldo", "Go to Topup")}</Link>
        </>
      )}
      {info.action === "orders" && (
        <>
          {" "}
          <Link to={portal("/token/orders")} className={TEXT_LINK}>{copy("Lihat pesanan", "Check your orders")}</Link>
        </>
      )}
      {info.action === "keys" && (
        <>
          {" "}
          <Link to={portal("/token")} className={TEXT_LINK}>{copy("Buka key token", "Open your token keys")}</Link>
        </>
      )}
    </p>
  );
}

/** A key's plaintext right after it was made or rotated, with copy. */
export function KeyShownModal({ title, value, note, onClose }: { title: string; value: string; note: string; onClose: () => void }) {
  usePublicLanguage();
  // Only the button closes it, so a stray click or Escape cannot lose the key.
  return (
    <Modal open onClose={onClose} title={title} dismissible={false}>
      <div className="space-y-3 px-5 py-4">
        <IdField value={value} />
        <p className="text-[13px] leading-relaxed text-fg-muted">{note}</p>
      </div>
      <ModalFooter>
        <Button type="button" onClick={onClose} data-modal-autofocus>{copy("Sudah saya salin", "I have copied it")}</Button>
      </ModalFooter>
    </Modal>
  );
}

export function paymentStatus(status: string): string {
  const labels: Record<string, [string, string]> = {
    completed: ["Berhasil", "Completed"], manual: ["Manual", "Manual"],
    pending: ["Menunggu pembayaran", "Pending"], failed: ["Gagal", "Failed"],
    expired: ["Kedaluwarsa", "Expired"], cancelled: ["Dibatalkan", "Cancelled"],
  };
  return labels[status] ? copy(...labels[status]) : status;
}
