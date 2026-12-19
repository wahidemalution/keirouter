// The model price list on /model, grouped by vendor with search and filters.

import { useMemo, useRef, useState, type ReactNode } from "react";
import { Check, Copy, Cpu } from "lucide-react";
import { ModelCapabilityIcons } from "./ModelCapabilityIcons";
import { ModelDetailDialog } from "./ModelDetailDialog";
import { TkLabel } from "./tk/TkLabel";
import { TkLoader } from "./tk/TkSpinner";
import type { PublicModel } from "../lib/publicApi";
import { familySlug } from "../lib/providerResolve";
import { modelDiscount } from "../lib/modelDiscount";
import { groupByVendor, vendorOf, type VendorGroup } from "../lib/modelVendor";
import { usePublicCopy } from "../lib/publicLanguage";
import { fmtCount, fmtRate } from "../lib/format";

export { familySlug, resolveProvider } from "../lib/providerResolve";

// Tries the provider's own brand PNG first, then the detected model family.
// Falls back to a generic icon so a missing logo never leaves an empty box.
export function ProviderLogo({ providerId, modelId }: { providerId: string; modelId: string }) {
  const candidates = useMemo(() => {
    const list = [`/providers/${providerId}.png`];
    const family = familySlug(modelId);
    if (family && family !== providerId) list.push(`/providers/${family}.png`);
    return list;
  }, [providerId, modelId]);
  const [idx, setIdx] = useState(0);
  return (
    <span className="flex h-full w-full items-center justify-center text-[var(--muted)]">
      {idx < candidates.length ? (
        <img
          src={candidates[idx]}
          alt=""
          className="h-full w-full object-contain"
          loading="lazy"
          onError={() => setIdx((i) => i + 1)}
        />
      ) : (
        <Cpu className="h-6 w-6" aria-hidden="true" />
      )}
    </span>
  );
}

const fmtCompact = new Intl.NumberFormat("id-ID", { notation: "compact", maximumFractionDigits: 1 });

export { fmtRate, fmtCount };
export const fmtShort = (n: number) => (n > 0 ? fmtCompact.format(n) : "0");

// Context windows read as "1M", "1,05M" or "128K". Exact binary sizes
// (1048576, 131072) round to their familiar names.
export const fmtContext = (tokens: number, locale = "id-ID") => {
  const fmt = (n: number, unit: string) => `${n.toLocaleString(locale, { maximumFractionDigits: 2 })}${unit}`;
  if (tokens >= 1_000_000) return tokens % 1_048_576 === 0 ? fmt(tokens / 1_048_576, "M") : fmt(tokens / 1_000_000, "M");
  if (tokens >= 1_000) return tokens % 1_024 === 0 ? fmt(tokens / 1_024, "K") : fmt(tokens / 1_000, "K");
  return tokens.toLocaleString(locale);
};

const FOCUS = "focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--green)]";

/** Logo, model ID (click to copy), then context size and capabilities. */
function ModelName({ model }: { model: PublicModel }) {
  const { t, locale, count } = usePublicCopy();
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(model.model_id);
      setCopied(true);
      setTimeout(() => setCopied(false), 1400);
    } catch {
      /* clipboard unavailable */
    }
  };
  return (
    <div className="flex min-w-0 items-center gap-3">
      <span className="h-8 w-8 shrink-0 border border-[var(--line)] bg-[var(--bg)] p-1">
        <ProviderLogo providerId={model.provider_id} modelId={model.model_id} />
      </span>
      <div className="min-w-0">
        <button
          type="button"
          onClick={copy}
          title={t("Salin ID model", "Copy model ID")}
          aria-label={t(`Salin ID model ${model.model_id}`, `Copy model ID ${model.model_id}`)}
          className={`group flex min-h-11 max-w-full items-center gap-2 text-left sm:min-h-8 ${FOCUS}`}
        >
          <span className="min-w-0 font-mono text-[14px] font-semibold text-[var(--ink)] [overflow-wrap:anywhere] group-hover:underline group-active:text-[var(--green)]">
            {model.model_id}
          </span>
          {copied ? (
            <Check className="h-3.5 w-3.5 shrink-0 text-[var(--ok)]" aria-hidden="true" />
          ) : (
            <Copy className="h-3.5 w-3.5 shrink-0 text-[var(--muted)] group-hover:text-[var(--ink)]" aria-hidden="true" />
          )}
          <span className="sr-only" aria-live="polite">{copied ? t("Tersalin", "Copied") : ""}</span>
        </button>
        <div className="flex min-h-[18px] flex-wrap items-center gap-x-3 text-[12px] text-[var(--muted)]">
          {model.context_tokens ? (
            <span title={t(`Konteks ${count(model.context_tokens)} token`, `${count(model.context_tokens)} token context`)}>{t(`${fmtContext(model.context_tokens, locale)} konteks`, `${fmtContext(model.context_tokens, locale)} context`)}</span>
          ) : null}
          <ModelCapabilityIcons capabilities={model.capabilities} bare />
        </div>
      </div>
    </div>
  );
}

