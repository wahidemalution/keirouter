// Market detail popup for one live-priced model on the public catalog.
// Styled with `.landing-root` tokens only, so it is portalled into that root
// (not <body>) to keep the theme variables. Focus handling follows the admin
// Modal in components/ui: close button first, Tab trapped, focus returned.

import { useEffect, useId, useRef, useState, type RefObject } from "react";
import { createPortal } from "react-dom";
import { useQuery } from "@tanstack/react-query";
import { TkLoader } from "./tk/TkSpinner";
import { AsciiBar } from "./tk/AsciiCharts";
import { fetchPublicModelDetail, type PublicModelDetail } from "../lib/publicApi";
import { agoLabel, detailState, noOffersText, fmtLatency, fmtPct, fmtPricePair, fmtTps } from "../lib/modelDetail";
import { usePublicCopy } from "../lib/publicLanguage";

const FOCUS = "focus:outline-none focus-visible:ring-2 focus-visible:ring-[var(--green)]";

const FOCUSABLE = [
  "button:not([disabled])",
  "[href]",
  "input:not([disabled])",
  "[tabindex]:not([tabindex='-1'])",
].join(",");

export function ModelDetailDialog({
  model,
  open,
  onClose,
  returnFocusRef,
}: {
  model: string;
  open: boolean;
  onClose: () => void;
  returnFocusRef: RefObject<HTMLElement | null>;
}) {
  const { t, locale, count: fmtCount } = usePublicCopy();
  const dialogRef = useRef<HTMLDivElement>(null);
  const closeRef = useRef<HTMLButtonElement>(null);
  const onCloseRef = useRef(onClose);
  const titleId = useId();
  const [now, setNow] = useState(() => Date.now());

  const query = useQuery({
    queryKey: ["public-model-detail", model],
    queryFn: () => fetchPublicModelDetail(model),
    enabled: open,
    staleTime: 30_000,
    retry: false,
  });

  useEffect(() => {
    onCloseRef.current = onClose;
  }, [onClose]);

  // A refetch after an error goes back to "pending" in TanStack v5; keep the
  // error block (and its focused retry button) up until data arrives.
  const showError = query.data === undefined && query.errorUpdateCount > 0;
  // The retry button unmounts when data arrives; keep focus inside the dialog.
  const hadError = useRef(false);
  useEffect(() => {
    if (hadError.current && !showError && dialogRef.current?.contains(document.activeElement) === false) {
      closeRef.current?.focus();
    }
    hadError.current = showError;
  }, [showError]);

  // Keeps "Diperbarui N detik lalu" honest while the popup stays open.
  useEffect(() => {
    if (!open) return;
    const id = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(id);
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const dialog = dialogRef.current;
    const returnTo = returnFocusRef.current;
    const prevOverflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    closeRef.current?.focus();

    const focusables = () => Array.from(dialog?.querySelectorAll<HTMLElement>(FOCUSABLE) ?? []);
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        onCloseRef.current();
        return;
      }
      if (e.key !== "Tab" || !dialog) return;
      const items = focusables();
      if (items.length === 0) {
        e.preventDefault();
        return;
      }
      const first = items[0];
      const last = items[items.length - 1];
      const active = document.activeElement;
      if (e.shiftKey && (active === first || !dialog.contains(active))) {
        e.preventDefault();
        last.focus();
      } else if (!e.shiftKey && (active === last || !dialog.contains(active))) {
        e.preventDefault();
        first.focus();
      }
    };
    const onFocusIn = (e: FocusEvent) => {
      if (dialog && e.target instanceof Node && !dialog.contains(e.target)) closeRef.current?.focus();
    };
    document.addEventListener("keydown", onKey);
    document.addEventListener("focusin", onFocusIn);
    return () => {
      document.removeEventListener("keydown", onKey);
      document.removeEventListener("focusin", onFocusIn);
      document.body.style.overflow = prevOverflow;
      if (returnTo?.isConnected) returnTo.focus();
    };
  }, [open, returnFocusRef]);

  if (!open) return null;

  const root = returnFocusRef.current?.closest(".landing-root") ?? document.body;
  const data = query.data;
  const updated = data ? agoLabel(data.as_of ?? data.performance?.as_of ?? null, now, locale) : null;

  return createPortal(
    <div
      className="fixed inset-0 z-50 flex items-end justify-center bg-black/70 sm:items-center sm:p-4"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        ref={dialogRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        className="flex max-h-[90dvh] w-full flex-col border border-[var(--line-strong)] bg-[var(--bg)] text-[var(--ink)] shadow-[0_24px_80px_-24px_rgba(0,0,0,0.6)] sm:max-w-2xl"
      >
        <div className="flex items-center justify-between border-b border-[var(--line)] pl-4 sm:pl-6">
          <span className="font-mono text-[12px] text-[var(--muted)]">$ detail</span>
          <button
            ref={closeRef}
            type="button"
            onClick={onClose}
            aria-label={t("Tutup", "Close")}
            title={t("Tutup (Esc)", "Close (Esc)")}
            className={`min-h-11 whitespace-pre px-4 font-mono text-[13px] text-[var(--muted)] transition-colors hover:bg-[var(--ink)] hover:text-[var(--bg)] active:opacity-80 sm:px-6 ${FOCUS}`}
          >
            [ esc ]
          </button>
        </div>
        <div className="border-b border-[var(--line)] px-4 py-4 sm:px-6">
          <h2 id={titleId} className="tk-display break-words text-[20px] leading-tight">
            {model}
          </h2>
          <p className="mt-1 min-h-[18px] font-mono text-[12px] text-[var(--muted)]">
            {[updated, query.data ? t(`${fmtCount(query.data.requests_24h)} request / 24 jam`, `${fmtCount(query.data.requests_24h)} requests / 24h`) : null].filter(Boolean).join(" · ")}
          </p>
        </div>
        <div className="overflow-y-auto overscroll-contain pb-[env(safe-area-inset-bottom)]">
          {query.data === null ? (
            <Notice>{t("Detail belum tersedia untuk model ini.", "Details aren't available for this model yet.")}</Notice>
          ) : query.data !== undefined ? (
            <DetailBody data={query.data} />
          ) : !showError ? (
            <DetailSkeleton />
          ) : (
            <div className="m-4 flex flex-wrap items-center justify-between gap-3 border border-[var(--line)] px-3 py-2 sm:m-6" role="alert">
              <p className="text-[13px] text-[var(--ink)]">{t("Detail model gagal dimuat.", "We couldn't load model details.")}</p>
              <button
                type="button"
                onClick={() => {
                  if (!query.isFetching) void query.refetch();
                }}
                aria-disabled={query.isFetching}
                className={`min-h-[44px] border border-[var(--line)] bg-[var(--paper)] px-4 font-mono text-[13px] text-[var(--ink)] transition-colors hover:border-[var(--line-strong)] aria-disabled:opacity-60 ${FOCUS}`}
              >
                {query.isFetching ? t("Memuat…", "Loading…") : t("Coba lagi", "Try again")}
              </button>
            </div>
          )}
        </div>
      </div>
    </div>,
    root,
  );
}

