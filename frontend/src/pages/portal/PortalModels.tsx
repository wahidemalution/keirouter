import { copy, usePublicLanguage } from "../../lib/portalCopy";
import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { fetchPortalModels, fetchPortalStatus, type PortalModelPrice } from "../../lib/api";
import { groupByVendor } from "../../lib/modelVendor";
import { Badge } from "../../components/ui";
import { portal } from "../../lib/portalRoutes";
import {
  Empty, LoadError, ModelTabs, PageHeader, PanelCard, PromptSelect, ProviderIcon, TD, TH, THEAD, TEXT_LINK, Spinner,
} from "./components";
import { LINK_BUTTON } from "./tokenPackage";

const fmtPerM = (n: number) =>
  `$${n.toLocaleString("en-US", { minimumFractionDigits: 2, maximumFractionDigits: n > 0 && n < 0.01 ? 6 : 4 })}`;

export function PortalModelsPage() {
  usePublicLanguage();
  const { data: status, isLoading: statusLoading } = useQuery({
    queryKey: ["portal-status"],
    queryFn: fetchPortalStatus,
    retry: false,
  });
  const hasKey = !!status?.has_key;

  const prices = useQuery({ queryKey: ["portal-models"], queryFn: fetchPortalModels, enabled: hasKey });

  if (statusLoading) return <Spinner />;
  if (!status) return <LoadError message={copy("Gagal memuat status portal", "Failed to load portal status")} />;

  if (status.has_key === false) {
    return (
      <div className="tk-page">
        <PageHeader title={copy("Model", "Models")} />
        <Empty
          title={copy("Belum punya API key", "No API key yet")}
          hint={copy("Buat API key untuk melihat model dan harganya.", "Create an API key to see your models and their prices.")}
          action={<Link to={portal("/key")} className={LINK_BUTTON}>{copy("Buat API key", "Create an API key")}</Link>}
        />
      </div>
    );
  }

  return (
    <div className="tk-page">
      <PageHeader
        title={copy("Model", "Models")}
        subtitle={
          <>
            {copy("Model yang bisa dipakai key ini dan harga terbaiknya. Lihat pemakaian setiap model di halaman", "Browse the models available to this key and their best rates. Track per-model usage on the")}{" "}
            <Link to={portal("/usage")} className={TEXT_LINK}>{copy("Pemakaian", "Usage")}</Link>{copy(".", " page.")}</>
        }
      />
      <ModelTabs />

      {prices.isLoading ? (
        <Spinner />
      ) : prices.isError ? (
        <LoadError message={prices.error instanceof Error ? prices.error.message : copy("Gagal memuat model", "Failed to load models")} />
      ) : (prices.data?.models.length ?? 0) === 0 ? (
        <Empty title={copy("Belum ada model", "No models available")} hint={copy("Key ini belum dapat menggunakan model apa pun.", "This key has no models it may call yet.")} />
      ) : (
        <PriceSection models={prices.data!.models} />
      )}
    </div>
  );
}

function PriceSection({ models }: { models: PortalModelPrice[] }) {
  usePublicLanguage();
  const groups = useMemo(() => groupByVendor(models), [models]);
  const [active, setActive] = useState<string | null>(null);
  const shown = active ? groups.filter((g) => g.id === active) : groups;

  return (
    <PanelCard
      title={copy("Model & harga", "Models and prices")}
      count={models.length}
      subtitle={copy("Harga terbaik per 1 juta token. Model harga pasar menampilkan penawaran termurah saat ini.", "Best price per 1M tokens. Market-priced models show today's cheapest offer.")}
    >
      {groups.length > 1 && (
        <div className="border-t border-line">
          <PromptSelect label={copy("penyedia", "provider")} value={active ?? ""} onChange={(v) => setActive(v || null)}>
            <option value="">{copy("Semua (", "All (")}{models.length})</option>
            {groups.map((g) => (
              <option key={g.id} value={g.id}>{g.label} ({g.models.length})</option>
            ))}
          </PromptSelect>
        </div>
      )}
      {/* Phones get stacked cards: four price columns do not fit 375px. */}
      <div className="border-t border-line sm:hidden">
        {shown.map((g) => (
          <section key={g.id} aria-label={g.label} className="border-b border-line last:border-b-0">
            <h3 className="bg-subtle px-4 py-2 text-[12px] font-medium text-fg-muted">
              {g.label} <span className="tabular-nums">· {g.models.length}</span>
            </h3>
            <ul className="divide-y divide-line">
              {g.models.map((m) => (
                <PriceCard key={m.name} m={m} iconId={g.id} />
              ))}
            </ul>
          </section>
        ))}
      </div>
      <div className="hidden overflow-x-auto sm:block">
        <table className="w-full min-w-[640px] text-[13px]">
          <thead className={THEAD}>
            <tr>
              <th scope="col" className={`${TH} text-left`}>Model</th>
              <th scope="col" className={`${TH} text-right`}>{copy("Input termurah", "Best price, input")}</th>
              <th scope="col" className={`${TH} text-right`}>{copy("Output termurah", "Best price, output")}</th>
              <th scope="col" className={`${TH} text-right`}>{copy("Diskon", "Discount")}</th>
            </tr>
          </thead>
          {shown.map((g) => (
            <tbody key={g.id} className="divide-y divide-line border-b border-line last:border-b-0">
              <tr className="bg-subtle">
                <th scope="rowgroup" colSpan={4} className="px-4 py-2 text-left text-[12px] font-medium text-fg-muted lg:px-6">
                  {g.label} <span className="tabular-nums">· {g.models.length}</span>
                </th>
              </tr>
              {g.models.map((m) => (
                <PriceRow key={m.name} m={m} iconId={g.id} />
              ))}
            </tbody>
          ))}
        </table>
      </div>
    </PanelCard>
  );
}

