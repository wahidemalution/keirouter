// Token AI Frontier landing at `/token-pack`. Reads the public package list
// (/portal/token/packages) and groups it by model family: per family its
// tokens packages as rows, its days packages as add-ons, and its models.
// Featured packages carry a "Rekomendasi" label. Buying happens in the portal,
// with the chosen package preselected; while checkout is closed the rows show
// without a buy link.

import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Cpu } from "lucide-react";
import { PublicLayout, TELEGRAM_URL } from "../components/PublicLayout";
import { TOKEN } from "../components/tk/heroLetters";
import { jellyfish } from "../components/tk/heroScenes";
import { PageHero } from "../components/tk/PageHero";
import { TkHeading, TkIntro, TkSection } from "../components/tk/TkSection";
import { TkLoader } from "../components/tk/TkSpinner";
import { DISABLED, FOCUS, PRIMARY, SECONDARY } from "../components/tk/styles";
import { fetchTokenCatalog, groupOffersByFamily, type TokenOffer } from "../lib/publicApi";

const LINK = `text-[var(--ink)] underline underline-offset-2 hover:opacity-80 ${FOCUS}`;
const BUY_URL = "/portal/token/buy";

function formatIDR(n: number): string {
  return new Intl.NumberFormat("id-ID", { style: "currency", currency: "IDR", maximumFractionDigits: 0 }).format(n);
}

const DECIMAL = new Intl.NumberFormat("id-ID", { maximumFractionDigits: 1 });

/** 20000000 -> "20 juta", 1000000000 -> "1 miliar". */
function tokenAmount(n: number): string {
  if (n >= 1_000_000_000) return `${DECIMAL.format(n / 1_000_000_000)} miliar`;
  if (n >= 1_000_000) return `${DECIMAL.format(n / 1_000_000)} juta`;
  return new Intl.NumberFormat("id-ID").format(n);
}

function pricePerMillion(p: TokenOffer): number {
  return Math.round(p.price_idr / (p.tokens / 1_000_000));
}

/** Saving per token against the smallest tokens package; 0 for that one. */
function discountPct(p: TokenOffer, base?: TokenOffer): number {
  if (!base || p.id === base.id || p.tokens <= 0 || base.tokens <= 0) return 0;
  const pct = Math.round((1 - p.price_idr / p.tokens / (base.price_idr / base.tokens)) * 100);
  return pct > 0 ? pct : 0;
}