// The best price, the official price it beats, and for market prices the
// most a request can cost now (skipped when it repeats the official price).
function PriceLines({ value, official, max }: { value: number; official?: number | null; max?: number | null }) {
  const { t, rate: fmtRate } = usePublicCopy();
  return (
    <>
      <span className="block text-[14px] font-semibold text-[var(--ink)]">{fmtRate(value)}</span>
      {official != null && official > value && (
        <span className="block text-[12px] text-[var(--muted)]">
          <span className="sr-only">{t("Harga resmi ", "Official rate ")}</span>
          <s>{fmtRate(official)}</s>
        </span>
      )}
      {max != null && max > value && max !== official && (
        <span className="block text-[12px] text-[var(--muted)]">{t("maks.", "max.")} {fmtRate(max)}</span>
      )}
    </>
  );
}

// A market price's discount is only the best case, and labelled as such.
function Discount({ model }: { model: PublicModel }) {
  const { t } = usePublicCopy();
  const live = model.price_basis === "live";
  const pct = modelDiscount(model);
  if (pct <= 0) return <span className="text-[var(--muted)]">-</span>;
  return (
    <span
      className="whitespace-nowrap text-[var(--ok)]"
      title={live ? t("Diskon terbesar saat ini untuk penawaran termurah", "Highest current discount for the lowest-priced offer") : t("Dibanding harga resmi model", "Compared with the official model rate")}
    >
      {live ? t(`Hingga ${pct}%`, `Up to ${pct}% off`) : t(`${pct}% hemat`, `${pct}% off`)}
      <span className="sr-only">{t(" dari harga resmi", " compared with official rates")}</span>
    </span>
  );
}

// Each row owns its popup, mounted only while open.
function DetailButton({ model }: { model: PublicModel }) {
  const { t } = usePublicCopy();
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLButtonElement>(null);
  if (model.sold_out || model.has_detail !== true) return null;
  return (
    <>
      <button
        ref={ref}
        type="button"
        aria-haspopup="dialog"
        onClick={() => setOpen(true)}
        className={`min-h-11 whitespace-pre px-2 font-mono text-[13px] text-[var(--ink)] hover:bg-[var(--ink)] hover:text-[var(--bg)] active:opacity-80 ${FOCUS}`}
      >
        [ {t("detail", "details")}<span className="sr-only"> {model.model_id}</span> ]
      </button>
      {open && <ModelDetailDialog model={model.name} open onClose={() => setOpen(false)} returnFocusRef={ref} />}
    </>
  );
}


const CELL = "px-3 py-3 text-right align-top font-mono whitespace-nowrap tabular-nums";

