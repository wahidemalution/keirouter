import { useEffect, useId, useRef, useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { api } from "@/lib/api";
import { cn } from "@/lib/utils";
import { Button, Field, Input, Select } from "../ui";
import { DiscountPriceFields } from "./DiscountPriceFields";
import { FieldMessage } from "./FieldMessage";
import { RateGroup, SyntaxHelp } from "./RateGroup";
import { CACHE_READ_FACTOR, CACHE_WRITE_FACTOR, checkImageCost, estimateFromOfficial, reconcileDraftEstimate, formatImagePrice, imageFamily, imageSellPrice, imageStepProblem, showsImagePrice, type DraftChainStep, type StepPriceSource as Source, staticStepPreview, cnyDraftToUSD } from "./chainUtils";

const focusRing = "peer-focus-visible:ring-2 peer-focus-visible:ring-accent-500";

const SOURCES: { value: Source; label: string }[] = [
  { value: "market", label: "Market slug" },
  { value: "static", label: "Static price" },
  { value: "discount", label: "Discount" },
];

// A cost-lookup provider bills the logged cost × markup, so its step only
// carries an estimate: no discount source.
const COST_LOOKUP_SOURCES: { value: Source; label: string }[] = [
  { value: "market", label: "Market slug" },
  { value: "static", label: "Estimated cost" },
];

// usd prints a per-1M price without trailing noise: 0.65 -> $0.65, 0.0625 -> $0.0625.
const usd = (v: number) => `$${Number(v.toFixed(6)).toString()}`;

// autoHint is the placeholder for an empty cache field: what the gateway
// derives from the input price.
const autoHint = (input: string, factor: number) => {
  const n = Number(input);
  return input.trim() !== "" && Number.isFinite(n) && n > 0 ? `auto: ${Number((n * factor).toFixed(6))}` : "auto";
};

// True when current is the surplus-any form of the surplus-trusted suggestion:
// taking the suggestion would silently drop the untrusted offers.
function isAnyFormOf(current: string, suggested: string): boolean {
  const trusted = /^surplus-trusted@([^:]+):(.+)$/.exec(suggested);
  const any = /^surplus-any@([^:]+):(.+)$/.exec(current.trim());
  return !!trusted && !!any && trusted[1].toLowerCase() === any[1].toLowerCase() && trusted[2] === any[2];
}

// EstimateFill writes a cost-lookup step's estimated rates as a percent of the
// models.dev official price. On a CNY provider the USD price is converted at
// the provider rate, since step prices there are entered in CNY.
function EstimateFill({ model, cnyRate, onFill }: {
  model: string;
  cnyRate?: number | null;
  onFill: (rates: ReturnType<typeof estimateFromOfficial>) => void;
}) {
  const uid = useId();
  const statusId = `${uid}-status`;
  const [percent, setPercent] = useState("");
  const [filled, setFilled] = useState("");
  const pct = Number(percent);
  const pctOk = percent.trim() !== "" && Number.isFinite(pct) && pct > 0 && pct <= 100;
  const cny = cnyRate !== undefined;
  // latest guards a fetch that returns after the model changed or another step
  // was selected: its price belongs to the old model and must not fill this step.
  const latest = useRef<string | null>(model);
  useEffect(() => {
    latest.current = model;
    setFilled("");
    return () => { latest.current = null; };
  }, [model]);
  const fetchPrice = useMutation({
    mutationFn: ({ model: m }: { model: string; pct: number }) => api.modelReference(m),
    onSuccess: (ref, { model: m, pct }) => {
      if (m !== latest.current) return;
      onFill(estimateFromOfficial(ref, pct * (cny && cnyRate ? cnyRate : 1)));
      const from = ref.provider ? `${m} (${ref.provider} listing)` : m;
      setFilled(cny && cnyRate ? `Filled at ${pct}% of the official price of ${from}, converted at ¥${Number(cnyRate.toFixed(4))} per $1.` : `Filled at ${pct}% of the official price of ${from}.`);
    },
  });
  // A result or error belongs to the model it was fetched for; once the step's
  // model changes it no longer describes the rates.
  const current = fetchPrice.variables?.model === model;
  const blocked = !model ? "Pick a model first." : cny && !cnyRate ? "This provider has no CNY rate yet, so the USD price cannot be converted." : !pctOk && percent.trim() !== "" ? "Enter a percent above 0, up to 100." : "";

  return (
    <div className="space-y-1.5">
      <div className="flex flex-wrap items-end gap-2">
        <div className="w-full sm:w-56">
          <Field label="% of official" hint="20 sets every rate to 20% of the official price. Keep it at or above the real cost.">
            <Input inputMode="decimal" value={percent} onChange={(event) => { setPercent(event.target.value); setFilled(""); }} placeholder="20" aria-invalid={(percent.trim() !== "" && !pctOk) || undefined} aria-describedby={statusId} />
          </Field>
        </div>
        <Button
          type="button"
          variant="secondary"
          onClick={() => fetchPrice.mutate({ model, pct })}
          disabled={!pctOk || blocked !== "" || fetchPrice.isPending}
          aria-busy={fetchPrice.isPending || undefined}
          aria-describedby={statusId}
          className="min-h-11 sm:min-h-9"
        >
          {fetchPrice.isPending ? "Fetching price…" : "Fill from official price"}
        </Button>
      </div>
      <div id={statusId} role="status">
        {blocked ? (
          <FieldMessage tone={model ? undefined : "muted"}>{blocked}</FieldMessage>
        ) : current && fetchPrice.isError ? (
          <FieldMessage>
            {(fetchPrice.error instanceof Error && fetchPrice.error.message ? fetchPrice.error.message : "Could not load the official price").replace(/\.?$/, ".")} Enter the estimate by hand.
          </FieldMessage>
        ) : current && filled ? (
          <FieldMessage tone="muted">{filled}</FieldMessage>
        ) : null}
      </div>
    </div>
  );
}

// StepPriceSource picks how one route step is billed: by its market slug, by
// a fixed provider price plus markup, or by a discount off the list price. For a static price it shows what the
// customer pays per 1M tokens, recomputed on every keystroke, so the operator
// sees the billed rate before saving. inheritedMarkup is null while the
// global markup is still loading. On a cost-lookup provider (costLookup) the
// step is billed at the provider's logged cost × markup, so the static price
// is only an estimate and the discount source is not offered.
export function StepPriceSource({
  step: raw,
  stepNumber,
  inheritedMarkup,
  inheritedLabel,
  suggestedSlug = "",
  cnyRate,
  accounts = [],
  costLookup = false,
  onChange: emit,
}: {
  step: DraftChainStep;
  /** The step provider bills from its usage log: the price is an estimate. */
  costLookup?: boolean;
  /** Set on a CNY provider: the effective CNY per USD rate, null before the
   * first fetch. Undefined on a USD provider. */
  cnyRate?: number | null;
  /** The step provider's API keys; one can be pinned to this step. */
  accounts?: { id: string; label: string }[];
  /** The slug this step's provider routes by, offered when the field differs. */
  suggestedSlug?: string;
  stepNumber: number;
  inheritedMarkup: number | null;
  inheritedLabel: string;
  onChange: (next: Partial<DraftChainStep>) => void;
}) {
  const uid = useId();
  const previewId = `${uid}-preview`;
  // A discount step loaded on a cost-lookup provider is shown as its estimate,
  // and the first edit stores that estimate so the discount is never re-sent.
  const legacy = costLookup && raw.priceSource === "discount";
  const step = legacy ? reconcileDraftEstimate(raw) : raw;
  const onChange = (next: Partial<DraftChainStep>) => {
    if (!legacy) return emit(next);
    const { id: _id, ...converted } = step;
    emit({ ...converted, ...next });
  };
  const sources = costLookup ? COST_LOOKUP_SOURCES : SOURCES;
  const markupPending = inheritedMarkup === null && step.stepMarkup.trim() === "";
  const cny = cnyRate !== undefined;
  const cur = cny ? "CNY" : "USD";
  // On a CNY provider the preview shows the USD the server bills, so the
  // operator sees the customer price, not the CNY cost.
  const priced = cny && cnyRate ? cnyDraftToUSD(step, cnyRate) : step;
  const preview = staticStepPreview(priced, inheritedMarkup ?? 0);
  const invalid = step.priceSource === "static" && !preview.ok;
  const imagePreviewId = `${uid}-image-preview`;
  const image = checkImageCost(priced);
  const imageOn = image.ok && (image.cost ?? 0) > 0;
  const imageProblem = imageStepProblem(step);
  const grok = imageFamily(step.model) === "grok-imagine";
  const stepMarkup = step.stepMarkup.trim() === "" ? undefined : Number(step.stepMarkup);
  const sell = imageOn ? imageSellPrice(image.cost ?? 0, stepMarkup ?? null, inheritedMarkup ?? 0) : 0;

  return (
    <div className="space-y-3">
      <fieldset>
        <legend className="mb-1.5 text-[12.5px] font-medium text-fg">Step {stepNumber} price source</legend>
        <div className="inline-flex flex-wrap rounded-xl border border-line bg-subtle p-0.5">
          {sources.map((source) => {
            const active = step.priceSource === source.value;
            return (
              <label key={source.value} className="relative">
                <input
                  type="radio"
                  name={`${uid}-source`}
                  value={source.value}
                  checked={active}
                  onChange={() => onChange({ priceSource: source.value })}
                  className="peer sr-only"
                />
                <span
                  className={cn(
                    "inline-flex min-h-11 cursor-pointer items-center rounded-lg px-3 text-[12px] font-medium transition-colors sm:min-h-7",
                    focusRing,
                    active ? "bg-surface text-fg ring-1 ring-line-strong" : "text-fg-muted hover:text-fg",
                  )}
                >
                  {source.label}
                </span>
              </label>
            );
          })}
        </div>
      </fieldset>

      {step.priceSource === "market" ? (
        <div>
          <Field label="Market slug" optional>
            <Input value={step.marketSlug} onChange={(event) => onChange({ marketSlug: event.target.value })} placeholder="e.g. cbcn/deepseek-v4.1-flash" className="font-mono" />
          </Field>
          {suggestedSlug && step.marketSlug.trim() !== suggestedSlug && !isAnyFormOf(step.marketSlug, suggestedSlug) && (
            <button
              type="button"
              onClick={() => onChange({ marketSlug: suggestedSlug })}
              className="mt-1.5 inline-flex min-h-11 max-w-full items-center gap-1.5 rounded-lg px-2 text-left text-[12.5px] text-link hover:bg-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500 sm:min-h-8"
            >
              Use <span className="truncate font-mono">{suggestedSlug}</span>
            </button>
          )}
          <SyntaxHelp summary="Market slug syntax">
            An inferhub slug, surplus:, surplus-trusted:, surplus-untrusted: or <span className="font-mono text-fg">surplus-any:&lt;model&gt;</span> for every seller, trusted or not. Per provider: <span className="font-mono text-fg">surplus-trusted@&lt;provider&gt;:&lt;model&gt;</span>, for example <span className="font-mono text-fg">surplus-trusted@openrouter:deepseek-v4.1-flash</span>. For a provider's untrusted offers too, use <span className="font-mono text-fg">surplus-any@&lt;provider&gt;:&lt;model&gt;</span>.
          </SyntaxHelp>
        </div>
      ) : step.priceSource === "discount" ? (
        <DiscountPriceFields step={step} onChange={onChange} />
      ) : (
        <div className="space-y-2">
          {costLookup && <EstimateFill model={step.model.trim()} cnyRate={cnyRate} onFill={onChange} />}
          <RateGroup legend={`Price per 1M (${cur})`}>
            <Field label="Input">
              <Input inputMode="decimal" value={step.staticInputPerM} onChange={(event) => onChange({ staticInputPerM: event.target.value })} placeholder="0.5" aria-invalid={invalid || undefined} aria-describedby={previewId} />
            </Field>
            <Field label="Output">
              <Input inputMode="decimal" value={step.staticOutputPerM} onChange={(event) => onChange({ staticOutputPerM: event.target.value })} placeholder="2" aria-invalid={invalid || undefined} aria-describedby={previewId} />
            </Field>
            <Field label="Cache read" optional>
              <Input inputMode="decimal" value={step.staticCacheReadPerM} onChange={(event) => onChange({ staticCacheReadPerM: event.target.value })} placeholder={autoHint(step.staticInputPerM, CACHE_READ_FACTOR)} aria-describedby={previewId} />
            </Field>
            <Field label="Cache write" optional>
              <Input inputMode="decimal" value={step.staticCacheWritePerM} onChange={(event) => onChange({ staticCacheWritePerM: event.target.value })} placeholder={autoHint(step.staticInputPerM, CACHE_WRITE_FACTOR)} aria-describedby={previewId} />
            </Field>
          </RateGroup>
          <div>
            <Field label="Markup %" optional>
              <Input
                inputMode="decimal"
                value={step.stepMarkup}
                onChange={(event) => onChange({ stepMarkup: event.target.value })}
                placeholder={inheritedMarkup === null ? `${inheritedLabel}` : `${inheritedMarkup}% (${inheritedLabel})`}
                aria-describedby={previewId}
              />
            </Field>
          </div>
          <div id={previewId} aria-live="polite" className="rounded-lg border border-line bg-subtle px-3 py-2">
            {!preview.ok ? (
              <FieldMessage>{preview.error}</FieldMessage>
            ) : markupPending ? (
              <FieldMessage tone="muted">Loading the {inheritedLabel} to show the customer price.</FieldMessage>
            ) : (
              <>
                <p className="text-[13px] text-fg">
                  {costLookup ? "Estimated customer price" : "Customer pays"} <span className="font-medium tabular-nums">{usd(preview.inputPerM)}</span> input · <span className="font-medium tabular-nums">{usd(preview.outputPerM)}</span> output per 1M (markup {preview.markup}%)
                </p>
                <p className="text-[12px] leading-5 text-fg-muted">
                  Cache read <span className="tabular-nums">{usd(preview.cacheReadPerM)}</span> · cache write <span className="tabular-nums">{usd(preview.cacheWritePerM)}</span> per 1M.{costLookup ? "" : " Billed only when a request reaches this step."}
                </p>
                {costLookup && (
                  <p className="text-[12px] leading-5 text-fg-muted">Billed at the provider's logged cost × markup once its log entry is found. A request not found within an hour stays billed at this estimate × markup, so set the estimate at or above the expected real cost.</p>
                )}
              </>
            )}
          </div>
        </div>
      )}

      {step.priceSource !== "discount" && showsImagePrice(step) && (
        <div className="space-y-2">
          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
            <Field label={`Modal per gambar (${cur})`} optional hint="Isi hanya untuk step model gambar.">
              <Input inputMode="decimal" value={step.imageCost} onChange={(event) => onChange({ imageCost: event.target.value })} placeholder="0.0042" aria-invalid={!image.ok || undefined} aria-describedby={imagePreviewId} />
            </Field>
            <Field label={`Modal 2K (${cur})`} optional={!grok} hint={grok ? "Wajib untuk model Grok." : undefined}>
              <Input inputMode="decimal" value={step.imageCost2k} onChange={(event) => onChange({ imageCost2k: event.target.value })} placeholder={grok ? "0.05" : "sama dengan modal per gambar"} aria-invalid={imageProblem !== "" || undefined} aria-describedby={imagePreviewId} />
            </Field>
            {step.priceSource === "market" && imageOn && (
              <Field label="Markup %" optional>
                <Input
                  inputMode="decimal"
                  value={step.stepMarkup}
                  onChange={(event) => onChange({ stepMarkup: event.target.value })}
                  placeholder={inheritedMarkup === null ? `${inheritedLabel}` : `${inheritedMarkup}% (${inheritedLabel})`}
                  aria-describedby={imagePreviewId}
                />
              </Field>
            )}
          </div>
          <div id={imagePreviewId} aria-live="polite">
            {imageProblem !== "" ? (
              <FieldMessage>{imageProblem}</FieldMessage>
            ) : imageOn && markupPending ? (
              <FieldMessage tone="muted">{`Memuat ${inheritedLabel} untuk harga jual.`}</FieldMessage>
            ) : imageOn ? (
              <p className="rounded-lg border border-line bg-subtle px-3 py-2 text-[13px] text-fg">
                Harga jual: <span className="font-medium tabular-nums">{formatImagePrice(sell)}</span> / gambar
                {image.cost2k !== null && (
                  <> · 2K: <span className="font-medium tabular-nums">{formatImagePrice(imageSellPrice(image.cost2k, stepMarkup ?? null, inheritedMarkup ?? 0))}</span> / gambar</>
                )}
              </p>
            ) : null}
          </div>
        </div>
      )}

      {cny && (
        <FieldMessage tone="muted">
          {cnyRate
            ? `Prices on this provider are in CNY and billed at ¥${Number(cnyRate.toFixed(4))} per $1 (rate with safety buffer).`
            : "This provider has no CNY rate yet, so this step is not routed. Open the provider and save it to fetch the rate."}
        </FieldMessage>
      )}

      <section aria-labelledby={`${uid}-provider-settings`} className="space-y-2 border-t border-line pt-3">
      <h3 id={`${uid}-provider-settings`} className="text-[12.5px] font-medium text-fg">Provider settings</h3>
      {(accounts.length > 1 || step.accountId !== "") && (
        <Field
          label="API key"
          optional
          hint="Pin this step to one key, for example one Wegoo group. If that key fails, the request moves to the next step instead of another key."
        >
          <Select value={step.accountId} onChange={(event) => onChange({ accountId: event.target.value })}>
            <option value="">Any key of this provider</option>
            {accounts.map((a) => (
              <option key={a.id} value={a.id}>{a.label || a.id}</option>
            ))}
            {step.accountId !== "" && !accounts.some((a) => a.id === step.accountId) && (
              <option value={step.accountId}>Missing key ({step.accountId})</option>
            )}
          </Select>
        </Field>
      )}

      <Field
        label="Provider name in portal"
        optional
        hint="Shown to customers in Model Settings and Usage. Leave empty to use the provider's own name."
      >
        <Input
          value={step.displayName}
          onChange={(event) => onChange({ displayName: event.target.value })}
          maxLength={60}
          placeholder="e.g. Fast Lane"
        />
      </Field>
      </section>
    </div>
  );
}
