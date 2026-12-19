// Hosting 9router landing at `/9router`. Shows each region's price
// and live stock from /v1/public/hosting; "Pesan" sends the visitor to the
// portal hosting page with the region preselected. A sold-out region (or
// closed ordering) cannot be ordered.

import { usePublicCopy, publicCopy, getPublicLanguage } from "../lib/publicLanguage";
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
  return publicCopy(getPublicLanguage()).idr(n);
}

function stockLabel(r: PublicHostingRegion, open: boolean): string {
  const { t } = publicCopy(getPublicLanguage());
  if (!open) return t("Pemesanan ditutup", "Orders closed");
  if (r.sold_out) return t("Stok habis", "Sold out");
  if (r.stock < 0) return t("Tersedia", "Available");
  return t(`Sisa ${r.stock} slot`, `${r.stock} slot${r.stock === 1 ? "" : "s"} left`);
}

export default function PublicHosting() {
  const { t } = usePublicCopy();
  const steps = [
    { title: t("Pilih region", "Choose a region"), body: t("Pilih negara server. Harga tiap negara bisa berbeda.", "Choose where your server is hosted. Pricing varies by region.") },
    { title: t("Bayar dengan QRIS", "Pay via QRIS"), body: t("Masuk dengan Google, lalu bayar dari aplikasi bank atau e-wallet.", "Sign in with Google and pay from a supported banking app or e-wallet.") },
    { title: t("Tunggu instance dibuat", "Get your instance"), body: t("Paling lambat 1x24 jam di hari kerja. Alamat dan password muncul di portal.", "Your instance is provisioned within 24 hours on business days. Find its URL and password in the portal.") },
  ];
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
        title={t("Hosting 9router Siap Pakai", "9router hosting, ready to go")}
        intro={t(
          `1 container 9router dengan subdomain HTTPS${cheapest !== null ? `, mulai dari ${formatIDR(cheapest)} per ${periodDays === 30 ? "bulan" : `${periodDays} hari`}` : ""}.`,
          `Your own 9router container and HTTPS subdomain${cheapest !== null ? `, from ${formatIDR(cheapest)} per ${periodDays === 30 ? "month" : `${periodDays} days`}` : ""}.`
        )}
      />

      <TkSection label="region" flush>
        <h2 className="sr-only">{t("Pilih region", "Choose a region")}</h2>
        {q.isLoading ? (
          <div className="grid min-h-[280px] place-items-center"><TkLoader label={t("Memuat region", "Loading regions")} /></div>
        ) : regions.length === 0 ? (
          <p className="px-4 py-12 text-[14px] text-[var(--muted)] lg:px-6">
            {q.isError ? t("Data region gagal dimuat. Coba muat ulang halaman.", "Could not load regions. Refresh the page to try again.") : t("Pemesanan hosting sedang ditutup. Pantau pengumuman di Telegram.", "Hosting orders are currently closed. Follow our Telegram announcements for updates.")}
          </p>
        ) : (
          <ul>
            {regions.map((r) => (
              <RegionRow key={r.id} region={r} open={open} periodDays={periodDays} />
            ))}
          </ul>
        )}
        <p className="border-t border-[var(--line)] px-4 py-4 text-[13px] leading-relaxed text-[var(--muted)] lg:px-6">
          {t("Tiap region mendapat 1 container 9router, subdomain HTTPS acak, dan data di volume sendiri. Sisa slot diperbarui tiap menit. Dengan memesan, kamu menyetujui", "Each region comes with a 9router container, randomly assigned HTTPS subdomain and dedicated data volume. Available slots refresh every minute. By ordering, you agree to the")}{" "}
          <a href={termsUrl} className={`text-[var(--ink)] underline underline-offset-2 hover:opacity-80 ${FOCUS}`}>
            {t("Ketentuan Layanan Hosting 9router", "9router Hosting Terms of Service")}
          </a>
          .
        </p>
      </TkSection>

      <TkSection label={t("cara memesan", "how to order")}>
        <h2 className="sr-only">{t("Cara memesan", "How to order")}</h2>
        <TkSteps steps={steps} />
      </TkSection>

      <TkSection label={t("masa aktif", "validity")}>
        <div className="flex flex-col gap-5 sm:flex-row sm:items-center sm:justify-between">
          <div className="max-w-xl">
            <TkHeading title={t("Masa aktif dan perpanjangan", "Validity and renewal")}>
              {t(`Masa aktif ${periodDays} hari sejak instance aktif. Perpanjang sendiri lewat portal. Ada pertanyaan? Tanya di Telegram.`, `Your instance stays active for ${periodDays} days from activation. Renew anytime in the portal. Questions? Ask us on Telegram.`)}
            </TkHeading>
          </div>
          <a href={TELEGRAM_URL} target="_blank" rel="noopener noreferrer" className={`${SECONDARY} shrink-0`}>
            {t("Buka grup Telegram", "Join the Telegram community")}
          </a>
        </div>
      </TkSection>
    </PublicLayout>
  );
}

function RegionRow({ region: r, open, periodDays }: { region: PublicHostingRegion; open: boolean; periodDays: number }) {
  const { t } = usePublicCopy();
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
        <span className="whitespace-nowrap text-[13px] text-[var(--muted)]">/ {periodDays} {t("hari", "days")}</span>
      </p>
      {orderable ? (
        <a href={`/portal/hosting?region=${encodeURIComponent(r.id)}`} className={PRIMARY}>
          {t(`Pesan ${r.name}`, `Order ${r.name}`)}
        </a>
      ) : (
        <span aria-disabled="true" className={DISABLED}>{open ? t("Stok habis", "Sold out") : t("Belum dibuka", "Not open yet")}</span>
      )}
    </li>
  );
}
