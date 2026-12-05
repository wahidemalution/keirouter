// What the landing sells: PAYG and token packages side by side, then 9router
// hosting while SHOW_HOSTING is on. Package and hosting details come from the
// same endpoints as their own pages; while one is missing, its text stays general.

import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import {
  fetchPublicHosting, fetchTokenCatalog, type PublicHosting, type PublicModel,
} from "../lib/publicApi";
import { fmtCount } from "../lib/format";
import { bestDiscount } from "../lib/modelDiscount";
import { SHOW_HOSTING } from "../lib/publicFlags";
import { TkHeading, TkSection } from "./tk/TkSection";
import { FOCUS, PRIMARY, SECONDARY } from "./tk/styles";

// The smallest PAYG top-up, as in /ketentuan#saldo.
const MIN_TOPUP_IDR = 10_000;

const formatIDR = (n: number) => `Rp${fmtCount(n)}`;

/** "15 hari", or "15 sampai 25 hari" when packages differ. */
function daysRange(days: number[]): string {
  const min = Math.min(...days);
  const max = Math.max(...days);
  return min === max ? `${min} hari` : `${min} sampai ${max} hari`;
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
  return (
    <article className="flex flex-col gap-5 bg-[var(--bg)] px-4 py-6 md:row-span-4 md:grid md:grid-rows-subgrid lg:px-6">
      <div>
        <h3 className="tk-display text-[18px] text-[var(--ink)]">{title}</h3>
        <p className="mt-2 text-[14px] leading-relaxed text-[var(--muted)]">{intro}</p>
      </div>
      <p className="text-[13px] text-[var(--muted)]">
        {from ? "Mulai dari" : "Harga"}
        <span className="tk-display mt-1 block text-[26px] leading-tight tabular-nums text-[var(--ink)]">{from ?? "Lihat paket"}</span>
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

function hostingStatus(data: PublicHosting | undefined) {
  if (!data) return null;
  if (!data.enabled || data.regions.length === 0) return { on: false, text: "Pemesanan ditutup" };
  return data.regions.some((r) => !r.sold_out) ? { on: true, text: "Tersedia" } : { on: false, text: "Stok habis" };
}

/** `models` are the PAYG models that can be called now; empty until known. */
export function LandingServices({ models }: { models: PublicModel[] }) {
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
    <TkSection id="layanan" label="layanan" flush>
      <div className="px-4 pb-6 lg:px-6 lg:pt-8">
        <TkHeading title="PAYG atau paket token">
          Pilih sesuai cara kamu memakai AI. Masing-masing punya key sendiri, dan kamu bisa memakai keduanya.
        </TkHeading>
      </div>
      <div className="grid gap-px border-t border-[var(--line)] bg-[var(--line)] md:grid-cols-2">
        <Service
          title="PAYG"
          intro="Isi saldo, lalu bayar sesuai token yang dipakai. Cocok untuk mencoba banyak model atau pemakaian yang tidak menentu."
          from={formatIDR(MIN_TOPUP_IDR)}
          facts={[
            { label: "Pembayaran", value: "Isi saldo lewat QRIS" },
            { label: "Harga", value: discount > 0 ? `Diskon hingga ${discount}%*` : "Mengikuti pasar" },
            { label: "Model", value: models.length > 0 ? `${fmtCount(models.length)} model` : "Lihat katalog" },
            { label: "Masa aktif", value: "Selama akun aktif" },
          ]}
        >
          <a href="/portal" className={PRIMARY}>Buat API key</a>
          <a
            href="/model"
            className={`flex min-h-11 items-center justify-center text-[14px] text-[var(--ink)] underline underline-offset-4 hover:opacity-80 active:opacity-60 ${FOCUS}`}
          >
            Lihat model &amp; harga
          </a>
        </Service>
        <Service
          title="Token AI Frontier"
          intro="Beli sejumlah token di depan untuk model tertentu. Cocok untuk pemakaian rutin dengan biaya yang sudah pasti."
          from={packages.length > 0 ? formatIDR(Math.min(...packages.map((p) => p.price_idr))) : null}
          facts={[
            { label: "Pembayaran", value: tokens.data && !tokens.data.on_sale ? "Belum dibuka" : "Sekali bayar per paket" },
            { label: "Harga", value: "Tertera di tiap paket" },
            { label: "Model", value: tokenModels > 0 ? `${fmtCount(tokenModels)} model` : "Lihat paket" },
            {
              label: "Masa aktif",
              value: packages.length > 0 ? `${daysRange(packages.map((p) => p.days))}, lalu sisa hangus` : "Sesuai paket",
            },
          ]}
        >
          <a href="/token-pack" className={SECONDARY}>Lihat paket token</a>
        </Service>
      </div>
      {discount > 0 && (
        <p className="border-t border-[var(--line)] px-4 py-3 text-[12px] leading-relaxed text-[var(--muted)] lg:px-6">
          * Dari harga resmi. Tidak semua model atau request mendapat diskon sebesar ini.
        </p>
      )}
      {SHOW_HOSTING && (
        <OtherService title="Hosting 9router" status={hostingStatus(hosting.data)} href="/9router" action="Lihat hosting">
          1 container 9router dengan subdomain HTTPS
          {regions.length > 0 &&
            `, mulai dari ${formatIDR(Math.min(...regions.map((r) => r.price_idr)))} per ${hosting.data?.period_days || 30} hari`}
          .
        </OtherService>
      )}
    </TkSection>
  );
}
