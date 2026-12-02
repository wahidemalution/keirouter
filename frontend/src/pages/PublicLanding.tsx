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

const STEPS = [
  { title: "Login dengan Google", body: "Masuk ke portal dengan akun Google, lalu klik Create API key." },
  { title: "Isi saldo atau beli paket", body: "Isi saldo PAYG lewat QRIS mulai dari Rp10.000, atau beli paket token di portal." },
  { title: "Pasang di tools-mu", body: "Salin base URL dan key dari portal ke Claude Code, Cursor, Cline, SDK OpenAI, atau aplikasi lain yang mendukung format OpenAI. Pantau pemakaiannya dari portal." },
];

const LINK = `text-[var(--ink)] underline underline-offset-2 hover:opacity-80 ${FOCUS}`;

// Answers follow /ketentuan (Harga, Saldo dan pembayaran, Paket Token).
const QUESTIONS: { title: string; body: ReactNode }[] = [
  {
    title: "Apakah key PAYG dan paket token sama?",
    body: "Tidak. Buat API key PAYG dulu. Setelah paket pertama dibayar, kamu mendapat key token terpisah. Key token tidak memotong saldo, dan key PAYG tidak memotong token.",
  },
  {
    title: "Bagaimana harga PAYG dihitung?",
    body: "Saldo dan harga model dalam USD. Top up dibayar dalam rupiah dengan kurs yang dikunci saat tagihan dibuat. Request dikirim ke penyedia termurah yang tersedia. Untuk model yang mendukung, kamu bisa mengatur diskon minimum. Kalau tidak terpenuhi, request ditolak dan saldo tidak terpotong.",
  },
  {
    title: "Apakah saldo atau token bisa hangus?",
    body: "Saldo PAYG tidak punya masa berlaku selama akunmu aktif. Sisa token hangus saat masa aktif paket berakhir.",
  },
  {
    title: "Apakah saldo bisa dikembalikan?",
    body: (
      <>
        Tidak, kecuali tagihan yang sama terbayar dua kali atau saldo tidak masuk setelah pembayaran berhasil. Baca{" "}
        <a href="/ketentuan#saldo" className={LINK}>ketentuan saldo</a>.
      </>
    ),
  },
];

export default function PublicLanding() {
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
        id="overview"
        title={
          <>
            Akses AI, <span className="text-[var(--green)]">mulai Rp10.000.</span>
          </>
        }
        intro="Pakai banyak model di aplikasi yang mendukung API OpenAI atau Anthropic. Bayar sesuai pemakaian atau beli paket token. Tidak ada biaya bulanan."
      >
        <div className="flex flex-col gap-3 sm:flex-row lg:flex-col">
          <a href="/portal" className={PRIMARY}>Buat API key</a>
          <a href="#layanan" className={SECONDARY}>Bandingkan layanan</a>
        </div>
      </TkIntro>

      <StatusBar
        figures={[
          { label: "Request", value: overviewData ? Math.round(requestsCount) : null },
          { label: "Token", value: overviewData ? Math.round(tokensCount) : null },
          { label: "Model siap", value: models.data ? routable.length : null },
        ]}
      />

      <LandingServices models={routable} />

      <TkSection label="cara mulai">
        <TkHeading title="Mulai dalam tiga langkah">
          Tidak perlu kartu kredit. Isi saldo lewat QRIS dari aplikasi bank atau e-wallet.
        </TkHeading>
        <ol className="mt-6 grid gap-6 md:grid-cols-3">
          {STEPS.map((step, i) => (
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

      <TkSection label="tanya jawab" flush>
        <div className="px-4 pb-6 lg:px-6 lg:pt-8">
          <TkHeading title="Sebelum membeli" />
        </div>
        <div className="grid gap-px border-t border-[var(--line)] bg-[var(--line)] sm:grid-cols-2">
          {QUESTIONS.map((q) => (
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
            <h2 className="tk-display text-[28px] leading-tight sm:text-[33px]">Mulai dengan top up Rp10.000</h2>
            <p className="mt-4 text-[14px] leading-relaxed">
              Login dengan Google, isi saldo lewat QRIS, lalu pasang API key-mu. Kalau ada kendala, tanya langsung di
              grup Telegram.
            </p>
          </div>
          <div className="flex shrink-0 flex-col gap-3 sm:flex-row">
            <a href="/portal" className={`${INVERTED} bg-[var(--bg)] font-semibold text-[var(--ink)] hover:opacity-90`}>Buat API key</a>
            <a
              href={TELEGRAM_URL}
              target="_blank"
              rel="noopener noreferrer"
              className={`${INVERTED} text-[var(--bg)] hover:bg-[var(--bg)] hover:text-[var(--ink)]`}
            >
              Gabung Telegram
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
