import { useId, useRef, useState, type ReactNode } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ChevronDown, Lock } from "lucide-react";
import type { PortalModelProvider, PortalModelSettingsRow } from "../../lib/api";
import { formatCostUSD } from "../../lib/format";
import { copy } from "../../lib/portalCopy";
import type { PublicLanguage } from "../../lib/publicLanguage";
import { discountText, latencyText, offerLevels, type OfferLevel } from "../../lib/providerOffers";
import { Badge, Toggle } from "../ui";
import { useConfirm } from "../ui/confirm-dialog";

/** How often model settings pages refetch prices and offers while visible. */
export const MODEL_SETTINGS_POLL_MS = 15_000;

// Provider and final-fallback controls shared by the portal's Model Settings
// page and the admin key Routing tab. Each page names its own query key and
// write calls through a RowSettingsSource.

// Shared controls are 36px tall for a mouse; on touch screens they grow to 44px.
export const TOUCH = "[@media(pointer:coarse)]:min-h-11";

function formatPerM(v: number): string {
  if (v >= 0.01) return `$${v.toLocaleString("en-US", { minimumFractionDigits: 2, maximumFractionDigits: 4 })}`;
  return formatCostUSD(v);
}

// priceText renders "$in / $out per 1M", or null when neither price is known.
export function priceText(input: number | null, output: number | null): string | null {
  if (input == null && output == null) return null;
  const side = (v: number | null) => (v == null ? "n/a" : formatPerM(v));
  return `${side(input)} / ${side(output)} ${copy("per 1 juta", "per 1M")}`;
}

export function errorText(err: unknown): string {
  return err instanceof Error ? err.message : copy("Terjadi kesalahan. Coba lagi.", "Something went wrong. Try again.");
}

// fallbackOn is whether the fallback really runs, not the switch position: a
// fallback kept from before is on but does not run under a minimum discount.
export function fallbackOn(row: PortalModelSettingsRow): boolean {
  return row.has_fallback && row.fallback_runs;
}

// fallbackStopped is a switch that shows on for a fallback routing skips.
export function fallbackStopped(row: PortalModelSettingsRow): boolean {
  return row.has_fallback && row.final_fallback && !row.fallback_runs;
}

/** Where a page keeps its settings in the query cache and how it writes them. */
export interface RowSettingsSource {
  queryKey: readonly unknown[];
  setProvider: (model: string, provider: string, enabled: boolean) => Promise<PortalModelSettingsRow>;
  setFallback: (model: string, enabled: boolean) => Promise<PortalModelSettingsRow>;
}

