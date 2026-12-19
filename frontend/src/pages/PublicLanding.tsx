// Public landing page, served at `/`.
//
// Reads read-only public endpoints via TanStack Query. Every section
// degrades to a zeroed/empty state when a query is loading, errored, or returns
// nothing. This module never imports lib/api.ts or the dashboard Layout.

import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { fetchPublicOverview, fetchPublicModels } from "../lib/publicApi";
import { PublicLayout, TELEGRAM_URL } from "../components/PublicLayout";
import { LandingServices } from "../components/LandingServices";
import { TOKENIZER, TOKEN_IZER } from "../components/tk/heroLetters";
import { sharks } from "../components/tk/heroScenes";
import { PageHero } from "../components/tk/PageHero";
import { StatusBar } from "../components/tk/StatusBar";
import { TkHeading, TkIntro, TkSection } from "../components/tk/TkSection";
import { FOCUS, PRIMARY, SECONDARY } from "../components/tk/styles";
import { usePublicCopy } from "../lib/publicLanguage";
import { useReducedMotion } from "../lib/tk/reducedMotion";

// Smoothly counts a displayed metric toward its latest value. Formatting stays
// with the callers' fmt helpers; this only animates the raw number.
function useCountUp(target: number, duration = 900): number {
  const [display, setDisplay] = useState(target);
  const displayRef = useRef(target);
  const rafRef = useRef<number | undefined>(undefined);
  const reduced = useReducedMotion();
  useEffect(() => {
    if (reduced) {
      displayRef.current = target;
      return;
    }
    const from = displayRef.current;
    if (target === from) return;
    const start = performance.now();
    const tick = (now: number) => {
      const t = Math.min(1, (now - start) / duration);
      const eased = 1 - Math.pow(1 - t, 3);
      const value = from + (target - from) * eased;
      displayRef.current = value;
      setDisplay(value);
      if (t < 1) rafRef.current = requestAnimationFrame(tick);
    };
    rafRef.current = requestAnimationFrame(tick);
    return () => { if (rafRef.current) cancelAnimationFrame(rafRef.current); };
  }, [target, duration, reduced]);
  return reduced ? target : display;
}

const steps = (t: ReturnType<typeof usePublicCopy>["t"]) => [
  { title: t("Masuk dengan Google", "Sign in with Google"), body: t("Gunakan akun Google kamu untuk masuk dan buat API key pertama.", "Sign in with your Google account and create your first API key.") },
  { title: t("Pilih cara bayar", "Choose how to pay"), body: t("Top up lewat QRIS mulai Rp10.000, atau pilih paket token yang sesuai kebutuhanmu.", "Top up from IDR 10,000 via QRIS, or pick a prepaid token package that suits your workload.") },
  { title: t("Hubungkan ke tools favoritmu", "Connect your favorite tools"), body: t("Salin base URL dan API key ke Claude Code, Cursor, Cline, SDK OpenAI, atau aplikasi yang kompatibel. Pantau penggunaanmu dari portal.", "Add your base URL and API key to Claude Code, Cursor, Cline, the OpenAI SDK, or another compatible client. Track usage in your portal.") },
];

const LINK = `text-[var(--ink)] underline underline-offset-2 hover:opacity-80 ${FOCUS}`;