function PriceRow({ m, iconId }: { m: PortalModelPrice; iconId: string }) {
  usePublicLanguage();
  const live = m.price_basis === "live";
  const pct = m.discount_up_to_pct ?? 0;
  return (
    <tr className="transition-colors hover:bg-hover">
      <td className={TD}>
        <div className="flex items-center gap-2.5">
          <ProviderIcon provider={iconId} className="h-7 w-7" />
          <span className="truncate font-mono text-[12.5px] text-fg">{m.name}</span>
        </div>
      </td>
      {m.sold_out ? (
        <td colSpan={3} className={`${TD} text-right text-fg-muted`}>{copy("Tidak tersedia", "Sold out")}</td>
      ) : (
        <>
          <PriceCell value={m.input_per_m} official={m.official_input_per_m} max={live ? m.max_input_per_m : null} />
          <PriceCell value={m.output_per_m} official={m.official_output_per_m} max={live ? m.max_output_per_m : null} />
          <td className={`${TD} text-right`}>
            {pct > 0 ? <DiscountBadge pct={pct} live={live} /> : <span className="text-fg-muted">{copy("Tidak ada", "None")}</span>}
          </td>
        </>
      )}
    </tr>
  );
}

function PriceCard({ m, iconId }: { m: PortalModelPrice; iconId: string }) {
  usePublicLanguage();
  const live = m.price_basis === "live";
  const pct = m.discount_up_to_pct ?? 0;
  return (
    <li className="px-4 py-3">
      <div className="flex items-center gap-2.5">
        <ProviderIcon provider={iconId} className="h-7 w-7" />
        <span className="min-w-0 flex-1 truncate font-mono text-[12.5px] text-fg">{m.name}</span>
        {!m.sold_out && pct > 0 && <DiscountBadge pct={pct} live={live} />}
      </div>
      {m.sold_out ? (
        <p className="mt-2 text-[12.5px] text-fg-muted">{copy("Tidak tersedia", "Sold out")}</p>
      ) : (
        <dl className="mt-2 grid grid-cols-2 gap-3">
          <div>
            <dt className="text-[11.5px] text-fg-muted">{copy("Input termurah", "Best price, input")}</dt>
            <dd><PriceLines value={m.input_per_m} official={m.official_input_per_m} max={live ? m.max_input_per_m : null} /></dd>
          </div>
          <div>
            <dt className="text-[11.5px] text-fg-muted">{copy("Output termurah", "Best price, output")}</dt>
            <dd><PriceLines value={m.output_per_m} official={m.official_output_per_m} max={live ? m.max_output_per_m : null} /></dd>
          </div>
        </dl>
      )}
    </li>
  );
}

function DiscountBadge({ pct, live }: { pct: number; live: boolean }) {
  usePublicLanguage();
  return (
    <Badge tone="success" title={live ? copy("Perkiraan terbaik: penawaran termurah dibanding harga resmi", "Best case: the cheapest offer against the official price") : copy("Dibanding harga resmi", "Off the official price")}>
      {live ? copy(`Hemat hingga ${pct}%`, `Up to ${pct}% off`) : copy(`Hemat ${pct}%`, `${pct}% off`)}
    </Badge>
  );
}

function PriceCell(props: { value: number; official: number | null; max: number | null }) {
  usePublicLanguage();
  return (
    <td className={`${TD} text-right align-top`}>
      <PriceLines {...props} />
    </td>
  );
}

// The best price, the official price it beats, and for market prices the
// most a request can cost now (skipped when it repeats the official price).
function PriceLines({ value, official, max }: { value: number; official: number | null; max: number | null }) {
  usePublicLanguage();
  return (
    <>
      <div className="font-mono text-[12.5px] font-medium tabular-nums text-fg">{fmtPerM(value)}</div>
      {official != null && official > value && (
        <div className="font-mono text-[11.5px] tabular-nums text-fg-muted">
          <span className="sr-only">{copy("Harga resmi ", "Official price ")}</span>
          <s>{fmtPerM(official)}</s>
        </div>
      )}
      {max != null && max > value && max !== official && (
        <div className="text-[11.5px] tabular-nums text-fg-muted">{copy("maks. ", "max ")}{fmtPerM(max)}</div>
      )}
    </>
  );
}