// useRowSettings holds one model's provider and fallback writes. Both answer
// with the updated row, which goes straight into the cache before a refetch.
export function useRowSettings(row: PortalModelSettingsRow, source: RowSettingsSource) {
  const queryClient = useQueryClient();
  const confirm = useConfirm();
  const apply = (updated: PortalModelSettingsRow) => {
    queryClient.setQueryData<{ models: PortalModelSettingsRow[] }>(source.queryKey, (old) =>
      old ? { ...old, models: old.models.map((m) => (m.model === row.model ? updated : m)) } : old,
    );
    queryClient.invalidateQueries({ queryKey: source.queryKey });
  };
  const refetch = () => queryClient.invalidateQueries({ queryKey: source.queryKey });
  // One write per row at a time. The ref is set in the event handler itself,
  // so a second event before the re-render (key repeat, a fast double click)
  // already sees it; isPending would only change on a later tick.
  const writing = useRef(false);
  const done = () => {
    writing.current = false;
  };
  const provider = useMutation({
    mutationFn: (v: { id: string; enabled: boolean }) => source.setProvider(row.model, v.id, v.enabled),
    onSuccess: apply,
    onError: refetch,
    onSettled: done,
  });
  const fallback = useMutation({
    mutationFn: (enabled: boolean) => source.setFallback(row.model, enabled),
    onSuccess: apply,
    onError: refetch,
    onSettled: done,
  });

  const enabledCount = row.providers.filter((p) => p.enabled).length;
  // The switches stay enabled while a write runs (disabling the focused one
  // would drop keyboard focus to the page); they show busy instead.
  const busy = provider.isPending || fallback.isPending;

  async function toggleProvider(p: PortalModelProvider, next: boolean) {
    if (writing.current) return;
    // Turning off the last provider with no fallback leaves nothing to serve.
    if (!next && p.enabled && enabledCount === 1 && !fallbackOn(row)) {
      const ok = await confirm({
        title: copy("Matikan semua penyedia?", "Turn off every provider?"),
        description: (
          <>
            {copy("Request untuk", "Requests for")} <span className="break-all font-mono text-fg">{row.model}</span>{" "}
            {copy("akan gagal sampai salah satu penyedia atau final fallback dinyalakan lagi.", "will fail until you turn a provider or the final fallback back on.")}
          </>
        ),
        confirmLabel: copy("Matikan", "Turn off"),
        cancelLabel: copy("Tetap nyalakan", "Keep it on"),
        tone: "danger",
      });
      if (!ok || writing.current) return;
    }
    writing.current = true;
    fallback.reset();
    provider.mutate({ id: p.id, enabled: next });
  }

  async function setFallback(on: boolean) {
    if (writing.current) return;
    // With every provider off, the fallback is the only route left.
    if (!on && enabledCount === 0 && fallbackOn(row)) {
      const ok = await confirm({
        title: copy("Matikan final fallback?", "Turn off the final fallback?"),
        description: (
          <>
            {copy("Semua penyedia untuk", "Every provider for")} <span className="break-all font-mono text-fg">{row.model}</span>{" "}
            {copy("sedang mati, jadi request akan gagal sampai salah satu penyedia atau final fallback dinyalakan lagi.", "is off, so requests will fail until you turn a provider or the final fallback back on.")}
          </>
        ),
        confirmLabel: copy("Matikan", "Turn off"),
        cancelLabel: copy("Tetap nyalakan", "Keep it on"),
        tone: "danger",
      });
      if (!ok || writing.current) return;
    }
    writing.current = true;
    provider.reset();
    fallback.mutate(on);
  }

  return {
    enabledCount,
    busy,
    toggleProvider,
    providerError: provider.error,
    setFallback,
    fallbackError: fallback.error,
  };
}

export type RowSettings = ReturnType<typeof useRowSettings>;

// ToggleTarget widens a switch to a 44px square tap area. A label forwards
// its clicks to the switch it names, so the padding is live.
export function ToggleTarget({ htmlFor, children }: { htmlFor: string; children: ReactNode }) {
  return (
    <label htmlFor={htmlFor} className="flex min-h-11 min-w-11 shrink-0 cursor-pointer items-center has-[:disabled]:cursor-not-allowed justify-center">
      {children}
    </label>
  );
}

// ProvidersButton shows "2 of 3" and opens the row's provider list.
export function ProvidersButton({
  row, settings, open, panelId, onToggle,
}: {
  row: PortalModelSettingsRow;
  settings: RowSettings;
  open: boolean;
  panelId: string;
  onToggle: () => void;
}) {
  const none = settings.enabledCount === 0 && !fallbackOn(row);
  return (
    <div className="space-y-0.5">
      <button
        type="button"
        aria-expanded={open}
        aria-controls={panelId}
        onClick={onToggle}
        className={`-ml-2 inline-flex min-h-9 items-center gap-1.5 rounded-lg px-2 text-[13px] font-medium tabular-nums text-fg transition-colors hover:bg-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500 ${TOUCH}`}
      >
        {settings.enabledCount} {copy("dari", "of")} {row.providers.length}
        <span className="sr-only"> {copy("penyedia aktif untuk", "providers on for")} {row.model}</span>
        <ChevronDown
          className={`h-4 w-4 text-fg-muted transition-transform duration-150 ${open ? "rotate-180" : ""}`}
          aria-hidden="true"
        />
      </button>
      {none && <p className="text-[12px] font-medium text-bad">{copy("Semua request gagal", "Every request fails")}</p>}
    </div>
  );
}