export default function PublicTokenPackages() {
  const q = useQuery({ queryKey: ["public-token-packages"], queryFn: fetchTokenCatalog, staleTime: 60_000, retry: 1 });
  const data = q.data;
  const onSale = !!data?.on_sale;
  const limits: Limits = { rpm: data?.rpm_limit ?? null, concurrency: data?.concurrency_limit ?? null };
  const groups = groupOffersByFamily(data?.packages ?? [])
    .map((g) => {
      const tokens = g.packages.filter((p) => p.kind === "tokens" && p.tokens > 0);
      const base = tokens.reduce<TokenOffer | undefined>((a, p) => (!a || p.tokens < a.tokens ? p : a), undefined);
      return { ...g, tokens, days: g.packages.filter((p) => p.kind === "days"), base };
    })
    .filter((g) => g.tokens.length > 0);

  useEffect(() => {
    document.title = "Tokenizer - Token AI Frontier";
  }, []);

  return (
    <PublicLayout>
      <PageHero scene={jellyfish} rows={TOKEN} />
      <TkIntro
        title="Token AI Frontier"
        intro="Beli paket token per family model dengan sekali bayar di depan. Setiap family punya saldo dan masa aktif sendiri."
      />

      <TkSection label="paket" flush>
        <h2 className="sr-only">Pilih paket</h2>
        {q.isLoading ? (
          <div className="grid min-h-[320px] place-items-center">
            <TkLoader label="Memuat paket" />
          </div>
        ) : q.isError ? (
          <p role="alert" className="px-4 py-12 text-[14px] text-[var(--muted)] lg:px-6">
            Daftar paket gagal dimuat. Coba muat ulang halaman.
          </p>
        ) : groups.length === 0 ? (
          <div className="px-4 py-12 lg:px-6">
            <p className="text-[15px] font-semibold text-[var(--ink)]">Paket token belum tersedia</p>
            <p className="mt-1.5 text-[14px] text-[var(--muted)]">
              Pengumuman pembukaan paket kami kirim di{" "}
              <a href={TELEGRAM_URL} target="_blank" rel="noopener noreferrer" className={LINK}>grup Telegram</a>.
            </p>
          </div>
        ) : (
          <>
            {!onSale && (
              <p role="status" className="border-b border-[var(--line)] px-4 py-4 text-[14px] text-[var(--muted)] lg:px-6">
                Pembayaran belum dibuka, jadi paket di bawah belum bisa dibeli.
              </p>
            )}
            {groups.map((g, i) => (
              <section
                key={g.id}
                aria-labelledby={`family-${g.id}`}
                className={i > 0 ? "border-t border-[var(--line)]" : ""}
              >
                <div className="px-4 pb-2 pt-6 lg:px-6">
                  <h3 id={`family-${g.id}`} className="tk-display text-[20px] leading-tight text-[var(--ink)]">
                    {g.name}
                  </h3>
                  <p className="mt-1 font-mono text-[13px] text-[var(--muted)] [overflow-wrap:anywhere]">
                    {g.models.length > 0 ? g.models.join(", ") : "Daftar model belum tersedia"}
                  </p>
                </div>
                <ul>
                  {g.tokens.map((p) => (
                    <PackageRow key={p.id} pkg={p} discount={discountPct(p, g.base)} onSale={onSale} limits={offerLimits(p, limits)} />
                  ))}
                </ul>
                {g.days.map((p) => (
                  <DaysAddOn key={p.id} pkg={p} family={g.name} />
                ))}
              </section>
            ))}
            <p className="border-t border-[var(--line)] px-4 py-4 text-[13px] leading-relaxed text-[var(--muted)] lg:px-6">
              Saldo setiap family terpisah. Token yang dibeli untuk satu family hanya bisa dipakai di model family itu dan
              tidak bisa dipindah ke family lain. Daftar model setiap family dapat berubah sewaktu-waktu. Rinciannya ada di{" "}
              <a href="/ketentuan#paket-token" className={LINK}>ketentuan Paket Token</a>.
            </p>
          </>
        )}
      </TkSection>

      <TkSection label="model" flush>
        <div className="px-4 pb-6 lg:px-6 lg:pt-8">
          <TkHeading title="Model per family" />
        </div>
        {q.isLoading ? (
          <TkLoader label="Memuat model" className="px-4 pb-8 lg:px-6" />
        ) : q.isError ? (
          <p role="alert" className="px-4 pb-8 text-[14px] text-[var(--muted)] lg:px-6">Daftar model gagal dimuat. Coba muat ulang halaman.</p>
        ) : groups.length === 0 ? (
          <p className="px-4 pb-8 text-[14px] text-[var(--muted)] lg:px-6">Daftar model belum tersedia.</p>
        ) : (
          groups.map((g) => (
            <div key={g.id}>
              <p className="border-t border-[var(--line)] px-4 py-2.5 text-[13px] font-semibold text-[var(--ink)] lg:px-6">{g.name}</p>
              {g.models.length === 0 ? (
                <p className="border-t border-[var(--line)] px-4 py-3 text-[14px] text-[var(--muted)] lg:px-6">Belum ada model.</p>
              ) : (
                <ul aria-label={`Model ${g.name}`}>
                  {g.models.map((m) => {
                    const maker = modelMaker(m);
                    return (
                      <li key={m} className="flex min-h-14 items-center gap-3 border-t border-[var(--line)] px-4 py-2.5 lg:px-6">
                        <MakerLogo maker={maker} />
                        <span className="min-w-0 flex-1 font-mono text-[14px] text-[var(--ink)] [overflow-wrap:anywhere]">{m}</span>
                        {maker && <span className="shrink-0 text-[13px] text-[var(--muted)]">{maker.label}</span>}
                      </li>
                    );
                  })}
                </ul>
              )}
            </div>
          ))
        )}
      </TkSection>
    </PublicLayout>
  );
}

type Limits = { rpm: number | null; concurrency: number | null };

function offerLimits(p: TokenOffer, plan: Limits): Limits {
  return {
    rpm: p.rpm_limit !== undefined ? p.rpm_limit : plan.rpm,
    concurrency: p.concurrency_limit !== undefined ? p.concurrency_limit : plan.concurrency,
  };
}

const COUNT = new Intl.NumberFormat("id-ID");

