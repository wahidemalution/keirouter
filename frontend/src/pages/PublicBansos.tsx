// Public Bansos page, served at `/bansos`. Reads the public bansos endpoints;
// the API key is masked until the user clicks Show, which fetches the
// plaintext on demand.

import { useEffect, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Check, Copy, Eye, EyeOff } from "lucide-react";
import { usePublicCopy } from "../lib/publicLanguage";
import { fetchPublicBansos, fetchPublicBansosKey } from "../lib/publicApi";
import { PublicLayout } from "../components/PublicLayout";
import { BANSOS } from "../components/tk/heroLetters";
import { starlings } from "../components/tk/heroScenes";
import { PageHero } from "../components/tk/PageHero";
import { TkFacts, TkHeading, TkIntro, TkSection } from "../components/tk/TkSection";
import { TkLoader } from "../components/tk/TkSpinner";
import { FOCUS, PRIMARY, SECONDARY } from "../components/tk/styles";

const FIELD_BUTTON = `inline-flex h-11 min-w-11 shrink-0 items-center justify-center gap-2 border border-[var(--line-strong)] px-3 text-[13px] text-[var(--ink)] transition-colors hover:border-[var(--ink)] active:bg-[var(--soft)] disabled:opacity-50 ${FOCUS}`;

function StatusBadge({ active }: { active: boolean }) {
  const { t } = usePublicCopy();
  return (
    <span className="inline-flex items-center gap-2">
      <span className={`h-1.5 w-1.5 rounded-full ${active ? "bg-[var(--ok)]" : "bg-[var(--muted)]"}`} aria-hidden="true" />
      {active ? t("Aktif", "Active") : t("Nonaktif", "Inactive")}
    </span>
  );
}

// A credential value with its buttons beside it.
function Field({ label, value, children }: { label: string; value: string; children: ReactNode }) {
  return (
    <div>
      <p className="text-[13px] text-[var(--muted)]">{label}</p>
      <div className="mt-2 flex items-center gap-2">
        <code className="min-w-0 flex-1 truncate border border-[var(--line)] bg-[var(--paper)] px-3 py-3 text-[13px] text-[var(--ink)]">
          {value}
        </code>
        {children}
      </div>
    </div>
  );
}

