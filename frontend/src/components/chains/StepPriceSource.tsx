import { useId } from "react";
import { cn } from "@/lib/utils";
import { Field, Input, Select } from "../ui";
import { DiscountPriceFields } from "./DiscountPriceFields";
import { FieldMessage } from "./FieldMessage";
import { RateGroup, SyntaxHelp } from "./RateGroup";
import { CACHE_READ_FACTOR, CACHE_WRITE_FACTOR, checkImageCost, formatImagePrice, imageFamily, imageSellPrice, imageStepProblem, showsImagePrice, type DraftChainStep, type StepPriceSource as Source, staticStepPreview, cnyDraftToUSD } from "./chainUtils";

const focusRing = "peer-focus-visible:ring-2 peer-focus-visible:ring-accent-500";

const SOURCES: { value: Source; label: string }[] = [
  { value: "market", label: "Market slug" },
  { value: "static", label: "Static price" },
  { value: "discount", label: "Discount" },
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

// StepPriceSource picks how one route step is billed: by its market slug, by
// a fixed provider price plus markup, or by a discount off the list price. For a static price it shows what the
// customer pays per 1M tokens, recomputed on every keystroke, so the operator
// sees the billed rate before saving. inheritedMarkup is null while the
// global markup is still loading.
export function StepPriceSource({
  step,
  stepNumber,
  inheritedMarkup,
  inheritedLabel,
  suggestedSlug = "",
  cnyRate,
  accounts = [],
  onChange,
}: {
  step: DraftChainStep;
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
          {SOURCES.map((source) => {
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
                  Customer pays <span className="font-medium tabular-nums">{usd(preview.inputPerM)}</span> input · <span className="font-medium tabular-nums">{usd(preview.outputPerM)}</span> output per 1M (markup {preview.markup}%)
                </p>
                <p className="text-[12px] leading-5 text-fg-muted">
                  Cache read <span className="tabular-nums">{usd(preview.cacheReadPerM)}</span> · cache write <span className="tabular-nums">{usd(preview.cacheWritePerM)}</span> per 1M. Billed only when a request reaches this step.
                </p>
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
