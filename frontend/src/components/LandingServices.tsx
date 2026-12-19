// What the landing sells: PAYG and token packages side by side, then 9router
// hosting while SHOW_HOSTING is on. Package and hosting details come from the
// same endpoints as their own pages; while one is missing, its text stays general.

import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  fetchPublicHosting, fetchTokenCatalog, type PublicHosting, type PublicModel,
} from "../lib/publicApi";
import { usePublicCopy } from "../lib/publicLanguage";
import { bestDiscount } from "../lib/modelDiscount";
import { SHOW_HOSTING } from "../lib/publicFlags";
import { TkHeading, TkSection } from "./tk/TkSection";
import { FOCUS, PRIMARY, SECONDARY } from "./tk/styles";

// The smallest PAYG top-up, as in /ketentuan#saldo.
const MIN_TOPUP_IDR = 10_000;

/** "15 hari", or "15 sampai 25 hari" when packages differ. */
function daysRange(days: number[], t: ReturnType<typeof usePublicCopy>["t"]): string {
  const min = Math.min(...days);
  const max = Math.max(...days);
  return min === max ? t(`${min} hari`, `${min} ${min === 1 ? "day" : "days"}`) : t(`${min}–${max} hari`, `${min}–${max} days`);
}

/** One service. From 768px its parts share rows with the one beside it. */
function Service({
  title,
  intro,
  from,
  facts,
  children,
}: {
  title: string;
  intro: string;
  from: string | null;
  facts: { label: string; value: string }[];
  children: ReactNode;
}) {
  const { t } = usePublicCopy();
  return (
    <article className="flex flex-col gap-5 bg-[var(--bg)] px-4 py-6 md:row-span-4 md:grid md:grid-rows-subgrid lg:px-6">
      <div>
        <h3 className="tk-display text-[18px] text-[var(--ink)]">{title}</h3>
        <p className="mt-2 text-[14px] leading-relaxed text-[var(--muted)]">{intro}</p>
      </div>
      <p className="text-[13px] text-[var(--muted)]">
        {from ? t("Mulai dari", "From") : t("Harga", "Pricing")}
        <span className="tk-display mt-1 block text-[26px] leading-tight tabular-nums text-[var(--ink)]">{from ?? t("Lihat paket", "View packages")}</span>
      </p>
      <dl className="text-[13px]">
        {facts.map((fact) => (
          <div key={fact.label} className="flex justify-between gap-4 border-t border-[var(--line)] py-2.5">
            <dt className="shrink-0 text-[var(--muted)]">{fact.label}</dt>
            <dd className="text-right tabular-nums text-[var(--ink)]">{fact.value}</dd>
          </div>
        ))}
      </dl>
      <div className="grid content-start gap-2">{children}</div>
    </article>
  );
}

function OtherService({
  title,
  status,
  href,
  action,
  children,
}: {
  title: string;
  status: { on: boolean; text: string } | null;
  href: string;
  action: string;
  children: ReactNode;
}) {
  return (
    <div className="grid gap-4 border-t border-[var(--line)] px-4 py-5 sm:grid-cols-[minmax(0,1fr)_176px] sm:items-center lg:px-6">
      <div>
        <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1">
          <h3 className="text-[14px] font-semibold text-[var(--ink)]">{title}</h3>
          {status && (
            <p className="inline-flex items-center gap-2 text-[13px] text-[var(--muted)]">
              <span className={`h-1.5 w-1.5 rounded-full ${status.on ? "bg-[var(--ok)]" : "bg-[var(--muted)]"}`} aria-hidden="true" />
              {status.text}
            </p>
          )}
        </div>
        <p className="mt-1 text-[14px] leading-relaxed text-[var(--muted)]">{children}</p>
      </div>
      <a href={href} className={SECONDARY}>{action}</a>
    </div>
  );
}

function hostingStatus(data: PublicHosting | undefined, t: ReturnType<typeof usePublicCopy>["t"]) {
  if (!data) return null;
  if (!data.enabled || data.regions.length === 0) return { on: false, text: t("Pemesanan ditutup", "Orders closed") };
  return data.regions.some((r) => !r.sold_out) ? { on: true, text: t("Tersedia", "Available") } : { on: false, text: t("Stok habis", "Sold out") };
}