export function FallbackControl({ row, settings }: { row: PortalModelSettingsRow; settings: RowSettings }) {
  const toggleId = useId();
  if (!row.has_fallback) return <span className="text-[12.5px] text-fg-muted">{copy("Tidak ada", "None")}</span>;
  return (
    <div className="space-y-0.5">
      <div className="-ml-1 flex items-center gap-1">
        <ToggleTarget htmlFor={toggleId}>
          <Toggle
            id={toggleId}
            checked={row.final_fallback}
            onChange={(on) => void settings.setFallback(on)}
            busy={settings.busy}
            label={copy(`Final fallback untuk ${row.model}`, `Final fallback for ${row.model}`)}
          />
        </ToggleTarget>
        <span className="text-[12.5px] text-fg-muted" aria-hidden="true">{row.final_fallback ? copy("Aktif", "On") : copy("Mati", "Off")}</span>
      </div>
      {fallbackStopped(row) && (
        <p className="max-w-56 text-[12px] text-warn">
          {copy("Sudah aktif sejak sebelumnya, tetapi tertahan diskon minimum. Matikan lalu nyalakan lagi agar berjalan dengan harga normal.", "On from before, but the minimum discount stops it. Turn it off and on again to let it run at the normal price.")}
        </p>
      )}
      {settings.fallbackError && <p role="alert" className="text-[12px] text-bad">{errorText(settings.fallbackError)}</p>}
    </div>
  );
}

function providerStatus(p: PortalModelProvider, lockedLabel: string): ReactNode {
  if (p.locked) {
    return (
      <Badge>
        <Lock className="h-3 w-3" aria-hidden="true" />
        {lockedLabel}
      </Badge>
    );
  }
  return p.available ? <Badge tone="success">{copy("Tersedia", "Available")}</Badge> : <Badge tone="warning">{copy("Belum ada penawaran", "No offer right now")}</Badge>;
}

function ProviderItem({
  p, model, settings, lockedLabel = copy("Dikunci admin", "Locked by admin"),
}: {
  p: PortalModelProvider;
  model: string;
  settings: RowSettings;
  lockedLabel?: string;
}) {
  const toggleId = useId();
  const nameId = `${toggleId}-name`;
  const infoId = `${toggleId}-info`;
  const offersId = `${toggleId}-offers`;
  const [showOffers, setShowOffers] = useState(false);
  const price = p.available ? priceText(p.input_per_m, p.output_per_m) : null;
  const discount = p.available ? discountText(p.discount_pct, copy("id", "en") as PublicLanguage) : null;
  const latency = latencyText(p.latency_p50_ms);
  const levels = p.available ? offerLevels(p) : [];
  const offerCount = levels.reduce((n, l) => n + l.count, 0);
  const open = showOffers && levels.length > 0;
  return (
    <li className="py-2">
      <div className="flex items-center justify-between gap-3">
        <div className="min-w-0 space-y-1">
          <p id={nameId} className="break-words text-[13px] font-medium text-fg">
            {p.name}
            <span className="sr-only"> {copy("untuk", "for")} {model}</span>
          </p>
          <div id={infoId} className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[12px] tabular-nums text-fg-muted">
            {providerStatus(p, lockedLabel)}
            {price && (
              <span>
                {copy("Harga terbaik", "Best price")}{" "}
                <span className="text-fg">{price}</span>
              </span>
            )}
            {discount && (
              <span className={p.discount_pct ? "font-medium text-ok" : undefined}>{discount}</span>
            )}
            {latency && <span>{copy("Median latensi", "Median latency")} {latency}</span>}
          </div>
        </div>
        <div className="flex shrink-0 items-center gap-1">
          {levels.length > 0 && (
            <button
              type="button"
              aria-expanded={open}
              aria-controls={offersId}
              onClick={() => setShowOffers((v) => !v)}
              className={`inline-flex min-h-9 items-center gap-1 rounded-lg px-2 text-[12.5px] font-medium text-fg-muted transition-colors hover:bg-hover hover:text-fg focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500 ${TOUCH}`}
            >
              {copy(`${offerCount} harga`, offerCount === 1 ? "1 price" : `${offerCount} prices`)}
              <span className="sr-only"> {copy(`di ${p.name} untuk ${model}`, `on ${p.name} for ${model}`)}</span>
              <ChevronDown
                className={`h-4 w-4 transition-transform duration-150 ${open ? "rotate-180" : ""}`}
                aria-hidden="true"
              />
            </button>
          )}
          <ToggleTarget htmlFor={toggleId}>
            <Toggle
              id={toggleId}
              checked={p.enabled}
              onChange={(next) => void settings.toggleProvider(p, next)}
              disabled={p.locked}
              busy={settings.busy && !p.locked}
              aria-labelledby={nameId}
              aria-describedby={infoId}
            />
          </ToggleTarget>
        </div>
      </div>
      {open && <OfferList levels={levels} id={offersId} />}
    </li>
  );
}