function ModelRow({ model: m }: { model: PublicModel }) {
  const { t, rate: fmtRate } = usePublicCopy();
  const live = m.price_basis === "live";
  return (
    <tr className="border-t border-[var(--line)] transition-colors hover:bg-[var(--paper)]">
      <th scope="row" className="py-2 pl-4 pr-3 text-left font-normal lg:pl-6"><ModelName model={m} /></th>
      {m.sold_out ? (
        <td colSpan={5} className="py-3 pl-3 pr-4 text-right text-[var(--muted)] lg:pr-6">{t("Belum ada penawaran yang memenuhi batas harga.", "No available offers meet the price limit.")}</td>
      ) : (
        <>
          <td className={CELL}><PriceLines value={m.input_per_m} official={m.official_input_per_m} max={live ? m.max_input_per_m : null} /></td>
          <td className={CELL}><PriceLines value={m.output_per_m} official={m.official_output_per_m} max={live ? m.max_output_per_m : null} /></td>
          <td className={`${CELL} text-[12px] text-[var(--muted)]`}>
            <span className="block whitespace-nowrap">{t("cache baca", "cache read")} {fmtRate(m.cached_per_m)}</span>
            <span className="block whitespace-nowrap">{t("cache tulis", "cache write")} {fmtRate(m.cache_write_per_m)}</span>
          </td>
          <td className={CELL}><Discount model={m} /></td>
          <td className="py-2 pl-1 pr-2 text-right align-top lg:pr-4"><DetailButton model={m} /></td>
        </>
      )}
    </tr>
  );
}

function ModelItem({ model: m }: { model: PublicModel }) {
  const { t, rate: fmtRate } = usePublicCopy();
  const live = m.price_basis === "live";
  return (
    <li className="border-t border-[var(--line)] px-4 py-3">
      <ModelName model={m} />
      {m.sold_out ? (
        <p className="mt-2 text-[13px] text-[var(--muted)]">{t("Belum ada penawaran yang memenuhi batas harga.", "No available offers meet the price limit.")}</p>
      ) : (
        <>
          <dl className="mt-3 grid grid-cols-2 gap-3 @min-[560px]:grid-cols-4 font-mono text-[12px] tabular-nums">
            <div>
              <dt className="text-[var(--muted)]">Input</dt>
              <dd><PriceLines value={m.input_per_m} official={m.official_input_per_m} max={live ? m.max_input_per_m : null} /></dd>
            </div>
            <div>
              <dt className="text-[var(--muted)]">Output</dt>
              <dd><PriceLines value={m.output_per_m} official={m.official_output_per_m} max={live ? m.max_output_per_m : null} /></dd>
            </div>
            <div>
              <dt className="text-[var(--muted)]">{t("Cache baca", "Cache read")}</dt>
              <dd className="text-[var(--ink)]">{fmtRate(m.cached_per_m)}</dd>
            </div>
            <div>
              <dt className="text-[var(--muted)]">{t("Cache tulis", "Cache write")}</dt>
              <dd className="text-[var(--ink)]">{fmtRate(m.cache_write_per_m)}</dd>
            </div>
          </dl>
          <div className="mt-1 flex min-h-11 items-center justify-between gap-3 font-mono text-[13px]">
            <Discount model={m} />
            <DetailButton model={m} />
          </div>
        </>
      )}
    </li>
  );
}

const TH = "px-3 py-3 text-right font-normal whitespace-nowrap";