/** `models` are the PAYG models that can be called now; empty until known. */
export function LandingServices({ models }: { models: PublicModel[] }) {
  const { t, count: fmtCount, idr: formatIDR } = usePublicCopy();
  const discount = bestDiscount(models);
  const tokens = useQuery({ queryKey: ["public-token-packages"], queryFn: fetchTokenCatalog, staleTime: 60_000, retry: 1 });
  const hosting = useQuery({
    queryKey: ["public-hosting"],
    queryFn: fetchPublicHosting,
    staleTime: 60_000,
    retry: 1,
    enabled: SHOW_HOSTING,
  });

  const packages = (tokens.data?.packages ?? []).filter((p) => p.kind === "tokens" && p.tokens > 0);
  // Families decide what a token key may call; count each model once.
  const tokenModels = new Set((tokens.data?.packages ?? []).flatMap((p) => p.family?.models ?? [])).size;
  const regions = hosting.data?.regions ?? [];

  return (
    <TkSection id="layanan" label={t("layanan", "pricing")} flush>
      <div className="px-4 pb-6 lg:px-6 lg:pt-8">
        <TkHeading title={t("Cara bayar yang sesuai kebutuhanmu", "Choose how you pay")}>
          {t("Pakai AI sesekali atau setiap hari? Pilih PAYG untuk fleksibilitas, paket token untuk anggaran yang pasti, atau gunakan keduanya dengan API key terpisah.", "Experimenting or building every day? Choose flexible PAYG, predictable prepaid tokens, or use both with separate API keys.")}
        </TkHeading>
      </div>
      <div className="grid gap-px border-t border-[var(--line)] bg-[var(--line)] md:grid-cols-2">
        <Service
          title="Pay-as-you-go (PAYG)"
          intro={t("Satu saldo untuk menjajal berbagai model. Bayar hanya untuk token yang kamu gunakan, tanpa komitmen bulanan.", "One balance for a range of models. Pay only for the tokens you use, with no monthly commitment.")}
          from={formatIDR(MIN_TOPUP_IDR)}
          facts={[
            { label: t("Pembayaran", "Payment"), value: t("Top up lewat QRIS", "Top up via QRIS") },
            { label: t("Harga", "Price"), value: discount > 0 ? t(`Hemat hingga ${discount}%*`, `Save up to ${discount}%*`) : t("Mengikuti pasar", "Market-based rates") },
            { label: t("Model", "Models"), value: models.length > 0 ? t(`${fmtCount(models.length)} model`, `${fmtCount(models.length)} ${models.length === 1 ? "model" : "models"}`) : t("Lihat katalog", "Browse catalog") },
            { label: t("Masa aktif", "Validity"), value: t("Selama akun aktif", "While account is active") },
          ]}
        >
          <a href="/portal" className={PRIMARY}>{t("Buat API key", "Get your API key")}</a>
          <a
            href="/model"
            className={`flex min-h-11 items-center justify-center text-[14px] text-[var(--ink)] underline underline-offset-4 hover:opacity-80 active:opacity-60 ${FOCUS}`}
          >
            {t("Lihat model & harga", "Explore models & rates")}
          </a>
        </Service>
        <Service
          title={t("Paket Token AI", "Prepaid Tokens")}
          intro={t("Sudah punya model favorit? Beli kuota token dengan harga tetap untuk kebutuhan coding dan penggunaan rutin.", "Know which models you need? Buy a set token allowance upfront and plan your regular workload with a predictable budget.")}
          from={packages.length > 0 ? formatIDR(Math.min(...packages.map((p) => p.price_idr))) : null}
          facts={[
            { label: t("Pembayaran", "Payment"), value: tokens.data && !tokens.data.on_sale ? t("Belum dibuka", "Sales closed") : t("Sekali bayar per paket", "One-time payment") },
            { label: t("Harga", "Price"), value: t("Harga tetap per paket", "Fixed per package") },
            { label: t("Model", "Models"), value: tokenModels > 0 ? t(`${fmtCount(tokenModels)} model`, `${fmtCount(tokenModels)} ${tokenModels === 1 ? "model" : "models"}`) : t("Lihat paket", "View packages") },
            {
              label: t("Masa aktif", "Validity"),
              value: packages.length > 0 ? t(`${daysRange(packages.map((p) => p.days), t)}, lalu sisa hangus`, `${daysRange(packages.map((p) => p.days), t)}; unused tokens expire`) : t("Sesuai paket", "Varies by package"),
            },
          ]}
        >
          <a href="/token-pack" className={SECONDARY}>{t("Pilih paket token", "Explore token packages")}</a>
        </Service>
      </div>
      {discount > 0 && (
        <p className="border-t border-[var(--line)] px-4 py-3 text-[12px] leading-relaxed text-[var(--muted)] lg:px-6">
          {t("* Dibanding harga resmi model. Besaran diskon bergantung pada model dan penawaran yang tersedia saat request.", "* Compared with official model rates. Actual savings depend on the model and offers available at the time of the request.")}
        </p>
      )}
      {SHOW_HOSTING && (
        <OtherService title="Hosting 9router" status={hostingStatus(hosting.data, t)} href="/9router" action={t("Lihat hosting", "Explore hosting")}>
          {t("1 container 9router dengan subdomain HTTPS", "One 9router container with an HTTPS subdomain")}
          {regions.length > 0 &&
            t(`, mulai dari ${formatIDR(Math.min(...regions.map((r) => r.price_idr)))} per ${hosting.data?.period_days || 30} hari`, `, from ${formatIDR(Math.min(...regions.map((r) => r.price_idr)))} per ${hosting.data?.period_days || 30} days`)}
          .
        </OtherService>
      )}
    </TkSection>
  );
}
