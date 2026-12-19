import { usePublicCopy } from "../../lib/publicLanguage";
import { TkLabel } from "./TkLabel";

/**
 * The landing's live figures in one ruled row. A value is null until it is
 * known. Phones stack the figures, label left and value right.
 */
export function StatusBar({ figures }: { figures: { label: string; value: number | null }[] }) {
  const { t, count: fmtCount } = usePublicCopy();
  const live = figures.some((figure) => figure.value !== null);
  return (
    <section aria-label={t("Statistik layanan", "Service statistics")} className="tk-row lg:grid lg:grid-cols-[var(--tk-rail)_minmax(0,1fr)]">
      <div className="flex items-center justify-between gap-3 px-4 py-4 lg:px-6">
        <TkLabel>status</TkLabel>
        <span className="inline-flex items-center gap-2 text-[12px] text-[var(--muted)]" title={t("Diperbarui otomatis. Total request dan token sepanjang waktu.", "Updates automatically. Lifetime request and token totals.")}>
          {live ? (
            <>
              <span className="h-1.5 w-1.5 rounded-full bg-[var(--ok)]" aria-hidden="true" />
              {t("live", "live")}
            </>
          ) : (
            t("belum tersedia", "unavailable")
          )}
        </span>
      </div>
      <dl className="grid border-t border-[var(--line)] sm:grid-cols-[1fr_1.4fr_1fr] lg:border-l lg:border-t-0">
        {figures.map(({ label, value }) => (
          <div
            key={label}
            className="flex min-w-0 items-baseline justify-between gap-3 border-t border-[var(--line)] px-4 py-4 first:border-t-0 sm:border-l sm:border-t-0 sm:first:border-l-0 lg:px-6 lg:py-5"
          >
            <dt className="text-[13px] text-[var(--muted)]">{label}</dt>
            <dd className="tk-display text-[18px] tabular-nums text-[var(--ink)]">{value === null ? "-" : fmtCount(value)}</dd>
          </div>
        ))}
      </dl>
    </section>
  );
}