/** Price list. Groups with a label get a heading row above their models. */
function ModelList({ groups }: { groups: VendorGroup<PublicModel>[] }) {
  const { t, count: fmtCount } = usePublicCopy();
  const heading = (g: VendorGroup<PublicModel>): ReactNode => (
    <>{g.label} <span className="tabular-nums">· {fmtCount(g.models.length)}</span></>
  );
  return (
    // Sized by its own box, not the screen: the side columns around it differ
    // per page. Under 860px the price columns would squeeze the model names.
    <div className="@container">
      <div className="@min-[860px]:hidden">
        {groups.map((g) => (
          <section key={g.id} aria-label={g.label || undefined}>
            {g.label && <h2 className="border-t border-[var(--line)] bg-[var(--soft)] px-4 py-2 text-[13px] text-[var(--muted)]">{heading(g)}</h2>}
            <ul>{g.models.map((m) => <ModelItem key={m.model_id} model={m} />)}</ul>
          </section>
        ))}
      </div>
      <div className="hidden @min-[860px]:block">
        <table className="w-full text-[13px]">
          <thead className="text-[12px] text-[var(--muted)]">
            <tr>
              <th scope="col" className="py-3 pl-4 pr-3 text-left font-normal lg:pl-6">Model</th>
              <th scope="col" className={TH}>Input</th>
              <th scope="col" className={TH}>Output</th>
              <th scope="col" className={TH}>Cache</th>
              <th scope="col" className={TH}>{t("Diskon", "Savings")}</th>
              <th scope="col"><span className="sr-only">{t("Detail", "Details")}</span></th>
            </tr>
          </thead>
          {groups.map((g) => (
            <tbody key={g.id}>
              {g.label && (
                <tr className="border-t border-[var(--line)] bg-[var(--soft)]">
                  <th scope="rowgroup" colSpan={6} className="px-4 py-2 text-left font-normal text-[var(--muted)] lg:px-6">{heading(g)}</th>
                </tr>
              )}
              {g.models.map((m) => <ModelRow key={m.model_id} model={m} />)}
            </tbody>
          ))}
        </table>
      </div>
    </div>
  );
}

function FilterButton({ active, onClick, count, children }: { active: boolean; onClick: () => void; count: number; children: ReactNode }) {
  const { count: fmtCount } = usePublicCopy();
  return (
    <button
      type="button"
      aria-pressed={active}
      onClick={onClick}
      className={`flex min-h-10 w-full items-baseline gap-2 px-6 py-2.5 text-left text-[14px] transition-colors ${FOCUS} ${
        active
          ? "bg-[var(--ink)] font-semibold text-[var(--bg)]"
          : "text-[var(--muted)] hover:bg-[var(--paper)] hover:text-[var(--ink)] active:bg-[var(--soft)]"
      }`}
    >
      <span className="min-w-0 [overflow-wrap:anywhere]">{children}</span>
      <span className="min-w-3 flex-1 border-b border-dotted border-current opacity-50" aria-hidden="true" />
      <span className="font-mono text-[13px] tabular-nums">{fmtCount(count)}</span>
    </button>
  );
}

// A labelled field that fills its cell, like a prompt: "$ cari ...".
// The focus look is in styles/tk.css (.tk-prompt).
const PROMPT = "tk-prompt flex min-h-14 items-center gap-3 px-4 lg:px-6";
const PROMPT_FIELD = "tk-prompt-field h-11 min-w-0 flex-1 bg-transparent text-[16px] text-[var(--ink)] placeholder:text-[var(--muted)] lg:text-[14px]";