// OfferList shows every offer on one provider, cheapest first, so a customer
// can see the price range behind the best price. Long lists scroll.
function OfferList({ levels, id }: { levels: OfferLevel[]; id: string }) {
  return (
    <div id={id} className="mt-2 rounded-lg border border-line bg-surface px-3 py-2 text-[12px]">
      <ul className="max-h-64 divide-y divide-line overflow-y-auto rounded pr-1 focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500" tabIndex={levels.length > 8 ? 0 : undefined} aria-label={copy("Harga, dari yang termurah", "Prices, cheapest first")}>
        {levels.map((l, i) => (
          <li
            key={`${l.input}-${l.output}`}
            className="flex flex-wrap items-center justify-between gap-x-3 gap-y-0.5 py-1.5 tabular-nums text-fg"
          >
            <span>
              {priceText(l.input, l.output)}
              {l.count > 1 && <span className="text-fg-muted"> · {l.count} {copy("penawaran", "offers")}</span>}
            </span>
            <span className="flex items-center gap-2">
              {l.discountPct != null && (
                <span className={l.discountPct > 0 ? "font-medium text-ok" : "text-fg-muted"}>
                  {l.discountPct > 0 ? copy(`Hemat ${l.discountPct}%`, `${l.discountPct}% off`) : copy("Tanpa diskon", "No discount")}
                </span>
              )}
              {i === 0 && <Badge tone="success">{copy("Termurah", "Cheapest")}</Badge>}
              {i > 0 && i === levels.length - 1 && <Badge>{copy("Tertinggi", "Highest")}</Badge>}
            </span>
          </li>
        ))}
      </ul>
      <p className="mt-1.5 border-t border-line pt-1.5 text-fg-muted">
        {copy("Penawaran termurah dicoba lebih dulu, dan request ditagih sesuai harga penawaran yang melayaninya. Diskon dihitung dari harga resmi.", "Routing tries the cheapest offer first, and a request is billed at the price of the offer that serves it. Discounts compare with the official price.")}
      </p>
    </div>
  );
}

// ProvidersPanel is the open row: one switch per provider, then the
// fallback's normal price.
export function ProvidersPanel({
  row, settings, id, lockedLabel,
}: {
  row: PortalModelSettingsRow;
  settings: RowSettings;
  id: string;
  /** Badge text for a provider the row cannot switch on; the portal says who locked it. */
  lockedLabel?: string;
}) {
  const fallbackPrice = priceText(row.fallback_input_per_m || null, row.fallback_output_per_m || null);
  // Only a fallback turned on after deploy skips the minimum discount; one
  // kept from before still obeys it.
  const skipsMinimum = row.supported && !row.final_fallback_kept ? copy(" Diskon minimum tidak berlaku di sini.", " It ignores the minimum discount.") : "";
  return (
    <div id={id} className="space-y-2 rounded-lg border border-line bg-subtle px-3 py-1 sm:px-4">
      {row.providers.length > 0 ? (
        <ul className="divide-y divide-line">
          {row.providers.map((p) => (
            <ProviderItem key={p.id} p={p} model={row.model} settings={settings} lockedLabel={lockedLabel} />
          ))}
        </ul>
      ) : (
        <p className="py-2 text-[12.5px] text-fg-muted">{copy("Model ini tidak punya pilihan penyedia.", "This model has no providers to choose from.")}</p>
      )}
      {settings.providerError && (
        <p role="alert" className="pb-1 text-[12.5px] text-bad">{errorText(settings.providerError)}</p>
      )}
      {row.has_fallback && (
        <div className="space-y-0.5 border-t border-line py-2.5 text-[12.5px] text-fg-muted">
          <p>
            <span className="font-medium text-fg">Final fallback: </span>
            {fallbackPrice
              ? copy(`Berjalan terakhir dengan harga normal ${fallbackPrice}, hanya jika semua penyedia di atas gagal.`, `Runs last, at the normal price of ${fallbackPrice}, only when every provider above fails.`)
              : copy("Berjalan terakhir dengan harga normal, hanya jika semua penyedia di atas gagal.", "Runs last, at the normal price, only when every provider above fails.")}
            {skipsMinimum}
          </p>
          {row.final_fallback && row.final_fallback_kept && row.fallback_runs && (
            <p className="text-[12px]">{copy("Sudah aktif sejak sebelumnya.", "On from before.")}</p>
          )}
        </div>
      )}
    </div>
  );
}