function PackageRow({ pkg: p, discount, onSale, limits }: { pkg: TokenOffer; discount: number; onSale: boolean; limits: Limits }) {
  return (
    <li
      className={`grid gap-5 border-t border-[var(--line)] px-4 py-6 md:grid-cols-[1fr_1.2fr_160px] md:items-center lg:px-6 ${
        p.featured ? "bg-[var(--paper)]" : ""
      }`}
    >
      <div>
        <div className="flex flex-wrap items-center gap-2">
          <h4 className="text-[14px] text-[var(--muted)]">{p.name}</h4>
          {p.featured && (
            <span className="bg-[var(--tag-bg)] px-2 py-0.5 text-[12px] text-[var(--tag-ink)]">Rekomendasi</span>
          )}
        </div>
        <p className="tk-display mt-2 text-[22px] leading-tight text-[var(--ink)]">{tokenAmount(p.tokens)} token</p>
        <p className="mt-1 text-[16px] font-semibold tabular-nums text-[var(--ink)]">{formatIDR(p.price_idr)}</p>
      </div>
      <dl className="space-y-1 text-[13px]">
        <div className="flex justify-between gap-3">
          <dt className="text-[var(--muted)]">Per 1 juta token</dt>
          <dd className="tabular-nums text-[var(--ink)]">{formatIDR(pricePerMillion(p))}</dd>
        </div>
        <div className="flex justify-between gap-3">
          <dt className="text-[var(--muted)]">Masa aktif</dt>
          <dd className="tabular-nums text-[var(--ink)]">{p.days} hari</dd>
        </div>
        {limits.rpm != null && (
          <div className="flex justify-between gap-3">
            <dt className="text-[var(--muted)]">Request per menit</dt>
            <dd className="tabular-nums text-[var(--ink)]">{COUNT.format(limits.rpm)} RPM</dd>
          </div>
        )}
        {limits.concurrency != null && (
          <div className="flex justify-between gap-3">
            <dt className="text-[var(--muted)]">Concurrent request</dt>
            <dd className="tabular-nums text-[var(--ink)]">{COUNT.format(limits.concurrency)}</dd>
          </div>
        )}
        {discount > 0 && (
          <div className="flex justify-between gap-3">
            <dt className="text-[var(--muted)]">Dibanding paket terkecil</dt>
            <dd className="font-medium tabular-nums text-[var(--green)]">Hemat {discount}%</dd>
          </div>
        )}
      </dl>
      {onSale ? (
        <a href={`${BUY_URL}?package=${encodeURIComponent(p.id)}`} className={p.featured ? PRIMARY : SECONDARY}>
          Pilih {p.name}
        </a>
      ) : (
        <span aria-disabled="true" className={DISABLED}>Belum dibuka</span>
      )}
    </li>
  );
}

function DaysAddOn({ pkg: p, family }: { pkg: TokenOffer; family: string }) {
  return (
    <div className="border-t border-[var(--line)] px-4 py-6 lg:px-6">
      <p className="text-[14px] font-semibold text-[var(--ink)]">
        Tambahan: {p.name}, <span className="tabular-nums">{formatIDR(p.price_idr)}</span>
      </p>
      <p className="mt-1 text-[14px] leading-relaxed text-[var(--muted)]">
        Memperpanjang masa aktif {family} {p.days} hari tanpa menambah token. Hanya bisa dibeli saat saldo {family} masih aktif.
      </p>
    </div>
  );
}

type Maker = { label: string; icon: string };

// Model-name prefix -> the model's maker, for the logo next to each model.
// Chain names are admin-chosen, so an unknown prefix shows a neutral tile.
const MAKERS: { match: RegExp; maker: Maker }[] = [
  { match: /^(gpt|o\d|chatgpt|codex)/i, maker: { label: "OpenAI", icon: "/providers/openai.png" } },
  { match: /^deepseek/i, maker: { label: "DeepSeek", icon: "/providers/deepseek.png" } },
  { match: /^(kimi|moonshot)/i, maker: { label: "Moonshot AI", icon: "/providers/kimi.png" } },
  { match: /^(glm|zhipu|z-ai)/i, maker: { label: "Zhipu AI", icon: "/providers/glm.png" } },
  { match: /^(qwen|qwq)/i, maker: { label: "Qwen", icon: "/providers/qwen.png" } },
  { match: /^(claude|anthropic)/i, maker: { label: "Anthropic", icon: "/providers/anthropic.png" } },
  { match: /^(gemini|gemma)/i, maker: { label: "Google", icon: "/providers/gemini.png" } },
  { match: /^grok/i, maker: { label: "xAI", icon: "/providers/xai.png" } },
  { match: /^(mistral|codestral|magistral|devstral)/i, maker: { label: "Mistral", icon: "/providers/mistral.png" } },
  { match: /^minimax/i, maker: { label: "MiniMax", icon: "/providers/minimax.png" } },
  { match: /^mimo/i, maker: { label: "Xiaomi", icon: "/providers/xiaomi-mimo.png" } },
];

function modelMaker(model: string): Maker | null {
  const name = model.trim().replace(/^[^/]*\//, "");
  return MAKERS.find((f) => f.match.test(name))?.maker ?? null;
}

function MakerLogo({ maker }: { maker: Maker | null }) {
  const [failed, setFailed] = useState(false);
  if (!maker || failed) {
    return (
      <span
        className="inline-flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border border-[var(--line)] bg-[var(--soft)] text-[var(--muted)]"
        aria-hidden="true"
      >
        <Cpu className="h-4 w-4" strokeWidth={1.75} />
      </span>
    );
  }
  return (
    <span className="inline-flex h-8 w-8 shrink-0 items-center justify-center overflow-hidden rounded-lg border border-[var(--line)] bg-white" aria-hidden="true">
      <img src={maker.icon} alt="" width={32} height={32} className="h-full w-full object-contain p-1" onError={() => setFailed(true)} />
    </span>
  );
}