// Answers follow /ketentuan (Harga, Saldo dan pembayaran, Paket Token).
const questions = (t: ReturnType<typeof usePublicCopy>["t"]): { title: string; body: ReactNode }[] => [
  {
    title: t("Bisa pakai PAYG dan paket token sekaligus?", "Can I use PAYG and token packages together?"),
    body: t("Bisa. Buat API key PAYG terlebih dahulu. Setelah membeli paket pertama, kamu mendapat API key token terpisah. Pemakaian keduanya tidak saling memotong saldo.", "Yes. Create your PAYG key first; your first paid token package unlocks a separate token key. Each key uses its own balance."),
  },
  {
    title: t("Bagaimana biaya PAYG dihitung?", "How does PAYG pricing work?"),
    body: t("Harga model dan saldo menggunakan USD. Top up dibayar dalam rupiah dengan kurs yang dikunci saat tagihan dibuat. Request diarahkan ke penyedia termurah yang tersedia. Pada model yang mendukungnya, kamu bisa menentukan diskon minimum. Jika tidak terpenuhi, request ditolak tanpa memotong saldo.", "Model prices and balances are in USD. Pay in IDR at the exchange rate locked in when your invoice is created. Requests go to the lowest-priced available provider. For supported models, set a minimum discount; requests that fall short are rejected without a charge."),
  },
  {
    title: t("Apakah saldo punya masa berlaku?", "Does my balance expire?"),
    body: t("Saldo PAYG tetap bisa dipakai selama akunmu aktif. Paket token memiliki masa berlaku; token yang tersisa akan hangus saat paket berakhir.", "PAYG credit doesn't expire while your account is active. Token packages have a validity period, and unused tokens expire when the package ends."),
  },
  {
    title: t("Apakah saldo bisa dikembalikan?", "Can I get a refund?"),
    body: (
      <>
        {t("Saldo tidak dapat dikembalikan, kecuali terjadi pembayaran ganda atau saldo tidak masuk setelah pembayaran berhasil. Baca", "Credit is non-refundable except for duplicate invoice payments or credit not received after successful payment. See our")}{" "}
        <a href="/ketentuan#saldo" className={LINK}>{t("ketentuan saldo", "credit policy (Indonesian)")}</a>.
      </>
    ),
  },
];

