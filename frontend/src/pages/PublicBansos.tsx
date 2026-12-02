// Public Bansos page, served at `/bansos`. Reads the public bansos endpoints;
// the API key is masked until the user clicks Show, which fetches the
// plaintext on demand.

import { useEffect, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Check, Copy, Eye, EyeOff } from "lucide-react";
import { fetchPublicBansos, fetchPublicBansosKey } from "../lib/publicApi";
import { PublicLayout } from "../components/PublicLayout";
import { BANSOS } from "../components/tk/heroLetters";
import { starlings } from "../components/tk/heroScenes";
import { PageHero } from "../components/tk/PageHero";
import { TkFacts, TkHeading, TkIntro, TkSection } from "../components/tk/TkSection";
import { TkLoader } from "../components/tk/TkSpinner";
import { FOCUS, PRIMARY, SECONDARY } from "../components/tk/styles";

const FIELD_BUTTON = `inline-flex h-11 min-w-11 shrink-0 items-center justify-center gap-2 border border-[var(--line-strong)] px-3 text-[13px] text-[var(--ink)] transition-colors hover:border-[var(--ink)] active:bg-[var(--soft)] disabled:opacity-50 ${FOCUS}`;

const fmtUSD = (n: number) => `$${n.toLocaleString("id-ID", { maximumFractionDigits: 4 })}`;
const fmtInt = (n: number) => n.toLocaleString("id-ID");

function StatusBadge({ active }: { active: boolean }) {
  return (
    <span className="inline-flex items-center gap-2">
      <span className={`h-1.5 w-1.5 rounded-full ${active ? "bg-[var(--ok)]" : "bg-[var(--muted)]"}`} aria-hidden="true" />
      {active ? "Aktif" : "Nonaktif"}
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
    document.title = "Tokenizer - Bansos";
  }, []);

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
      label: "Limit",
      value:
        data.mode === "unlimited"
          ? "Tanpa batas"
          : data.mode === "token"
            ? data.token_remaining
              ? fmtInt(data.token_remaining)
              : "Habis"
            : data.credit_remaining_usd != null
              ? fmtUSD(data.credit_remaining_usd)
              : "Habis",
      note:
        data.mode === "unlimited"
          ? "Kredit tak terbatas"
          : data.mode === "token"
            ? "Sisa token bersama"
            : "Sisa kredit bersama",
    });
    if (data.rpm > 0) facts.push({ label: "Laju", value: fmtInt(data.rpm), note: "Request per menit" });
    if (data.tpm > 0) facts.push({ label: "TPM", value: fmtInt(data.tpm), note: "Token per menit" });
    facts.push({ label: "Model", value: fmtInt(data.allowed_models.length), note: "Model bisa dipanggil" });
  }

  return (
    <PublicLayout>
      <PageHero scene={starlings} rows={BANSOS} onBlack />
      <TkIntro title="Bansos AI" intro="Satu API key gratis, dipakai ramai-ramai untuk mencoba.">
        {/* Holds its height while loading, so the page does not jump. */}
        <p className="min-h-5 text-[13px] text-[var(--muted)]">
          {!state.isLoading && <StatusBadge active={active} />}
        </p>
      </TkIntro>

      {state.isLoading ? (
        <div className="tk-row grid min-h-[320px] place-items-center">
          <TkLoader label="Memuat data bansos" />
        </div>
      ) : state.isError ? (
        <TkSection label="status">
          <p role="alert" className="text-[14px] text-[var(--ink)]">Gagal memuat data bansos.</p>
          <button type="button" onClick={() => state.refetch()} className={`mt-4 ${SECONDARY}`}>Coba lagi</button>
        </TkSection>
      ) : !data?.exists ? (
        <TkSection label="status">
          <p className="text-[14px] text-[var(--muted)]">Belum tersedia saat ini. Silakan cek kembali nanti.</p>
        </TkSection>
      ) : (
        <>
          <TkSection label="kuota">
            <h2 className="sr-only">Kuota bansos</h2>
            <TkFacts rows={facts} />
          </TkSection>

          <TkSection label="koneksi">
            <TkHeading title="Koneksi">Pasang base URL dan API key di SDK OpenAI, Anthropic, atau Gemini.</TkHeading>
            <div className="mt-6 space-y-5">
              <Field label="Base URL" value={baseURL}>
                <button type="button" onClick={copyBase} aria-label="Salin base URL" className={FIELD_BUTTON}>
                  {copiedBase ? <Check className="h-4 w-4 text-[var(--ok)]" aria-hidden="true" /> : <Copy className="h-4 w-4" aria-hidden="true" />}
                  <span className="hidden sm:inline">{copiedBase ? "Tersalin" : "Salin"}</span>
                </button>
              </Field>
              <Field label="API Key" value={active && revealed ? revealed : data.masked_display}>
                {active && (
                  <button
                    type="button"
                    onClick={toggleReveal}
                    disabled={busy}
                    aria-label={revealed ? "Sembunyikan API key" : "Tampilkan API key"}
                    className={FIELD_BUTTON}
                  >
                    {revealed ? <EyeOff className="h-4 w-4" aria-hidden="true" /> : <Eye className="h-4 w-4" aria-hidden="true" />}
                    <span className="hidden sm:inline">{revealed ? "Sembunyikan" : "Tampilkan"}</span>
                  </button>
                )}
                {active && revealed && (
                  <button type="button" onClick={copy} aria-label="Salin API key" className={FIELD_BUTTON}>
                    {copied ? <Check className="h-4 w-4 text-[var(--ok)]" aria-hidden="true" /> : <Copy className="h-4 w-4" aria-hidden="true" />}
                    <span className="hidden sm:inline">{copied ? "Tersalin" : "Salin"}</span>
                  </button>
                )}
              </Field>
              {!active && <p className="text-[13px] text-[var(--muted)]">Bansos sedang nonaktif, key disembunyikan.</p>}
              <span role="status" className="sr-only">{copied || copiedBase ? "Tersalin" : ""}</span>
            </div>
          </TkSection>

          <TkSection label="model" flush>
            <h2 className="sr-only">Model aktif</h2>
            {data.allowed_models.length === 0 ? (
              <p className="px-4 py-8 text-[14px] text-[var(--muted)] lg:px-6">Belum ada model.</p>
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
          <TkHeading title="Model lain lebih hemat">
            Lihat daftar lengkap model dan harga per 1 juta token. Banyak yang lebih murah dari model di bansos.
          </TkHeading>
          <a href="/model" className={`mt-6 ${SECONDARY}`}>Lihat harga model</a>
        </section>
        <section className="bg-[var(--bg)] px-4 py-8 lg:px-6">
          <TkHeading title="Top up &amp; akses penuh">
            Bansos terbatas dan dipakai bersama. Isi saldo sendiri untuk semua model tanpa limit bansos.
          </TkHeading>
          <a href="/portal" className={`mt-6 ${PRIMARY}`}>Buka portal</a>
        </section>
      </div>
    </PublicLayout>
  );
}