function DetailSkeleton() {
  const { t } = usePublicCopy();
  return (
    <div aria-busy="true" className="grid min-h-[320px] place-items-center">
      <TkLoader label={t("Memuat detail model", "Loading model details")} />
    </div>
  );
}

function Notice({ children }: { children: string }) {
  return (
    <p className="m-4 border border-dashed border-[var(--line-strong)] px-3 py-4 text-center text-[13px] text-[var(--muted)] sm:m-6">
      {children}
    </p>
  );
}

function DetailBody({ data }: { data: PublicModelDetail }) {
  const { t, locale, count: fmtCount, rate: fmtRate } = usePublicCopy();
  const state = detailState(data);
  const best = data.best;
  const routes = data.performance?.routes ?? [];
  const median = state === "ok" && data.median_discount_pct != null
    ? `median ${fmtPct(data.median_discount_pct, locale)}${data.offer_count != null ? t(` dari ${fmtCount(data.offer_count)} penawaran`, ` across ${fmtCount(data.offer_count)} offers`) : ""}`
    : null;

  return (
    <>
      {state === "unavailable" || best == null ? (
        <Notice>{t("Data pasar sedang tidak tersedia", "Market data is currently unavailable")}</Notice>
      ) : state === "no-offers" ? (
        <Notice>{noOffersText(data, locale)}</Notice>
      ) : (
        <div className="grid grid-cols-1 border-b border-[var(--line)] sm:grid-cols-2">
          <div className="px-4 py-5 sm:px-6">
            <p className="font-mono text-[12px] text-[var(--muted)]">{t("hemat hingga", "save up to")}</p>
            <p className="tk-display mt-1 text-[40px] leading-none tabular-nums">
              {best.discount_pct != null ? t(`${fmtPct(best.discount_pct, locale)}`, `${fmtPct(best.discount_pct, locale)} off`) : "-"}
            </p>
            {median && <p className="mt-2 font-mono text-[12px] text-[var(--muted)]">{median}</p>}
          </div>
          <div className="border-t border-[var(--line)] px-4 py-5 sm:border-l sm:border-t-0 sm:px-6">
            <p className="font-mono text-[12px] text-[var(--muted)]">{t("mulai dari, per 1M token", "from, per 1M tokens")}</p>
            <dl className="mt-2 grid grid-cols-[auto_1fr] items-baseline gap-x-4 gap-y-1 font-mono tabular-nums">
              <dt className="text-[12px] text-[var(--muted)]">input</dt>
              <dd className="text-right text-[16px]">{fmtRate(best.input_per_m)}</dd>
              <dt className="text-[12px] text-[var(--muted)]">output</dt>
              <dd className="text-right text-[16px]">{fmtRate(best.output_per_m)}</dd>
            </dl>
          </div>
        </div>
      )}
      {routes.length > 0 && <ProviderList routes={routes} />}
    </>
  );
}