export default function PublicBansos() {
  const { t, count: fmtInt, locale, language } = usePublicCopy();
  const fmtUSD = (n: number) => `$${n.toLocaleString(locale, { maximumFractionDigits: 4 })}`;
  const state = useQuery({
    queryKey: ["public-bansos"],
    queryFn: fetchPublicBansos,
    staleTime: 30_000,
    retry: false,
  });
  const [revealed, setRevealed] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [copiedBase, setCopiedBase] = useState(false);
  const [busy, setBusy] = useState(false);

  const baseURL = `${window.location.origin}/v1`;

  useEffect(() => {
    document.title = language === "en" ? "Tokenizer - Free Community API" : "Tokenizer - Bansos AI";
  }, [language]);

  const data = state.data;
  const active = data?.active ?? false;

  const toggleReveal = async () => {
    if (revealed) {
      setRevealed(null);
      return;
    }
    setBusy(true);
    try {
      setRevealed(await fetchPublicBansosKey());
    } catch {
      setRevealed(null);
    } finally {
      setBusy(false);
    }
  };

  const copy = async () => {
    if (!revealed) return;
    try {
      await navigator.clipboard.writeText(revealed);
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } catch {
      /* clipboard unavailable */
    }
  };

  const copyBase = async () => {
    try {
      await navigator.clipboard.writeText(baseURL);
      setCopiedBase(true);
      setTimeout(() => setCopiedBase(false), 1500);
    } catch {
      /* clipboard unavailable */
    }
  };

  // Only what the gateway reports: no rpm/tpm row when it sets no limit.
  const facts: { label: string; value: string; note: string }[] = [];
  if (data?.exists) {
    facts.push({
      label: t("Kuota", "Allowance"),
      value:
        data.mode === "unlimited"
          ? t("Tanpa batas kredit", "No credit cap")
          : data.mode === "token"
            ? data.token_remaining
              ? fmtInt(data.token_remaining)
              : t("Habis", "Depleted")
            : data.credit_remaining_usd != null
              ? fmtUSD(data.credit_remaining_usd)
              : t("Habis", "Depleted"),
      note:
        data.mode === "unlimited"
          ? t("Tidak ada batas kredit yang ditetapkan", "No credit limit configured")
          : data.mode === "token"
            ? t("Sisa token bersama", "Shared token balance")
            : t("Sisa kredit bersama", "Shared credit balance"),
    });
    if (data.rpm > 0) facts.push({ label: t("Rate limit", "Rate limit"), value: fmtInt(data.rpm), note: t("Request per menit", "Requests per minute") });
    if (data.tpm > 0) facts.push({ label: "TPM", value: fmtInt(data.tpm), note: t("Token per menit", "Tokens per minute") });
    facts.push({ label: t("Model", "Models"), value: fmtInt(data.allowed_models.length), note: t("Model yang dapat digunakan", "Models you can call") });
  }

  return (
    <PublicLayout>
      <PageHero scene={starlings} rows={BANSOS} onBlack />
      <TkIntro label={t("tentang", "about")} title={t("Coba AI gratis lewat Bansos", "Try Tokenizer for free")} intro={t("Belum pernah pakai Tokenizer? Coba lewat API key gratis yang kami sediakan untuk komunitas. Aksesnya dipakai bersama dan bergantung pada ketersediaan kuota.", "Curious about Tokenizer? Try our community API key at no cost. Access is shared and subject to availability and quota.")}>
        {/* Holds its height while loading, so the page does not jump. */}
        <p className="min-h-5 text-[13px] text-[var(--muted)]">
          {!state.isLoading && <StatusBadge active={active} />}
        </p>
      </TkIntro>

      {state.isLoading ? (
        <div className="tk-row grid min-h-[320px] place-items-center">
          <TkLoader label={t("Memuat data bansos", "Loading community API")} />
        </div>
      ) : state.isError ? (
        <TkSection label={t("status", "status")}>
          <p role="alert" className="text-[14px] text-[var(--ink)]">{t("Data bansos gagal dimuat.", "We couldn't load the community API.")}</p>
          <button type="button" onClick={() => state.refetch()} className={`mt-4 ${SECONDARY}`}>{t("Coba lagi", "Try again")}</button>
        </TkSection>
      ) : !data?.exists ? (
        <TkSection label={t("status", "status")}>
          <p className="text-[14px] text-[var(--muted)]">{t("Bansos belum tersedia saat ini. Cek kembali nanti.", "The free community API is unavailable right now. Check back later.")}</p>
        </TkSection>
      ) : (
        <>
          <TkSection label={t("kuota", "quota")}>
            <h2 className="sr-only">{t("Kuota bansos", "Community API allowance")}</h2>
            <TkFacts rows={facts} />
          </TkSection>

          <TkSection label={t("koneksi", "connection")}>
            <TkHeading title={t("Hubungkan ke aplikasimu", "Connect your client")}>{t("Gunakan base URL dan API key di SDK OpenAI, Anthropic, atau Gemini yang kompatibel.", "Use the base URL and API key with your compatible OpenAI, Anthropic, or Gemini SDK.")}</TkHeading>
            <div className="mt-6 space-y-5">
              <Field label="Base URL" value={baseURL}>
                <button type="button" onClick={copyBase} aria-label={t("Salin base URL", "Copy base URL")} className={FIELD_BUTTON}>
                  {copiedBase ? <Check className="h-4 w-4 text-[var(--ok)]" aria-hidden="true" /> : <Copy className="h-4 w-4" aria-hidden="true" />}
                  <span className="hidden sm:inline">{copiedBase ? t("Tersalin", "Copied") : t("Salin", "Copy")}</span>
                </button>
              </Field>
              <Field label="API Key" value={active && revealed ? revealed : data.masked_display}>
                {active && (
                  <button
                    type="button"
                    onClick={toggleReveal}
                    disabled={busy}
                    aria-label={revealed ? t("Sembunyikan API key", "Hide API key") : t("Tampilkan API key", "Reveal API key")}
                    className={FIELD_BUTTON}
                  >
                    {revealed ? <EyeOff className="h-4 w-4" aria-hidden="true" /> : <Eye className="h-4 w-4" aria-hidden="true" />}
                    <span className="hidden sm:inline">{revealed ? t("Sembunyikan", "Hide") : t("Tampilkan", "Reveal")}</span>
                  </button>
                )}
                {active && revealed && (
                  <button type="button" onClick={copy} aria-label={t("Salin API key", "Copy API key")} className={FIELD_BUTTON}>
                    {copied ? <Check className="h-4 w-4 text-[var(--ok)]" aria-hidden="true" /> : <Copy className="h-4 w-4" aria-hidden="true" />}
                    <span className="hidden sm:inline">{copied ? t("Tersalin", "Copied") : t("Salin", "Copy")}</span>
                  </button>
                )}
              </Field>
              {!active && <p className="text-[13px] text-[var(--muted)]">{t("Bansos sedang nonaktif. API key akan tersedia kembali saat akses dibuka.", "Community access is inactive. The API key will be available when access reopens.")}</p>}
              <span role="status" className="sr-only">{copied || copiedBase ? t("Tersalin", "Copied") : ""}</span>
            </div>
          </TkSection>

          <TkSection label={t("model", "models")} flush>
            <h2 className="sr-only">{t("Model aktif", "Available models")}</h2>
            {data.allowed_models.length === 0 ? (
              <p className="px-4 py-8 text-[14px] text-[var(--muted)] lg:px-6">{t("Belum ada model.", "No models yet.")}</p>
            ) : (
              <ul>
                {data.allowed_models.map((m) => (
                  <li key={m} className="border-t border-[var(--line)] px-4 py-3 font-mono text-[14px] text-[var(--ink)] [overflow-wrap:anywhere] lg:px-6 lg:first:border-t-0">
                    {m}
                  </li>
                ))}
              </ul>
            )}
          </TkSection>
        </>
      )}

      <div className="tk-row grid gap-px bg-[var(--line)] md:grid-cols-2">
        <section className="bg-[var(--bg)] px-4 py-8 lg:px-6">
          <TkHeading title={t("Temukan model sesuai kebutuhanmu", "Find the right model for your project")}>
            {t("Bandingkan model dan tarif per 1 juta token sebelum memilih untuk project berikutnya.", "Browse all available models and compare their per-million-token rates before you choose.")}
          </TkHeading>
          <a href="/model" className={`mt-6 ${SECONDARY}`}>{t("Bandingkan harga model", "Compare model prices")}</a>
        </section>
        <section className="bg-[var(--bg)] px-4 py-8 lg:px-6">
          <TkHeading title={t("Siap pakai API key sendiri?", "Ready for your own API key?")}>
            {t("Dengan API key pribadi, kamu tidak perlu berbagi kuota bansos. Top up mulai Rp10.000 dan akses katalog model PAYG sesuai batas akunmu.", "Move beyond the shared community quota. Top up from IDR 10,000 and access the PAYG model catalog under your own account limits.")}
          </TkHeading>
          <a href="/portal" className={`mt-6 ${PRIMARY}`}>{t("Buat API key pribadi", "Get your own API key")}</a>
        </section>
      </div>
    </PublicLayout>
  );
}