/** The /model list. Search matches name, model ID and vendor label. */
export function ModelBrowser({ models, loading = false }: { models: PublicModel[]; loading?: boolean }) {
  const { t, count: fmtCount } = usePublicCopy();
  const [vendor, setVendor] = useState<string | null>(null);
  const [query, setQuery] = useState("");
  const vendors = useMemo(() => groupByVendor(models), [models]);
  const groups = useMemo(() => {
    const q = query.trim().toLowerCase();
    const found = models.filter((m) => {
      const v = vendorOf(m);
      if (vendor && v.id !== vendor) return false;
      return !q || [m.name, m.model_id, v.label].some((text) => text.toLowerCase().includes(q));
    });
    return groupByVendor(found);
  }, [models, vendor, query]);
  const shown = groups.reduce((n, g) => n + g.models.length, 0);

  // A short result would leave someone who had scrolled down at the footer.
  const topRef = useRef<HTMLDivElement>(null);
  const backToTop = () => {
    const top = topRef.current;
    if (top && top.getBoundingClientRect().top < 0) top.scrollIntoView({ block: "start" });
  };
  const pickVendor = (id: string | null) => {
    setVendor(id);
    backToTop();
  };
  const search = (text: string) => {
    setQuery(text);
    backToTop();
  };

  if (loading) {
    return (
      // Screen-high, so the footer starts out of view and the list cannot push it.
      <div className="min-h-dvh border-t border-[var(--line)] pt-32 text-center">
        <TkLoader label={t("Memuat model", "Loading models")} />
      </div>
    );
  }
  if (models.length === 0) {
    return <p className="border-t border-[var(--line)] px-4 py-12 text-center text-sm text-[var(--muted)]">{t("Belum ada model tersedia.", "No models are available right now.")}</p>;
  }

  return (
    // At least a screen high, so a short result leaves the search in place.
    <div ref={topRef} className="tk-row min-h-[calc(100dvh-var(--tk-header))] scroll-mt-(--tk-header) min-[72rem]:grid min-[72rem]:grid-cols-[var(--tk-rail)_minmax(0,1fr)]">
      {/* From 72rem, where the frame is full width, the providers are a side
          list that stays in view; below that they are one select, so they
          never wrap into rows. */}
      <div
        role="group"
        aria-label={t("Filter model berdasarkan provider", "Filter models by provider")}
        className="hidden pb-4 min-[72rem]:sticky min-[72rem]:top-(--tk-header) min-[72rem]:block min-[72rem]:max-h-[calc(100dvh-var(--tk-header))] min-[72rem]:self-start min-[72rem]:overflow-y-auto"
      >
        <div className="flex min-h-14 items-center px-6"><TkLabel>{t("provider", "provider")}</TkLabel></div>
        <FilterButton active={vendor === null} onClick={() => pickVendor(null)} count={models.length}>{t("Semua", "All")}</FilterButton>
        {vendors.map((v) => (
          <FilterButton key={v.id} active={vendor === v.id} onClick={() => pickVendor(v.id)} count={v.models.length}>
            {v.label}
          </FilterButton>
        ))}
      </div>

      <div className="min-w-0 min-[72rem]:border-l min-[72rem]:border-[var(--line)]">
        {/* Stays under the header while the list scrolls. On phones only the
            search does, to leave room for the models: `contents` lets it
            stick past this box. */}
        <div className="max-sm:contents sm:sticky sm:top-(--tk-header) sm:z-10 sm:grid sm:grid-cols-2 sm:border-b sm:border-[var(--line)] sm:bg-[var(--bg)] min-[72rem]:grid-cols-1">
          <label className={`${PROMPT} max-sm:sticky max-sm:top-(--tk-header) max-sm:z-10 max-sm:border-b max-sm:border-[var(--line)] max-sm:bg-[var(--bg)]`}>
            <TkLabel>{t("cari", "search")}</TkLabel>
            <input
              type="search"
              value={query}
              onChange={(e) => search(e.target.value)}
              placeholder={t("Cari model atau provider…", "Search models or providers…")}
              className={PROMPT_FIELD}
            />
          </label>
          <label className={`${PROMPT} border-[var(--line)] max-sm:border-b sm:border-l min-[72rem]:hidden`}>
            <TkLabel>{t("provider", "provider")}</TkLabel>
            <select value={vendor ?? ""} onChange={(e) => pickVendor(e.target.value || null)} className={PROMPT_FIELD}>
              <option value="">{t("Semua", "All")} ({fmtCount(models.length)})</option>
              {vendors.map((v) => (
                <option key={v.id} value={v.id}>{v.label} ({fmtCount(v.models.length)})</option>
              ))}
            </select>
          </label>
        </div>
        <p className="sr-only" aria-live="polite">{t(`Menampilkan ${fmtCount(shown)} dari ${fmtCount(models.length)} model`, `Showing ${fmtCount(shown)} of ${fmtCount(models.length)} ${models.length === 1 ? "model" : "models"}`)}</p>
        {/* The margin keeps a focused button clear of the header and search. */}
        <div className="[&_button]:scroll-mt-[calc(var(--tk-header)+64px)]">
          {shown === 0 ? (
            <p className="px-4 py-12 text-center text-sm text-[var(--muted)]">{t("Tidak ada model yang cocok dengan pencarian ini.", "No models match your search.")}</p>
          ) : (
            <ModelList groups={groups} />
          )}
        </div>
      </div>
    </div>
  );
}