export default function PublicLanding() {
  const { t } = usePublicCopy();
  const overview = useQuery({
    queryKey: ["public-overview"],
    queryFn: fetchPublicOverview,
    staleTime: 30_000,
    refetchInterval: 5_000,
    retry: false,
  });
  const models = useQuery({
    queryKey: ["public-models"],
    queryFn: fetchPublicModels,
    staleTime: 60_000,
    // Prices follow the market sync; the server caches this response for
    // 12s, so a 15s poll picks up each change without hitting the DB per tab.
    refetchInterval: 15_000,
    retry: false,
  });

  const routable = useMemo(() => (models.data ?? []).filter((m) => !m.sold_out), [models.data]);
  const overviewData = overview.data;
  const requestsCount = useCountUp(overviewData?.total_requests ?? 0);
  const tokensCount = useCountUp(overviewData?.total_tokens ?? 0);

  // The portal branding provider rewrites document.title when /portal mounts;
  // re-assert the landing title on mount so it survives that navigation.
  useEffect(() => {
    document.title = "Tokenizer";
  }, []);

  return (
    <PublicLayout>
      <PageHero scene={sharks} rows={TOKENIZER} phoneRows={TOKEN_IZER} />
      <TkIntro
        label={t("tentang", "about")}
        id="overview"
        title={
          <>
            {t("Pakai model AI favoritmu,", "Build with your favorite AI models.")} <span className="text-[var(--green)]">{t("mulai Rp10.000.", "Start from IDR 10,000.")}</span>
          </>
        }
        intro={t("Akses model AI untuk coding, riset, dan membangun aplikasi dari satu gateway. Kompatibel dengan API OpenAI dan Anthropic. Bayar sesuai pemakaian atau pilih paket token, tanpa biaya bulanan.", "Build, code, and experiment with AI models through one gateway. Connect using OpenAI- or Anthropic-compatible APIs. Pay as you go or choose prepaid tokens, with no monthly subscription.")}
      >
        <div className="flex flex-col gap-3 sm:flex-row lg:flex-col">
          <a href="/portal" className={PRIMARY}>{t("Buat API key", "Get your API key")}</a>
          <a href="#layanan" className={SECONDARY}>{t("Lihat pilihan layanan", "Explore pricing options")}</a>
        </div>
      </TkIntro>

      <StatusBar
        figures={[
          { label: t("Request", "Requests"), value: overviewData ? Math.round(requestsCount) : null },
          { label: t("Token", "Tokens"), value: overviewData ? Math.round(tokensCount) : null },
          { label: t("Model tersedia", "Available models"), value: models.data ? routable.length : null },
        ]}
      />

      <LandingServices models={routable} />

      <TkSection label={t("cara mulai", "get started")}>
        <TkHeading title={t("Dari daftar hingga request pertama", "From sign-up to your first request")}>
          {t("Tanpa kartu kredit. Cukup gunakan QRIS dari aplikasi bank atau e-wallet kamu.", "No credit card required. Top up via QRIS using your supported banking or e-wallet app.")}
        </TkHeading>
        <ol className="mt-6 grid gap-6 md:grid-cols-3">
          {steps(t).map((step, i) => (
            <li key={step.title}>
              <h3 className="text-[14px] font-semibold leading-6 text-[var(--ink)]">
                <span className="mr-2 font-mono text-[var(--green)]" aria-hidden="true">0{i + 1}</span>
                {step.title}
              </h3>
              <p className="mt-1 text-[14px] leading-relaxed text-[var(--muted)]">{step.body}</p>
            </li>
          ))}
        </ol>
      </TkSection>

      <TkSection label={t("tanya jawab", "faq")} flush>
        <div className="px-4 pb-6 lg:px-6 lg:pt-8">
          <TkHeading title={t("Yang perlu kamu tahu", "Good to know before you start")} />
        </div>
        <div className="grid gap-px border-t border-[var(--line)] bg-[var(--line)] sm:grid-cols-2">
          {questions(t).map((q) => (
            <div key={q.title} className="bg-[var(--bg)] px-4 py-6 lg:px-6">
              <h3 className="text-[14px] font-semibold text-[var(--ink)]">{q.title}</h3>
              <p className="mt-2 text-[14px] leading-relaxed text-[var(--muted)]">{q.body}</p>
            </div>
          ))}
        </div>
      </TkSection>

      <section id="purchase" className="tk-row scroll-mt-(--tk-header) bg-[var(--ink)] px-4 py-12 text-[var(--bg)] lg:px-6 lg:py-16">
        <div className="flex flex-col gap-8 lg:flex-row lg:items-end lg:justify-between">
          <div className="max-w-xl">
            <h2 className="tk-display text-[28px] leading-tight sm:text-[33px]">{t("Mulai project berikutnya dari Rp10.000", "Your next project starts at IDR 10,000")}</h2>
            <p className="mt-4 text-[14px] leading-relaxed">
              {t("Buat API key, isi saldo lewat QRIS, dan mulai gunakan model pilihanmu. Kalau butuh bantuan, komunitas kami ada di Telegram.", "Get an API key, top up via QRIS, and start building with your preferred model. Need a hand? Find our community on Telegram.")}
            </p>
          </div>
          <div className="flex shrink-0 flex-col gap-3 sm:flex-row">
            <a href="/portal" className={`${INVERTED} bg-[var(--bg)] font-semibold text-[var(--ink)] hover:opacity-90`}>{t("Buat API key", "Get your API key")}</a>
            <a
              href={TELEGRAM_URL}
              target="_blank"
              rel="noopener noreferrer"
              className={`${INVERTED} text-[var(--bg)] hover:bg-[var(--bg)] hover:text-[var(--ink)]`}
            >
              {t("Gabung Telegram", "Join us on Telegram")}
            </a>
          </div>
        </div>
      </section>
    </PublicLayout>
  );
}

// Buttons on the inverted closing block, where the accent ring would not show.
const INVERTED =
  "inline-flex min-h-11 items-center justify-center border border-[var(--bg)] px-5 py-2 text-center text-[14px] no-underline transition-colors active:opacity-75 focus:outline-none focus-visible:ring-2 focus-visible:ring-[var(--bg)] focus-visible:ring-offset-2 focus-visible:ring-offset-[var(--ink)]";
