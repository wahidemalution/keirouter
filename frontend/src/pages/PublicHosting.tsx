// Hosting 9router landing at `/9router`. Shows each region's price
// and live stock from /v1/public/hosting; "Pesan" sends the visitor to the
// portal hosting page with the region preselected. A sold-out region (or
// closed ordering) cannot be ordered.

import { useQuery } from "@tanstack/react-query";
import { PublicLayout, TELEGRAM_URL } from "../components/PublicLayout";
import { NINE_ROUTER } from "../components/tk/heroLetters";
import { dogs } from "../components/tk/heroScenes";
import { PageHero } from "../components/tk/PageHero";
import { TkHeading, TkIntro, TkSection, TkSteps } from "../components/tk/TkSection";
import { TkLoader } from "../components/tk/TkSpinner";
import { DISABLED, FOCUS, PRIMARY, SECONDARY } from "../components/tk/styles";
import { fetchPublicHosting, type PublicHostingRegion } from "../lib/publicApi";

function formatIDR(n: number): string {
  return new Intl.NumberFormat("id-ID", { style: "currency", currency: "IDR", maximumFractionDigits: 0 }).format(n);
}

function stockLabel(r: PublicHostingRegion, open: boolean): string {
  if (!open) return "Pemesanan ditutup";
  if (r.sold_out) return "Stok habis";
  if (r.stock < 0) return "Tersedia";
  return `Sisa ${r.stock} slot`;
}

const STEPS = [
  { title: "Pilih region", body: "Pilih negara server. Harga tiap negara bisa berbeda." },
  { title: "Bayar dengan QRIS", body: "Masuk dengan Google, lalu bayar dari aplikasi bank atau e-wallet." },
  { title: "Tunggu instance dibuat", body: "Paling lambat 1x24 jam di hari kerja. Alamat dan password muncul di portal." },
];

export default function PublicHosting() {
  const q = useQuery({ queryKey: ["public-hosting"], queryFn: fetchPublicHosting, refetchInterval: 60_000, retry: 1 });
  const data = q.data;
  const open = !!data?.enabled;
  const regions = data?.regions ?? [];
  const periodDays = data?.period_days || 30;
  const termsUrl = data?.terms_url || "/ketentuan#hosting";
  const cheapest = regions.reduce<number | null>((min, r) => (min === null || r.price_idr < min ? r.price_idr : min), null);

  return (
    <PublicLayout>
      <PageHero scene={dogs} rows={NINE_ROUTER} />
      <TkIntro
        title="Hosting 9router Siap Pakai"
        intro={`1 container 9router dengan subdomain HTTPS${
          cheapest !== null ? `, mulai dari ${formatIDR(cheapest)} per ${periodDays === 30 ? "bulan" : `${periodDays} hari`}` : ""
        }.`}
      />

      <TkSection label="region" flush>
        <h2 className="sr-only">Pilih region</h2>
        {q.isLoading ? (
          <div className="grid min-h-[280px] place-items-center"><TkLoader label="Memuat region" /></div>
        ) : regions.length === 0 ? (
          <p className="px-4 py-12 text-[14px] text-[var(--muted)] lg:px-6">
            {q.isError ? "Data region gagal dimuat. Coba muat ulang halaman." : "Pemesanan hosting sedang ditutup. Pantau pengumuman di Telegram."}
          </p>
        ) : (
          <ul>
            {regions.map((r) => (
              <RegionRow key={r.id} region={r} open={open} periodDays={periodDays} />
            ))}
          </ul>
        )}
        <p className="border-t border-[var(--line)] px-4 py-4 text-[13px] leading-relaxed text-[var(--muted)] lg:px-6">
          Tiap region mendapat 1 container 9router, subdomain HTTPS acak, dan data di volume sendiri. Sisa slot
          diperbarui tiap menit. Dengan memesan, kamu menyetujui{" "}
          <a href={termsUrl} className={`text-[var(--ink)] underline underline-offset-2 hover:opacity-80 ${FOCUS}`}>
            Ketentuan Layanan Hosting 9router
          </a>
          .
        </p>
      </TkSection>

      <TkSection label="cara memesan">
        <h2 className="sr-only">Cara memesan</h2>
        <TkSteps steps={STEPS} />
      </TkSection>

      <TkSection label="masa aktif">
        <div className="flex flex-col gap-5 sm:flex-row sm:items-center sm:justify-between">
          <div className="max-w-xl">
            <TkHeading title="Masa aktif dan perpanjangan">
              Masa aktif {periodDays} hari sejak instance aktif. Perpanjang sendiri lewat portal. Ada pertanyaan? Tanya
              di Telegram.
            </TkHeading>
          </div>
          <a href={TELEGRAM_URL} target="_blank" rel="noopener noreferrer" className={`${SECONDARY} shrink-0`}>
            Buka grup Telegram
          </a>
        </div>
      </TkSection>
    </PublicLayout>
  );
}

function RegionRow({ region: r, open, periodDays }: { region: PublicHostingRegion; open: boolean; periodDays: number }) {
  const orderable = open && !r.sold_out;
  const lowStock = orderable && r.stock >= 0 && r.stock <= 3;
  return (
    <li className="grid gap-4 border-t border-[var(--line)] px-4 py-5 sm:grid-cols-[1fr_1fr_180px] sm:items-center lg:px-6 lg:first:border-t-0">
      <div>
        <h3 className="tk-display text-[18px] text-[var(--ink)]">{r.name}</h3>
        <p className="mt-1 inline-flex items-center gap-2 text-[13px] text-[var(--muted)]">
          <span
            className={`h-1.5 w-1.5 rounded-full ${orderable ? (lowStock ? "bg-[var(--color-warning)]" : "bg-[var(--ok)]") : "bg-[var(--muted)]"}`}
            aria-hidden="true"
          />
          {stockLabel(r, open)}
        </p>
      </div>
      <p className="tabular-nums">
        <span className="tk-display text-[22px] text-[var(--ink)]">{formatIDR(r.price_idr)}</span>{" "}
        <span className="whitespace-nowrap text-[13px] text-[var(--muted)]">/ {periodDays} hari</span>
      </p>
      {orderable ? (
        <a href={`/portal/hosting?region=${encodeURIComponent(r.id)}`} className={PRIMARY}>
          Pesan {r.name}
        </a>
      ) : (
        <span aria-disabled="true" className={DISABLED}>{open ? "Stok habis" : "Belum dibuka"}</span>
      )}
    </li>
  );
}