type Route = NonNullable<PublicModelDetail["performance"]>["routes"][number];

// One ruled row per provider, cheapest first. The block bar under each row,
// in the theme accent like the portal's bars, is the share of the official
// price the customer saves there.
function ProviderList({ routes }: { routes: Route[] }) {
  const { t } = usePublicCopy();
  const titleId = useId();
  const cheapest = routes.findIndex((r) => r.input_per_m != null);
  return (
    <section aria-labelledby={titleId} className="pb-2">
      <div className="flex items-baseline justify-between px-4 pb-2 pt-5 sm:px-6">
        <h3 id={titleId} className="font-mono text-[12px] text-[var(--muted)]">
          $ provider · {routes.length}
        </h3>
        <p className="font-mono text-[11px] text-[var(--muted)]">{t("harga per 1M · performa 24 jam", "rates per 1M · 24h performance")}</p>
      </div>
      <ol>
        {routes.map((r, i) => (
          <ProviderRow key={`${r.name}-${i}`} route={r} n={i + 1} cheapest={i === cheapest && routes.length > 1} />
        ))}
      </ol>
    </section>
  );
}

function ProviderRow({ route: r, n, cheapest }: { route: Route; n: number; cheapest: boolean }) {
  const { t, locale } = usePublicCopy();
  const perf = [
    r.p50_latency_ms != null ? `p50 ${fmtLatency(r.p50_latency_ms, locale)}` : null,
    r.p95_latency_ms != null ? `p95 ${fmtLatency(r.p95_latency_ms, locale)}` : null,
    r.tokens_per_sec != null ? fmtTps(r.tokens_per_sec, locale) : null,
  ].filter(Boolean);
  const saved = Math.min(100, Math.max(0, r.discount_pct ?? 0));
  return (
    <li className="border-t border-[var(--line)] px-4 py-3 sm:px-6">
      {/* Phones: name and discount on one line, the price below. Wider:
          all on one line. */}
      <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1">
        <span aria-hidden="true" className="w-5 font-mono text-[12px] text-[var(--muted)]">{String(n).padStart(2, "0")}</span>
        <span className="min-w-0 flex-1 text-[14px] font-medium">
          {r.name}
          {cheapest && <span className="ml-2 whitespace-nowrap font-mono text-[11px] font-normal text-[var(--muted)]">[ {t("termurah", "lowest price")} ]</span>}
        </span>
        <span className="order-last w-full pl-9 font-mono text-[13px] tabular-nums sm:order-none sm:w-auto sm:pl-0">{fmtPricePair(r.input_per_m, r.output_per_m, locale)}</span>
        <span className="w-12 text-right font-mono text-[13px] tabular-nums">{fmtPct(r.discount_pct, locale)}</span>
      </div>
      {r.discount_pct != null && (
        <AsciiBar pct={saved} color="text-[var(--green)]" fill="bg-[var(--bg)]" className="ml-9 mt-2" />
      )}
      {perf.length > 0 && <p className="ml-9 mt-1.5 font-mono text-[11.5px] text-[var(--muted)]">{perf.join(" · ")}</p>}
    </li>
  );
}
