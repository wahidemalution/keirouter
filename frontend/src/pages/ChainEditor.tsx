import { useEffect, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type MouseEvent, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "react-router-dom";
import { AlertTriangle, ArrowDown, ArrowLeft, ArrowUp, BadgeCheck, BadgePercent, Copy, DollarSign, Loader2, Plus, Shield, Store, Tag, X, type LucideIcon } from "lucide-react";
import { cn } from "@/lib/utils";
import { api, type Chain, type ChainStep } from "../lib/api";
import { dashboard } from "../lib/dashboardRoutes";
import { PageHeader } from "../components/Layout";
import { useToast } from "../components/Toast";
import { Button, ErrorBanner, Field, IconTile, Input, Modal, ModalFooter, SectionTitle, Select, Skeleton, Textarea, Toggle } from "../components/ui";
import { ICONS } from "../lib/icons";
import { useConfirm } from "../components/ui/confirm-dialog";
import { ChainModelPicker } from "../components/chains/ChainModelPicker";
import { FallbackPriceFields } from "../components/chains/FallbackPriceFields";
import { FieldMessage } from "../components/chains/FieldMessage";
import { StepPriceSource } from "../components/chains/StepPriceSource";
import { SurplusStepsAdder, type NewStep } from "../components/chains/SurplusStepsAdder";
import { loadSurplusLabels, useSurplusLabels } from "../components/chains/useSurplusLabels";
import { ChainRoutePreview, StepNumber } from "../components/chains/ChainRoutePreview";
import { SyntaxHelp } from "../components/chains/RateGroup";
import { ProviderLogo } from "../components/ProviderLogo";
import { type ChainStrategy, type DraftChainStep, type FallbackPriceDraft, autoMarketSlug, imageStepProblem, resolveSurplusProvider, surplusProviderOf, fallbackPriceDraft, fallbackPricePayload, fallbackPricePreview, CACHE_READ_FACTOR, CACHE_WRITE_FACTOR, deriveCacheRates, isValidChainName, makeDraftStep, normalizeChainStrategy, discountStepPreview, providerIcon, reconcileDraftEstimate, staticStepPreview, stepKey, stepPayload, strategyDescription, strategyIcon, strategyLabel, toDraftSteps } from "../components/chains/chainUtils";

const parseMarketSlugs = (raw: string): string[] => {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const line of raw.split("\n")) {
    const s = line.trim();
    if (!s || seen.has(s)) continue;
    seen.add(s);
    out.push(s);
  }
  return out;
};

// Tri-state capability override: "auto" keeps the heuristic, "on"/"off" force
// the public badge.
export type CapState = "auto" | "on" | "off";
type CapKey = "reasoning" | "vision" | "tools";
const CAP_KEYS: CapKey[] = ["reasoning", "vision", "tools"];

const parseCapOverrides = (raw?: string): Record<CapKey, CapState> => {
  const out: Record<CapKey, CapState> = { reasoning: "auto", vision: "auto", tools: "auto" };
  if (!raw) return out;
  try {
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    for (const key of CAP_KEYS) {
      if (typeof parsed[key] === "boolean") out[key] = parsed[key] ? "on" : "off";
    }
  } catch {
    /* malformed override: fall back to auto */
  }
  return out;
};

const serializeCapOverrides = (state: Record<CapKey, CapState>): string => {
  const out: Record<string, boolean> = {};
  for (const key of CAP_KEYS) {
    if (state[key] !== "auto") out[key] = state[key] === "on";
  }
  return Object.keys(out).length > 0 ? JSON.stringify(out) : "";
};

type RateField = "inputPerM" | "outputPerM" | "cacheWritePerM" | "cacheReadPerM";
const ZERO_PRICE = { inputPerM: 0, outputPerM: 0, cacheWritePerM: 0, cacheReadPerM: 0 };
const chainPriceOf = (chain?: Chain) => chain
  ? { inputPerM: chain.input_per_m ?? 0, outputPerM: chain.output_per_m ?? 0, cacheWritePerM: chain.cache_write_per_m ?? 0, cacheReadPerM: chain.cache_read_per_m ?? 0 }
  : ZERO_PRICE;
const invalidOfficialRate = (raw: string) => raw.trim() === "" || !Number.isFinite(Number(raw)) || Number(raw) <= 0 || Number(raw) > 100000;
const hasAnyPrice = (p: typeof ZERO_PRICE) => p.inputPerM > 0 || p.outputPerM > 0 || p.cacheWritePerM > 0 || p.cacheReadPerM > 0;

const strategyOptions: { value: ChainStrategy; label: string }[] = [
  { value: "priority", label: "Priority" },
  { value: "round_robin", label: "Round robin" },
  { value: "latency", label: "Latency" },
  { value: "cost", label: "Cost" },
];

const focusRing = "focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500";
const FALLBACK_ID = "final-fallback";

function Panel({ title, titleId, icon, subtitle, action, children, className }: { title: ReactNode; titleId?: string; icon?: LucideIcon; subtitle?: ReactNode; action?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <section aria-labelledby={titleId} className={cn("rounded-2xl border border-line bg-surface shadow-[var(--shadow-card)]", className)}>
      <div className="border-b border-line px-4 py-3">
        <SectionTitle icon={icon} title={title} id={titleId} subtitle={subtitle} action={action} />
      </div>
      {children}
    </section>
  );
}

// SegmentedRadios is a radiogroup drawn as a segmented control, with roving
// focus: Tab enters the selected option, arrow keys move and select.
function SegmentedRadios<T extends string>({ options, value, onChange, labelledBy, describedBy, compact = false }: {
  options: { value: T; label: string; icon?: LucideIcon }[];
  value: T;
  onChange: (next: T) => void;
  labelledBy: string;
  describedBy?: string;
  compact?: boolean;
}) {
  const onKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    const keys = ["ArrowRight", "ArrowDown", "ArrowLeft", "ArrowUp", "Home", "End"];
    if (!keys.includes(event.key)) return;
    event.preventDefault();
    const index = options.findIndex((option) => option.value === value);
    const last = options.length - 1;
    const next = event.key === "Home" ? 0
      : event.key === "End" ? last
        : event.key === "ArrowRight" || event.key === "ArrowDown" ? (index + 1) % options.length
          : (index - 1 + options.length) % options.length;
    onChange(options[next].value);
    event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="radio"]')[next]?.focus();
  };
  return (
    <div
      role="radiogroup"
      aria-labelledby={labelledBy}
      aria-describedby={describedBy}
      onKeyDown={onKeyDown}
      className={cn(
        "rounded-xl border border-line bg-subtle p-0.5",
        compact ? "inline-flex" : "grid grid-cols-2 gap-0.5 sm:inline-flex sm:max-w-full sm:flex-wrap sm:gap-0",
      )}
    >
      {options.map((option) => {
        const active = option.value === value;
        const Icon = option.icon;
        return (
          <button
            key={option.value}
            type="button"
            role="radio"
            aria-checked={active}
            tabIndex={active ? 0 : -1}
            onClick={() => onChange(option.value)}
            className={cn(
              "inline-flex items-center justify-center gap-1.5 rounded-lg font-medium transition-colors",
              compact ? "h-9 px-3 text-[12px] sm:h-7 sm:px-2.5" : "h-9 px-3 text-[12.5px] sm:h-8 sm:justify-start",
              focusRing,
              active ? "bg-surface text-fg ring-1 ring-line-strong" : "text-fg-muted hover:text-fg",
            )}
          >
            {Icon && <Icon className={cn("h-3.5 w-3.5 shrink-0", active ? "text-tone" : "text-fg-faint")} strokeWidth={1.75} aria-hidden="true" />}
            {option.label}
          </button>
        );
      })}
    </div>
  );
}

const strategyRadioOptions = strategyOptions.map((option) => ({ ...option, icon: strategyIcon(option.value) }));
const capOptions: { value: CapState; label: string }[] = [
  { value: "auto", label: "Auto" },
  { value: "on", label: "On" },
  { value: "off", label: "Off" },
];

// The three tabs only group the one draft; none of them saves on its own.
type EditorTab = "routing" | "pricing" | "listing";
const TABS: { id: EditorTab; label: string }[] = [
  { id: "routing", label: "Routing" },
  { id: "pricing", label: "Chain pricing" },
  { id: "listing", label: "Public listing" },
];

function EditorTabs({ active, onChange, flagged }: { active: EditorTab; onChange: (next: EditorTab) => void; flagged: EditorTab | null }) {
  const onKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    const keys = ["ArrowRight", "ArrowLeft", "Home", "End"];
    if (!keys.includes(event.key)) return;
    event.preventDefault();
    const index = TABS.findIndex((tab) => tab.id === active);
    const next = event.key === "Home" ? 0
      : event.key === "End" ? TABS.length - 1
        : event.key === "ArrowRight" ? (index + 1) % TABS.length
          : (index - 1 + TABS.length) % TABS.length;
    onChange(TABS[next].id);
    document.getElementById(`chain-tab-${TABS[next].id}`)?.focus();
  };
  return (
    <div role="tablist" aria-label="Chain settings" onKeyDown={onKeyDown} className="-mx-1 mb-4 flex overflow-x-auto border-b border-line px-1">
      {TABS.map((tab) => {
        const selected = tab.id === active;
        return (
          <button
            key={tab.id}
            id={`chain-tab-${tab.id}`}
            type="button"
            role="tab"
            aria-selected={selected}
            aria-controls={`chain-panel-${tab.id}`}
            tabIndex={selected ? 0 : -1}
            onClick={() => onChange(tab.id)}
            className={cn(
              "relative -mb-px inline-flex min-h-11 shrink-0 items-center gap-1.5 border-b-2 px-3 text-[13px] font-medium transition-colors sm:min-h-10",
              "focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-accent-500",
              selected ? "border-tone text-fg" : "border-transparent text-fg-muted hover:text-fg",
            )}
          >
            {tab.label}
            {flagged === tab.id && (
              <>
                <AlertTriangle className="h-3.5 w-3.5 shrink-0 text-warn" strokeWidth={1.75} aria-hidden="true" />
                <span className="sr-only">(needs a fix)</span>
              </>
            )}
          </button>
        );
      })}
    </div>
  );
}

const iconButton = cn("flex h-9 w-9 items-center justify-center rounded-lg text-fg-muted transition-colors hover:bg-hover hover:text-fg disabled:pointer-events-none disabled:opacity-30 sm:h-8 sm:w-8", focusRing);

function EditorSkeleton() {
  return (
    <div aria-busy="true" aria-label="Loading chain">
      <Skeleton className="mb-3 h-4 w-40" />
      <Skeleton className="mb-6 h-7 w-64" />
      <Skeleton className="mb-4 h-10 w-80" />
      <Skeleton className="mb-4 h-32 w-full rounded-2xl" />
      <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_340px] lg:items-start xl:grid-cols-[minmax(0,1fr)_380px]">
        <Skeleton className="h-80 w-full rounded-2xl" />
        <Skeleton className="h-96 w-full rounded-2xl" />
      </div>
    </div>
  );
}

export function ChainEditorPage() {
  const { id } = useParams();
  const isEdit = Boolean(id);
  const navigate = useNavigate();
  const toast = useToast();
  const confirmAction = useConfirm();
  const queryClient = useQueryClient();
  const chainsQuery = useQuery({ queryKey: ["chains"], queryFn: () => api.listChains() });
  const providersQuery = useQuery({ queryKey: ["providers"], queryFn: () => api.providers(), staleTime: 300_000 });
  const categoriesQuery = useQuery({ queryKey: ["provider-categories"], queryFn: () => api.listProviderCategories(), staleTime: 300_000 });
  const marketSettings = useQuery({ queryKey: ["market-pricing-settings"], queryFn: () => api.marketPricingSettings() });
  // API keys and CNY rates, for pinning a step to one key and labelling
  // prices on a CNY-balance provider.
  const accountsQuery = useQuery({ queryKey: ["accounts"], queryFn: () => api.listAccounts(), staleTime: 60_000 });
  const customProvidersQuery = useQuery({ queryKey: ["custom-providers"], queryFn: api.listCustomProviders, staleTime: 60_000 });
  const accountsFor = (provider: string) => (accountsQuery.data?.accounts ?? []).filter((a) => a.provider === provider).map((a) => ({ id: a.id, label: a.label }));
  const cnyRateFor = (provider: string): number | null | undefined => {
    const p = customProvidersQuery.data?.providers.find((x) => x.id === provider);
    if (!p || p.balance_currency !== "CNY") return undefined;
    return p.cny_rate_effective && p.cny_rate_effective > 0 ? p.cny_rate_effective : null;
  };
  // A cost-lookup provider bills the logged cost × markup: its steps carry an
  // estimate only, and the API refuses discount fields on them.
  const costLookupFor = (provider: string): boolean =>
    Boolean(customProvidersQuery.data?.providers.find((x) => x.id === provider)?.cost_lookup);
  const existing = (chainsQuery.data?.chains ?? []).find((chain) => chain.id === id);
  const [hydrated, setHydrated] = useState(!isEdit);
  const [dirty, setDirty] = useState(false);
  const [name, setName] = useState("");
  const [strategy, setStrategy] = useState<ChainStrategy>("priority");
  const [steps, setSteps] = useState<DraftChainStep[]>(() => [makeDraftStep()]);
  const [fallbackEnabled, setFallbackEnabled] = useState(false);
  const [fallback, setFallback] = useState<DraftChainStep>(() => makeDraftStep());
  const [fallbackPrice, setFallbackPrice] = useState<FallbackPriceDraft>(() => fallbackPriceDraft(null));
  const [displayProvider, setDisplayProvider] = useState("");
  const [capOverrides, setCapOverrides] = useState<Record<CapKey, CapState>>({ reasoning: "auto", vision: "auto", tools: "auto" });
  const [newProviderOpen, setNewProviderOpen] = useState(false);
  const [chainPrice, setChainPrice] = useState(ZERO_PRICE);
  const [marketSlugs, setMarketSlugs] = useState("");
  const [reorderByMarket, setReorderByMarket] = useState(false);
  const [markupEnabled, setMarkupEnabled] = useState(false);
  const [markupValue, setMarkupValue] = useState("");
  const [officialManual, setOfficialManual] = useState(false);
  const [officialInput, setOfficialInput] = useState("");
  const [officialOutput, setOfficialOutput] = useState("");
  const [priceDrafts, setPriceDrafts] = useState<Map<string, string>>(() => new Map());
  const [error, setError] = useState("");
  // Reorder announcements and focus follow-up for keyboard users.
  const [moveAnnouncement, setMoveAnnouncement] = useState("");
  const [pendingFocus, setPendingFocus] = useState<{ stepID: string; direction: -1 | 1 } | null>(null);
  const moveButtons = useRef(new Map<string, { up: HTMLButtonElement | null; down: HTMLButtonElement | null }>());
  // Presentation only: which tab is open and which step the inspector shows.
  // Neither is ever part of the saved chain.
  const [activeTab, setActiveTab] = useState<EditorTab>("routing");
  const [selectedID, setSelectedID] = useState("");
  const [revealID, setRevealID] = useState<string | null>(null);
  const knownStepIDs = useRef<string[]>(steps.map((step) => step.id));
  // A new chain focuses the first model picker once, as before; any explicit
  // navigation in the editor ends that.
  const firstPickerFocus = useRef(!isEdit);

  // loadCustomFields restores the fork's chain settings (display provider,
  // badges, pricing, market binding, markup) from a saved chain or defaults.
  const loadCustomFields = (chain?: Chain) => {
    setDisplayProvider(chain?.display_provider ?? "");
    setCapOverrides(parseCapOverrides(chain?.capability_overrides));
    setChainPrice(chainPriceOf(chain));
    setPriceDrafts(new Map());
    setMarketSlugs((chain?.market_slugs ?? []).join("\n"));
    setReorderByMarket(chain?.reorder_by_market ?? false);
    setMarkupEnabled(chain?.markup_percent != null);
    setMarkupValue(chain?.markup_percent != null ? String(chain.markup_percent) : "");
    setOfficialManual(chain?.official_input_per_m != null && chain?.official_output_per_m != null);
    setOfficialInput(chain?.official_input_per_m != null ? String(chain.official_input_per_m) : "");
    setOfficialOutput(chain?.official_output_per_m != null ? String(chain.official_output_per_m) : "");
    setFallbackPrice(fallbackPriceDraft(chain?.fallback_price));
  };

  useEffect(() => {
    if (!existing || hydrated) return;
    setName(existing.name);
    loadCustomFields(existing);
    setStrategy(normalizeChainStrategy(existing.strategy));
    setSteps(toDraftSteps(existing));
    setFallbackEnabled(Boolean(existing.fallback_provider && existing.fallback_model));
    setFallback(makeDraftStep(existing.fallback_provider && existing.fallback_model ? { provider: existing.fallback_provider, model: existing.fallback_model } : undefined));
    setHydrated(true);
  }, [existing, hydrated]);

  // After a move, keep focus on the moved step's button. If that button is now
  // disabled (the step reached an end), focus the opposite move button.
  useEffect(() => {
    if (!pendingFocus) return;
    const buttons = moveButtons.current.get(pendingFocus.stepID);
    const preferred = pendingFocus.direction === -1 ? buttons?.up : buttons?.down;
    const other = pendingFocus.direction === -1 ? buttons?.down : buttons?.up;
    (preferred && !preferred.disabled ? preferred : other)?.focus();
    setPendingFocus(null);
  }, [pendingFocus, steps]);

  // The sticky save bar must never hide the focused field (WCAG 2.4.11) or the
  // last rows: reserve its height as scroll padding on the page scroller.
  const saveBarRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const bar = saveBarRef.current;
    const scroller = document.getElementById("main");
    if (!bar || !scroller) return;
    const previous = scroller.style.scrollPaddingBottom;
    const sync = () => { scroller.style.scrollPaddingBottom = `${bar.offsetHeight + 24}px`; };
    sync();
    const observer = new ResizeObserver(sync);
    observer.observe(bar);
    return () => { observer.disconnect(); scroller.style.scrollPaddingBottom = previous; };
  }, [hydrated, chainsQuery.isLoading]);

  const completeSteps = steps.filter((step) => step.provider && step.model);
  const incompleteSteps = steps.some((step) => !step.provider || !step.model);
  const duplicateKeys = new Set<string>();
  const duplicate = completeSteps.some((step) => {
    const key = stepKey(step);
    if (duplicateKeys.has(key)) return true;
    duplicateKeys.add(key);
    return false;
  });
  const hasMarketSlugs = parseMarketSlugs(marketSlugs).length > 0;
  const priced = !hasMarketSlugs && hasAnyPrice(chainPrice);
  const needsPricing = priced && (chainPrice.inputPerM <= 0 || chainPrice.outputPerM <= 0);
  const markupNumber = Number(markupValue);
  const markupInvalid = markupEnabled && (markupValue.trim() === "" || !Number.isFinite(markupNumber) || markupNumber < 0 || markupNumber > 1000);
  // A static step without its own markup follows the chain markup, then the
  // global one; null while the global setting is still loading.
  const inheritedMarkup = markupEnabled && !markupInvalid ? markupNumber : (marketSettings.data?.markup_percent ?? null);
  const inheritedMarkupLabel = markupEnabled ? "chain markup" : "global markup";
  const badStaticStep = completeSteps.findIndex((draft) => {
    const step = costLookupFor(draft.provider) ? reconcileDraftEstimate(draft) : draft;
    return (step.priceSource === "static" && !staticStepPreview(step, inheritedMarkup ?? 0).ok) ||
      (step.priceSource === "discount" && !discountStepPreview(step).ok);
  });
  const badImageStep = completeSteps.findIndex((step) => imageStepProblem(step) !== "");
  const officialInputNumber = Number(officialInput);
  const officialOutputNumber = Number(officialOutput);
  const officialAuto = existing?.official_auto ?? null;
  const officialRef = officialManual
    ? (invalidOfficialRate(officialInput) || invalidOfficialRate(officialOutput) ? null : { input: Number(officialInput), output: Number(officialOutput) })
    : officialAuto ? { input: officialAuto.input_per_m, output: officialAuto.output_per_m } : null;
  const offered = hasMarketSlugs ? (existing?.input_per_m ?? 0) + (existing?.output_per_m ?? 0) : chainPrice.inputPerM + chainPrice.outputPerM;
  const officialPreview = officialRef && offered > 0 && offered < officialRef.input + officialRef.output ? Math.floor((1 - offered / (officialRef.input + officialRef.output)) * 100) : 0;
  const officialInvalid = officialManual && (invalidOfficialRate(officialInput) || invalidOfficialRate(officialOutput));
  // The models.dev price on the saved chain belongs to the saved fallback model only.
  const fallbackAutoKnown = Boolean(existing && existing.fallback_provider === fallback.provider && existing.fallback_model === fallback.model);
  const fallbackPreview = fallbackPricePreview(fallbackPrice, fallbackAutoKnown ? existing?.fallback_price?.auto ?? null : null);
  // Save waits for the custom providers: without them a cost-lookup step looks
  // like a fixed one and a discount draft would be sent, which the API refuses.
  const providerSettingsMessage = customProvidersQuery.isPending
    ? "Loading provider settings before save."
    : customProvidersQuery.isError ? "Provider settings did not load, so steps on cost-lookup providers cannot be checked. Try again before saving." : "";
  const validationMessage = providerSettingsMessage ? providerSettingsMessage : markupInvalid ? "Chain markup must be between 0 and 1000%." : officialInvalid ? "Set both official input and output prices above 0, or turn the manual official price off." : !name.trim() ? "Add a chain name to continue." : !isValidChainName(name.trim()) ? "Use up to 128 letters, numbers, hyphens, underscores, or dots; begin with a letter or number." : completeSteps.length === 0 ? "Add at least one model to the route." : incompleteSteps ? "Complete or remove every model row before saving." : duplicate ? "Each route step must be a different provider/model target or use a different market slug." : fallbackEnabled && (!fallback.provider || !fallback.model) ? "Choose the final fallback model or turn it off." : fallbackEnabled && !fallbackPreview.ok ? `Fix the final fallback price: ${fallbackPreview.error}` : badStaticStep >= 0 ? `Fix the ${costLookupFor(completeSteps[badStaticStep].provider) ? "estimated" : completeSteps[badStaticStep].priceSource === "discount" ? "discount" : "static"} price on step ${steps.indexOf(completeSteps[badStaticStep]) + 1}.` : badImageStep >= 0 ? `Perbaiki harga per gambar di step ${steps.indexOf(completeSteps[badImageStep]) + 1}.` : needsPricing ? "Set both input and output price, or clear all price fields." : "";
  const valid = !validationMessage;
  const routeChain = useMemo(() => ({ id: existing?.id ?? "draft", name, strategy, steps: completeSteps.map((step, position) => ({ provider: step.provider, model: step.model, position } as ChainStep)), fallback_provider: fallbackEnabled ? fallback.provider : "", fallback_model: fallbackEnabled ? fallback.model : "" } as Chain), [completeSteps, existing?.id, fallback.model, fallback.provider, fallbackEnabled, name, strategy]);

  // Field-level messages mirror validationMessage so the reason a save is
  // blocked appears next to the field that causes it.
  const trimmedName = name.trim();
  const nameError = trimmedName && !isValidChainName(trimmedName)
    ? "Use up to 128 letters, numbers, hyphens, underscores, or dots; begin with a letter or number."
    : dirty && !trimmedName ? "Add a chain name to continue." : "";
  const stepsError = completeSteps.length === 0
    ? (dirty ? "Add at least one model to the route." : "")
    : incompleteSteps ? "Complete or remove every model row before saving."
    : duplicate ? "Each route step must be a different provider/model target or use a different market slug." : "";
  const duplicateRowKeys = useMemo(() => {
    const seen = new Map<string, number>();
    for (const step of steps) if (step.provider && step.model) seen.set(stepKey(step), (seen.get(stepKey(step)) ?? 0) + 1);
    return new Set([...seen].filter(([, count]) => count > 1).map(([key]) => key));
  }, [steps]);
  const fallbackError = fallbackEnabled && (!fallback.provider || !fallback.model) ? "Choose the final fallback model or turn it off." : "";

  // A newly added step becomes the selected one (after hydration or discard
  // that is the first step). When the selected step is removed, its nearest
  // neighbour takes over.
  useEffect(() => {
    const before = knownStepIDs.current;
    knownStepIDs.current = steps.map((step) => step.id);
    const known = new Set(before);
    const added = steps.find((step) => !known.has(step.id));
    if (added) { setSelectedID(added.id); return; }
    if (selectedID === FALLBACK_ID || steps.some((step) => step.id === selectedID)) return;
    const was = before.indexOf(selectedID);
    setSelectedID(steps[Math.min(Math.max(was, 0), steps.length - 1)]?.id ?? "");
  }, [steps, selectedID]);
  const fallbackSelected = selectedID === FALLBACK_ID && fallbackEnabled;
  const selectedIndex = fallbackSelected ? -1 : Math.max(0, steps.findIndex((step) => step.id === selectedID));

  // issue points at the field behind validationMessage, checked in the same
  // order, so the save bar can open the right tab and step. Unloaded provider
  // settings have no field to show.
  const firstDuplicate = steps.find((step, index) => step.provider && step.model && steps.slice(0, index).some((other) => other.provider && other.model && stepKey(other) === stepKey(step)));
  const issue: { tab: EditorTab; select?: string; focusID: string } | null = valid || providerSettingsMessage ? null
    : markupInvalid ? { tab: "pricing", focusID: "chain-markup-input" }
      : officialInvalid ? { tab: "pricing", focusID: invalidOfficialRate(officialInput) ? "chain-official-input" : "chain-official-output" }
        : !name.trim() || !isValidChainName(name.trim()) ? { tab: "routing", focusID: "chain-name" }
          : completeSteps.length === 0 || incompleteSteps ? { tab: "routing", select: steps.find((step) => !step.provider || !step.model)?.id, focusID: "chain-inspector-heading" }
            : duplicate ? { tab: "routing", select: firstDuplicate?.id, focusID: "chain-inspector-heading" }
              : fallbackEnabled && (fallbackError || !fallbackPreview.ok) ? { tab: "routing", select: FALLBACK_ID, focusID: "chain-inspector-heading" }
                : badStaticStep >= 0 ? { tab: "routing", select: completeSteps[badStaticStep].id, focusID: "chain-inspector-heading" }
                  : badImageStep >= 0 ? { tab: "routing", select: completeSteps[badImageStep].id, focusID: "chain-inspector-heading" }
                    : { tab: "pricing", focusID: "chain-price-input" };
  const issueInView = issue !== null && issue.tab === activeTab && (issue.select === undefined || issue.select === (fallbackSelected ? FALLBACK_ID : steps[selectedIndex]?.id));
  const showIssue = () => {
    if (!issue) return;
    setActiveTab(issue.tab);
    if (issue.select) setSelectedID(issue.select);
    setRevealID(issue.focusID);
  };
  // Runs after the tab or step it points at has rendered.
  useEffect(() => {
    if (!revealID) return;
    const target = document.getElementById(revealID);
    target?.scrollIntoView({ block: revealID === "chain-inspector-heading" ? "start" : "center" });
    target?.focus({ preventScroll: true });
    setRevealID(null);
  }, [revealID, activeTab, selectedID]);
  // On a narrow screen the inspector sits below the list, so an explicit pick
  // scrolls to it.
  const selectStep = (stepID: string) => {
    firstPickerFocus.current = false;
    setSelectedID(stepID);
    if (window.matchMedia("(max-width: 1023px)").matches) setRevealID("chain-inspector-heading");
  };
  const rowProblem = (draft: DraftChainStep) => {
    if (!draft.provider || !draft.model) return "";
    const costLookup = costLookupFor(draft.provider);
    const step = costLookup ? reconcileDraftEstimate(draft) : draft;
    if (duplicateRowKeys.has(stepKey(step))) return "Duplicate of another step";
    if (step.priceSource === "static" && !staticStepPreview(step, inheritedMarkup ?? 0).ok) return costLookup ? "Estimated cost needs a fix" : "Static price needs a fix";
    if (step.priceSource === "discount" && !discountStepPreview(step).ok) return "Discount price needs a fix";
    if (imageStepProblem(step) !== "") return "Image price needs a fix";
    return "";
  };

  const saveMutation = useMutation({
    mutationFn: () => {
      const payload = { name: name.trim(), strategy, input_per_m: chainPrice.inputPerM, output_per_m: chainPrice.outputPerM, cache_write_per_m: chainPrice.cacheWritePerM, cache_read_per_m: chainPrice.cacheReadPerM, market_slugs: parseMarketSlugs(marketSlugs), reorder_by_market: reorderByMarket, markup_percent: markupEnabled ? markupNumber : null, official_input_per_m: officialManual ? officialInputNumber : null, official_output_per_m: officialManual ? officialOutputNumber : null, steps: completeSteps.map((step) => stepPayload(step, costLookupFor(step.provider))), fallback_provider: fallbackEnabled ? fallback.provider : "", fallback_model: fallbackEnabled ? fallback.model : "", ...(fallbackEnabled ? { fallback_price: fallbackPricePayload(fallbackPrice) } : {}), display_provider: displayProvider, capability_overrides: serializeCapOverrides(capOverrides) };
      return isEdit ? api.updateChain(id!, payload) : api.createChain(payload);
    },
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["chains"] });
      queryClient.invalidateQueries({ queryKey: ["health-chains"] });
      toast.success(isEdit ? "Chain updated" : "Chain created", `chain:${name.trim()} is ready to use.`);
      setDirty(false);
      navigate(dashboard("/chains"));
    },
    onError: (saveError: Error) => { setError(saveError.message); toast.error(isEdit ? "Save failed" : "Creation failed", saveError.message); },
  });

  const stepName = (step: DraftChainStep) => step.model || "empty step";
  const updateStep = (stepID: string, next: Partial<DraftChainStep>) => { setSteps((current) => current.map((step) => step.id === stepID ? { ...step, ...next } : step)); setDirty(true); };
  const updateChainRate = (field: RateField, raw: string) => {
    const value = raw === "" ? 0 : Number(raw);
    const validValue = Number.isFinite(value) && value >= 0;
    setPriceDrafts((current) => {
      const next = new Map(current).set(field, raw);
      if (field === "inputPerM") {
        if (chainPrice.cacheWritePerM === 0 || chainPrice.cacheWritePerM === +(chainPrice.inputPerM * CACHE_WRITE_FACTOR).toFixed(8)) next.delete("cacheWritePerM");
        if (chainPrice.cacheReadPerM === 0 || chainPrice.cacheReadPerM === +(chainPrice.inputPerM * CACHE_READ_FACTOR).toFixed(8)) next.delete("cacheReadPerM");
      }
      return next;
    });
    setDirty(true);
    if (!validValue) return;
    setChainPrice((current) => {
      if (field === "inputPerM") return { ...current, inputPerM: value, ...deriveCacheRates(value, { cacheWritePerM: current.cacheWritePerM, cacheReadPerM: current.cacheReadPerM, prevInput: current.inputPerM }) };
      return { ...current, [field]: value };
    });
  };
  const rateDraft = (field: RateField) => priceDrafts.get(field) ?? (chainPrice[field] ? String(chainPrice[field]) : "");
  const moveStep = (index: number, direction: -1 | 1, followFocus = true) => {
    const target = index + direction;
    if (target < 0 || target >= steps.length) return;
    const moved = steps[index];
    setSteps((current) => { const to = index + direction; if (to < 0 || to >= current.length) return current; const next = [...current]; [next[index], next[to]] = [next[to], next[index]]; return next; });
    setDirty(true);
    if (followFocus) setPendingFocus({ stepID: moved.id, direction });
    setMoveAnnouncement(`Moved ${stepName(moved)} to position ${target + 1} of ${steps.length}.`);
  };
  const removeStep = (stepID: string) => {
    const removed = steps.find((step) => step.id === stepID);
    setSteps((current) => current.length === 1 ? current : current.filter((step) => step.id !== stepID));
    setDirty(true);
    if (removed && steps.length > 1) setMoveAnnouncement(`Removed ${stepName(removed)}.`);
  };
  const addStep = () => { setSteps((current) => [...current, makeDraftStep()]); setDirty(true); };
  const providerByID = (id: string) => providers.find((provider) => provider.id === id);
  // Picking a model on a pinned Surplus provider fills its market slug and
  // portal name, unless the operator typed different ones by hand. Both are
  // filled from the alias right away, then corrected once Surplus answers with
  // the id and name it uses for the provider.
  const pickStepModel = (step: DraftChainStep, next: Pick<DraftChainStep, "provider" | "model">) => {
    const prevProvider = providerByID(step.provider);
    const prevLabels = surplusLabels[step.model.trim()];
    const slugIsAuto = [""].concat(autoMarketSlug(prevProvider, step.model), autoMarketSlug(prevProvider, step.model, prevLabels)).includes(step.marketSlug.trim());
    const nameIsAuto = step.displayName.trim() === "" || step.displayName.trim() === resolveSurplusProvider(prevProvider, prevLabels).name;
    const provider = providerByID(next.provider);
    const labels = surplusLabels[next.model.trim()];
    updateStep(step.id, {
      ...next,
      // A pinned key belongs to the old provider.
      ...(next.provider !== step.provider ? { accountId: "" } : {}),
      ...(slugIsAuto ? { marketSlug: autoMarketSlug(provider, next.model, labels) } : {}),
      ...(nameIsAuto ? { displayName: resolveSurplusProvider(provider, labels).name } : {}),
    });
    if (labels || !surplusProviderOf(provider)) return;
    const guessSlug = autoMarketSlug(provider, next.model);
    void loadSurplusLabels(next.model).then((book) => {
      if (!book) return;
      const resolved = resolveSurplusProvider(provider, book);
      setSteps((current) => current.map((s) => {
        if (s.id !== step.id || s.provider !== next.provider || s.model !== next.model) return s;
        return {
          ...s,
          marketSlug: s.marketSlug.trim() === guessSlug ? autoMarketSlug(provider, next.model, book) : s.marketSlug,
          displayName: s.displayName.trim() === "" ? resolved.name : s.displayName,
        };
      }));
    });
  };
  // Bulk-added steps replace a still-empty step rather than sit behind it.
  const addSurplusSteps = (added: NewStep[]) => {
    if (added.length === 0) return;
    setSteps((current) => [
      ...current.filter((step) => step.provider || step.model),
      ...added.map((step) => ({ ...makeDraftStep({ provider: step.provider, model: step.model }), marketSlug: step.marketSlug, displayName: step.displayName })),
    ]);
    setDirty(true);
    setMoveAnnouncement(`Added ${added.length} ${added.length === 1 ? "step" : "steps"}.`);
  };
  // Alt+Arrow on a step row reorders it without reaching for the buttons.
  const onStepKeyDown = (event: ReactKeyboardEvent<HTMLLIElement>, index: number) => {
    if (!event.altKey || (event.key !== "ArrowUp" && event.key !== "ArrowDown")) return;
    event.preventDefault();
    moveStep(index, event.key === "ArrowUp" ? -1 : 1, false);
  };

  const exit = async () => {
    if (dirty) {
      const ok = await confirmAction({
        title: "Discard unsaved changes?",
        description: "Your route edits have not been saved. Leaving now throws them away.",
        confirmLabel: "Discard changes",
        cancelLabel: "Keep editing",
        tone: "danger",
      });
      if (!ok) return;
    }
    navigate(dashboard("/chains"));
  };
  const onBackLink = (event: MouseEvent) => {
    if (!dirty) return;
    event.preventDefault();
    void exit();
  };

  // Discard restores the last saved chain (or a blank draft when creating).
  const discard = () => {
    setName(existing?.name ?? "");
    setStrategy(existing ? normalizeChainStrategy(existing.strategy) : "priority");
    setSteps(existing ? toDraftSteps(existing) : [makeDraftStep()]);
    setFallbackEnabled(Boolean(existing?.fallback_provider && existing?.fallback_model));
    setFallback(makeDraftStep(existing?.fallback_provider && existing?.fallback_model ? { provider: existing.fallback_provider, model: existing.fallback_model } : undefined));
    loadCustomFields(existing);
    setError("");
    setDirty(false);
  };

  const target = `chain:${trimmedName || "your-chain"}`;
  const copyTarget = async () => {
    try {
      await navigator.clipboard.writeText(`chain:${trimmedName}`);
      toast.success("Chain target copied", `Use chain:${trimmedName} as the model.`);
    } catch {
      toast.error("Copy failed", "Your browser did not allow access to the clipboard.");
    }
  };

  const providers = providersQuery.data?.providers ?? [];
  // Surplus provider ids and names for the models on pinned Surplus steps.
  const surplusLabels = useSurplusLabels(steps.filter((step) => surplusProviderOf(providerByID(step.provider))).map((step) => step.model));

  if (chainsQuery.isLoading || (isEdit && existing && !hydrated)) return <EditorSkeleton />;
  if (chainsQuery.isError || (isEdit && !existing)) {
    return (
      <>
        <nav aria-label="Breadcrumb" className="mb-3 flex items-center gap-1.5 text-[13px] text-fg-muted">
          <Link to={dashboard("/chains")} className={cn("inline-flex min-h-6 items-center gap-1.5 rounded-md hover:text-fg", focusRing)}>
            <ArrowLeft className="h-3.5 w-3.5" aria-hidden="true" />
            Chains
          </Link>
        </nav>
        <ErrorBanner message={chainsQuery.isError ? "Couldn't load this chain. Return to Chains and try again." : "This chain no longer exists. It may have been deleted in another tab."} />
      </>
    );
  }

  const previewSummary = `${strategyLabel(strategy)} · ${completeSteps.length} model${completeSteps.length === 1 ? "" : "s"}${fallbackEnabled && fallback.model ? " + fallback" : ""}`;
  const providerLabel = (providerID: string) => providerByID(providerID)?.display_name || providerID;
  const sourceSummary = (step: DraftChainStep) => {
    if (step.priceSource !== "market" && costLookupFor(step.provider)) return "Estimated cost";
    if (step.priceSource === "discount") return step.discountPercent.trim() ? `Discount ${step.discountPercent.trim()}%` : "Discount";
    if (step.priceSource === "static") return "Static price";
    return "Market slug";
  };
  const selectedStep = fallbackSelected ? null : steps[selectedIndex];
  const flaggedTab = !valid && dirty && issue ? issue.tab : null;

  const routingTab = (
    <div className="space-y-4">
      <Panel title="Name and strategy" titleId="chain-basics-heading" icon={ICONS.chains}>
        <div className="grid gap-x-6 gap-y-4 p-4 xl:grid-cols-[minmax(0,22rem)_minmax(0,1fr)]">
          <div className="space-y-1.5">
            <label htmlFor="chain-name" className="flex items-baseline justify-between text-[12.5px] font-medium text-fg">
              Chain name
              <span className="text-[12px] font-normal text-fg-muted">Required</span>
            </label>
            <Input
              id="chain-name"
              value={name}
              onChange={(event) => { setName(event.target.value); setDirty(true); }}
              placeholder="production-fallback"
              className={cn("font-mono", nameError && "border-bad")}
              aria-required="true"
              aria-invalid={Boolean(nameError)}
              aria-describedby="chain-name-hint"
            />
            {nameError ? (
              <FieldMessage id="chain-name-hint">{nameError}</FieldMessage>
            ) : (
              <FieldMessage id="chain-name-hint" tone="muted"><span>Letters, numbers, hyphens, underscores and dots. Call it as <span className="break-all font-mono">chain:{trimmedName || "your-chain"}</span> or by the bare name.</span></FieldMessage>
            )}
          </div>
          <div className="min-w-0 space-y-2">
            <span id="chain-strategy-label" className="block text-[12.5px] font-medium text-fg">Routing strategy</span>
            <SegmentedRadios
              options={strategyRadioOptions}
              value={strategy}
              onChange={(next) => { setStrategy(next); setDirty(true); }}
              labelledBy="chain-strategy-label"
              describedBy="chain-strategy-hint"
            />
            <p id="chain-strategy-hint" className="text-[12px] leading-5 text-fg-muted">{strategyDescription(strategy)}</p>
          </div>
        </div>
      </Panel>

      <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_340px] lg:items-start xl:grid-cols-[minmax(0,1fr)_380px]">
        <Panel title="Route steps" titleId="chain-steps-heading" icon={ICONS.route} subtitle={`${steps.length} ${steps.length === 1 ? "step" : "steps"} in configured order`} className="min-w-0">
          <div className="flex items-center gap-3 border-b border-line px-4 py-3">
            <span className="min-w-0 flex-1">
              <label htmlFor="chain-reorder-toggle" id="chain-reorder-label" className="block cursor-pointer text-[13px] font-medium text-fg">Order by market price</label>
              <span id="chain-reorder-hint" className="mt-0.5 block text-[12px] leading-5 text-fg-muted">
                {reorderByMarket
                  ? "On: the cheapest bound slug is tried first, so the order run can differ from this list. Requires steps to have market slugs."
                  : "Tries the cheapest bound slug first. Requires steps to have market slugs."}
              </span>
            </span>
            <Toggle id="chain-reorder-toggle" aria-labelledby="chain-reorder-label" aria-describedby="chain-reorder-hint" checked={reorderByMarket} onChange={(next) => { setReorderByMarket(next); setDirty(true); }} />
          </div>
          <div className="@container">
            <div aria-hidden="true" className="hidden grid-cols-[1.5rem_minmax(0,1.6fr)_minmax(0,1fr)_minmax(0,0.9fr)_6.75rem] gap-x-3 border-b border-line px-4 py-2 text-[12px] font-medium text-fg-muted @2xl:grid">
              <span>#</span>
              <span>Model and provider</span>
              <span>Portal name</span>
              <span>Price source</span>
              <span className="sr-only">Actions</span>
            </div>
            <p id="chain-steps-keyboard-hint" className="sr-only">Press Alt plus Up or Down arrow inside a step to move it.</p>
            <ol className="divide-y divide-line" aria-labelledby="chain-steps-heading" aria-describedby="chain-steps-keyboard-hint">
              {steps.map((step, index) => {
                const position = `step ${index + 1} of ${steps.length}`;
                const model = step.model ? `, ${step.model}` : "";
                const selected = !fallbackSelected && index === selectedIndex;
                const problem = rowProblem(step);
                const provider = providerByID(step.provider);
                return (
                  <li
                    key={step.id}
                    onKeyDown={(event) => onStepKeyDown(event, index)}
                    onClick={(event) => { if (!(event.target as HTMLElement).closest("button, a, input, select, textarea")) selectStep(step.id); }}
                    className={cn(
                      "grid cursor-pointer grid-cols-[1.5rem_minmax(0,1fr)_auto] items-center gap-x-3 px-4 py-2.5 transition-colors @2xl:grid-cols-[1.5rem_minmax(0,1.6fr)_minmax(0,1fr)_minmax(0,0.9fr)_6.75rem]",
                      selected ? "bg-tone-soft ring-2 ring-inset ring-tone" : "hover:bg-hover",
                    )}
                  >
                    <span aria-hidden="true"><StepNumber n={index + 1} /></span>
                    <button
                      type="button"
                      onClick={() => selectStep(step.id)}
                      aria-current={selected ? "true" : undefined}
                      className={cn("flex min-h-11 min-w-0 items-center gap-2.5 rounded-lg text-left sm:min-h-10", focusRing)}
                    >
                      <span className="sr-only">Configure step {index + 1}: </span>
                      {step.provider
                        ? <ProviderLogo icon={providerIcon(provider, step.provider)} name={providerLabel(step.provider)} size={20} />
                        : <span className="h-5 w-5 shrink-0 rounded-md border border-dashed border-line-strong" aria-hidden="true" />}
                      <span className="min-w-0 flex-1">
                        <span className={cn("flex items-start gap-1.5 font-mono text-[13px]", step.model ? "text-fg" : "text-fg-muted")} title={step.model || undefined}>
                          <span className="line-clamp-2 break-all">{step.model || "Choose a model"}</span>
                          {problem && (
                            <>
                              <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-warn" strokeWidth={1.75} aria-hidden="true" />
                              <span className="sr-only">({problem})</span>
                            </>
                          )}
                        </span>
                        <span className="block truncate text-[12px] text-fg-muted">
                          {step.provider ? providerLabel(step.provider) : "No provider yet"}
                          <span className="@2xl:hidden"> · {sourceSummary(step)}</span>
                        </span>
                      </span>
                    </button>
                    <span className="hidden min-w-0 truncate text-[13px] @2xl:block" title={step.displayName || undefined}>
                      {step.displayName.trim() ? <span className="text-fg">{step.displayName}</span> : <span className="text-fg-muted">Provider's own name</span>}
                    </span>
                    <span className="hidden min-w-0 @2xl:block">
                      <span className="block truncate text-[13px] text-fg">{sourceSummary(step)}</span>
                      {step.priceSource === "market" && step.marketSlug.trim() && (
                        <span className="block truncate font-mono text-[12px] text-fg-muted" title={step.marketSlug}>{step.marketSlug}</span>
                      )}
                    </span>
                    <span className="flex shrink-0 items-center justify-end">
                      <button
                        type="button"
                        ref={(element) => { const entry = moveButtons.current.get(step.id) ?? { up: null, down: null }; entry.up = element; moveButtons.current.set(step.id, entry); }}
                        disabled={index === 0}
                        onClick={() => moveStep(index, -1)}
                        className={iconButton}
                        aria-label={`Move ${position}${model} up`}
                        title="Move up"
                      >
                        <ArrowUp className="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
                      </button>
                      <button
                        type="button"
                        ref={(element) => { const entry = moveButtons.current.get(step.id) ?? { up: null, down: null }; entry.down = element; moveButtons.current.set(step.id, entry); }}
                        disabled={index === steps.length - 1}
                        onClick={() => moveStep(index, 1)}
                        className={iconButton}
                        aria-label={`Move ${position}${model} down`}
                        title="Move down"
                      >
                        <ArrowDown className="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
                      </button>
                      <button
                        type="button"
                        disabled={steps.length === 1}
                        onClick={() => removeStep(step.id)}
                        className={cn(iconButton, "hover:bg-bad/10 hover:text-bad")}
                        aria-label={`Remove ${position}${model}`}
                        title="Remove step"
                      >
                        <X className="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
                      </button>
                    </span>
                  </li>
                );
              })}
            </ol>
          </div>
          <span className="sr-only" role="status">{moveAnnouncement}</span>
          <div className="space-y-2 border-t border-line px-4 py-3">
            {stepsError && <FieldMessage id="chain-steps-error">{stepsError}</FieldMessage>}
            <button
              type="button"
              onClick={addStep}
              className={cn("inline-flex min-h-9 w-full items-center justify-center gap-1.5 rounded-lg border border-dashed border-line-strong bg-surface px-3 text-[13px] font-medium text-fg transition-colors hover:border-tone-ring hover:bg-tone-soft hover:text-tone", focusRing)}
            >
              <Plus className="h-4 w-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
              Add model
            </button>
            <SurplusStepsAdder
              providers={providers}
              existing={steps}
              defaultModel={[...steps].reverse().find((step) => step.model)?.model || name.trim()}
              onAdd={addSurplusSteps}
            />
          </div>

          <div className={cn("flex flex-wrap items-center gap-3 border-t border-dashed border-line-strong px-4 py-3 transition-colors", fallbackSelected && "bg-tone-soft ring-2 ring-inset ring-tone")}>
            <IconTile icon={Shield} size="sm" tone="warn" />
            <span className="min-w-0 flex-1">
              <label htmlFor="chain-fallback-toggle" id="chain-fallback-label" className="block cursor-pointer text-[13px] font-medium text-fg">Final fallback</label>
              <span id="chain-fallback-hint" className="mt-0.5 block truncate text-[12px] leading-5 text-fg-muted">
                {fallbackEnabled && fallback.model
                  ? <><span className="font-mono text-fg">{fallback.model}</span> · {providerLabel(fallback.provider)}</>
                  : "Tried last, after every step fails."}
              </span>
            </span>
            {fallbackEnabled && (
              <Button variant="ghost" type="button" onClick={() => selectStep(FALLBACK_ID)} aria-current={fallbackSelected ? "true" : undefined} className="[@media(pointer:coarse)]:min-h-11">
                Configure
              </Button>
            )}
            <Toggle
              aria-labelledby="chain-fallback-label"
              aria-describedby="chain-fallback-hint"
              id="chain-fallback-toggle"
              checked={fallbackEnabled}
              onChange={(next) => { setFallbackEnabled(next); if (next) setSelectedID(FALLBACK_ID); setDirty(true); }}
            />
          </div>

          <div className="border-t border-line bg-subtle px-4 py-3">
            <div className="mb-2 flex flex-wrap items-baseline justify-between gap-x-3 gap-y-0.5">
              <h3 className="text-[12.5px] font-medium text-fg">{reorderByMarket ? "Route preview, configured order" : "Route preview"}</h3>
              <span className="text-[12px] text-fg-muted">{previewSummary}</span>
            </div>
            <ChainRoutePreview chain={routeChain} providers={providers} compact />
          </div>
        </Panel>

        <section aria-labelledby="chain-inspector-heading" className="min-w-0 rounded-2xl border border-line bg-surface shadow-[var(--shadow-card)] lg:sticky lg:top-4 lg:max-h-[calc(100dvh-11rem)] lg:overflow-y-auto">
          <div className="border-b border-line px-4 py-3">
            <h2 id="chain-inspector-heading" tabIndex={-1} className="rounded-md text-[14px] font-semibold text-fg focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500">
              {fallbackSelected ? "Final fallback" : `Configure step ${selectedIndex + 1}`}
            </h2>
            <p className="mt-0.5 truncate text-[12px] text-fg-muted">
              {fallbackSelected
                ? "Tried last, after every step fails. Priced on its own."
                : selectedStep?.provider ? <>Upstream provider: {providerLabel(selectedStep.provider)}</> : "Choose the model this step calls."}
            </p>
          </div>
          {fallbackSelected ? (
            <div className="space-y-3 p-4">
              <ChainModelPicker
                value={fallback}
                providers={providers}
                onChange={(next) => { setFallback((current) => ({ ...current, ...next })); setDirty(true); }}
                invalid={Boolean(fallbackError && dirty)}
                label="Final fallback model"
                describedBy={fallbackError ? "chain-fallback-error" : undefined}
              />
              {fallbackError && <FieldMessage id="chain-fallback-error" tone={dirty ? "bad" : "muted"}>{fallbackError}</FieldMessage>}
              <FallbackPriceFields
                draft={fallbackPrice}
                preview={fallbackPreview}
                autoKnown={fallbackAutoKnown}
                onChange={(next) => { setFallbackPrice((current) => ({ ...current, ...next })); setDirty(true); }}
              />
            </div>
          ) : selectedStep ? (
            <div key={selectedStep.id} className="space-y-3 p-4">
              <ChainModelPicker
                value={selectedStep}
                providers={providers}
                onChange={(next) => pickStepModel(selectedStep, next)}
                autoFocus={firstPickerFocus.current && selectedIndex === 0 && !selectedStep.model}
                invalid={Boolean(selectedStep.provider && selectedStep.model && duplicateRowKeys.has(stepKey(selectedStep)))}
                label={`Step ${selectedIndex + 1} model`}
                describedBy={stepsError ? "chain-steps-error" : undefined}
              />
              {selectedStep.provider && selectedStep.model && duplicateRowKeys.has(stepKey(selectedStep)) && (
                <FieldMessage>Each route step must be a different provider/model target or use a different market slug.</FieldMessage>
              )}
              <StepPriceSource
                step={selectedStep}
                stepNumber={selectedIndex + 1}
                inheritedMarkup={inheritedMarkup}
                inheritedLabel={inheritedMarkupLabel}
                suggestedSlug={autoMarketSlug(providerByID(selectedStep.provider), selectedStep.model, surplusLabels[selectedStep.model.trim()])}
                cnyRate={cnyRateFor(selectedStep.provider)}
                accounts={accountsFor(selectedStep.provider)}
                costLookup={costLookupFor(selectedStep.provider)}
                manualOfficial={officialManual ? officialRef : undefined}
                onChange={(next) => updateStep(selectedStep.id, next)}
              />
            </div>
          ) : null}
        </section>
      </div>
    </div>
  );

  const pricingTab = (
    <div className="grid gap-4 xl:grid-cols-2 xl:items-start">
      <Panel title="Market pricing" titleId="chain-market-heading" icon={Store} subtitle="Price this chain from the market.">
        <div className="space-y-2 p-4">
          <Field label="Market slugs" hint="One slug per line. KeiRouter prices this chain from the cheapest of these plus markup. Leave empty to set the price manually.">
            <Textarea
              value={marketSlugs}
              onChange={(event) => { setMarketSlugs(event.target.value); setDirty(true); }}
              rows={4}
              spellCheck={false}
              placeholder={"cbcn/deepseek-v4.1-flash\nali/deepseek-v4.1-flash\nsurplus-trusted:deepseek-v4.1-flash\nsurplus-any:deepseek-v4.1-flash"}
              className="font-mono"
            />
          </Field>
          <SyntaxHelp summary="Market slug syntax">
            <p>Use an inferhub.dev slug (e.g. <span className="font-mono text-fg">cbcn/deepseek-v4.1-flash</span>) or a Surplus Intelligence model as <span className="font-mono text-fg">surplus:&lt;model&gt;</span>. Use <span className="font-mono text-fg">surplus-trusted:&lt;model&gt;</span> to price only from trusted, available, healthy Surplus offers, <span className="font-mono text-fg">surplus-untrusted:&lt;model&gt;</span> to price and route only from untrusted ones (a seller with any trusted offer is left out), or <span className="font-mono text-fg">surplus-any:&lt;model&gt;</span> to use every available, healthy offer, trusted or not. Requests on any of these are billed Surplus's reported cost plus markup.</p>
            <p>To pin one Surplus provider, set <span className="font-mono text-fg">surplus-trusted@&lt;provider&gt;:&lt;model&gt;</span> on a step's market slug, or <span className="font-mono text-fg">surplus-any@&lt;provider&gt;:&lt;model&gt;</span> to also accept that provider's untrusted offers. A chain-level slug cannot pin a provider.</p>
          </SyntaxHelp>
        </div>
        <div className="flex flex-wrap items-center gap-3 border-t border-line px-4 py-3">
          <span className="min-w-0 flex-1">
            <label htmlFor="chain-markup-toggle" id="chain-markup-label" className="block cursor-pointer text-[13px] font-medium text-fg">Custom markup for this chain</label>
            <span id="chain-markup-hint" className="mt-0.5 block text-[12px] leading-5 text-fg-muted">
              {markupEnabled
                ? "Overrides the global markup for this chain's market price and Surplus-billed requests. 0 = no markup."
                : `Off: follows the global markup (${marketSettings.data?.markup_percent ?? "…"}%).`}
            </span>
          </span>
          {markupEnabled && (
            <span className="flex items-center gap-2">
              <Input id="chain-markup-input" type="number" min={0} max={1000} step="any" value={markupValue} onChange={(event) => { setMarkupValue(event.target.value); setDirty(true); }} className="w-28" aria-label="Chain markup percent" aria-invalid={markupInvalid || undefined} />
              <span className="text-[13px] text-fg-muted">%</span>
            </span>
          )}
          <Toggle
            id="chain-markup-toggle"
            aria-labelledby="chain-markup-label"
            aria-describedby="chain-markup-hint"
            checked={markupEnabled}
            onChange={(next) => { setMarkupEnabled(next); if (next && markupValue === "") setMarkupValue(String(marketSettings.data?.markup_percent ?? 0)); setDirty(true); }}
          />
        </div>
        {markupInvalid && <div className="px-4 pb-3"><FieldMessage>Chain markup must be between 0 and 1000%.</FieldMessage></div>}
      </Panel>

      <div className="space-y-4">
        <Panel title="Model pricing" titleId="chain-pricing-heading" icon={DollarSign} subtitle="One price for the whole chain, applied to every step. Blank uses the catalog price.">
          <div className="space-y-3 p-4">
            {hasMarketSlugs && <FieldMessage tone="muted">Market slugs are set, so these prices are managed automatically from the market.</FieldMessage>}
            <div className="grid grid-cols-2 gap-3">
              <Field label="Input $/M"><Input id="chain-price-input" type="number" min={0} step="0.01" disabled={hasMarketSlugs} value={rateDraft("inputPerM")} onChange={(event) => updateChainRate("inputPerM", event.target.value)} placeholder="0" /></Field>
              <Field label="Output $/M"><Input type="number" min={0} step="0.01" disabled={hasMarketSlugs} value={rateDraft("outputPerM")} onChange={(event) => updateChainRate("outputPerM", event.target.value)} placeholder="0" /></Field>
              <Field label={`Cache write $/M${chainPrice.cacheWritePerM === +(chainPrice.inputPerM * CACHE_WRITE_FACTOR).toFixed(8) ? " (auto)" : ""}`}><Input type="number" min={0} step="0.01" disabled={hasMarketSlugs} value={rateDraft("cacheWritePerM")} onChange={(event) => updateChainRate("cacheWritePerM", event.target.value)} placeholder="auto" /></Field>
              <Field label={`Cache read $/M${chainPrice.cacheReadPerM === +(chainPrice.inputPerM * CACHE_READ_FACTOR).toFixed(8) ? " (auto)" : ""}`}><Input type="number" min={0} step="0.01" disabled={hasMarketSlugs} value={rateDraft("cacheReadPerM")} onChange={(event) => updateChainRate("cacheReadPerM", event.target.value)} placeholder="auto" /></Field>
            </div>
            {needsPricing && <FieldMessage>Set both input and output price, or clear all price fields.</FieldMessage>}
          </div>
        </Panel>

        <Panel title="Official price" titleId="chain-official-heading" icon={BadgePercent} subtitle="Reference for the discount shown on the public model page. It is never charged.">
          <div className="flex flex-wrap items-center gap-3 px-4 py-3">
            <span className="min-w-0 flex-1">
              <label htmlFor="chain-official-toggle" id="chain-official-label" className="block cursor-pointer text-[13px] font-medium text-fg">Set official price manually</label>
              <span id="chain-official-hint" className="mt-0.5 block text-[12px] leading-5 text-fg-muted">
                {officialManual
                  ? "The discount is measured against these prices instead of the detected ones."
                  : officialAuto
                    ? <>Off: from models.dev ({officialAuto.provider ? `${officialAuto.provider}'s own listing` : "most common price across providers"}): <span className="font-mono text-fg">${officialAuto.input_per_m}</span> input, <span className="font-mono text-fg">${officialAuto.output_per_m}</span> output per 1M.</>
                    : isEdit
                      ? "Off: this model is not on models.dev, so no discount is shown."
                      : "Off: detected from models.dev after saving."}
              </span>
              {officialPreview > 0 && <span className="mt-1 block text-[12px] leading-5 text-fg-muted">Public page shows <span className="font-medium text-tone">-{officialPreview}%</span> at the current chain price.</span>}
            </span>
            <Toggle
              id="chain-official-toggle"
              aria-labelledby="chain-official-label"
              aria-describedby="chain-official-hint"
              checked={officialManual}
              onChange={(next) => {
                setOfficialManual(next);
                if (next && officialInput === "" && officialOutput === "" && officialAuto) {
                  setOfficialInput(String(officialAuto.input_per_m));
                  setOfficialOutput(String(officialAuto.output_per_m));
                }
                setDirty(true);
              }}
            />
          </div>
          {officialManual && (
            <div className="space-y-2 border-t border-line p-4">
              <div className="grid grid-cols-2 gap-3">
                <Field label="Official input $/M"><Input id="chain-official-input" type="number" min={0} step="any" value={officialInput} onChange={(event) => { setOfficialInput(event.target.value); setDirty(true); }} placeholder="e.g. 0.36" /></Field>
                <Field label="Official output $/M"><Input id="chain-official-output" type="number" min={0} step="any" value={officialOutput} onChange={(event) => { setOfficialOutput(event.target.value); setDirty(true); }} placeholder="e.g. 6.84" /></Field>
              </div>
              {officialInvalid && <FieldMessage>Set both official input and output prices above 0, or turn the manual official price off.</FieldMessage>}
            </div>
          )}
        </Panel>
      </div>
    </div>
  );

  const listingTab = (
    <div className="grid gap-4 xl:grid-cols-2 xl:items-start">
      <Panel
        title="Display provider"
        titleId="chain-display-provider-heading"
        icon={Tag}
        subtitle="Vendor category on the public model page."
        action={<Button variant="ghost" type="button" onClick={() => setNewProviderOpen(true)}><Plus aria-hidden="true" />Add provider</Button>}
      >
        <div className="p-4">
          <Field label="Provider" hint="Leave as combo to use the default label. The upstream provider and portal name of each step are set on the Routing tab.">
            <Select value={displayProvider} onChange={(event) => { setDisplayProvider(event.target.value); setDirty(true); }}>
              <option value="">combo (default)</option>
              {(categoriesQuery.data?.categories ?? []).map((c) => (
                <option key={c.id} value={c.id}>{c.label}</option>
              ))}
            </Select>
          </Field>
        </div>
      </Panel>

      <Panel title="Capability badges" titleId="chain-caps-heading" icon={BadgeCheck} subtitle="Force the badges on the public model page. Auto keeps the detected value. Routing is not affected.">
        <ul className="divide-y divide-line">
          {CAP_KEYS.map((key) => (
            <li key={key} className="flex items-center justify-between gap-3 px-4 py-2.5">
              <span id={`chain-cap-${key}`} className="text-[13px] font-medium capitalize text-fg">{key}</span>
              <SegmentedRadios
                compact
                options={capOptions}
                value={capOverrides[key]}
                onChange={(state) => { setCapOverrides((current) => ({ ...current, [key]: state })); setDirty(true); }}
                labelledBy={`chain-cap-${key}`}
              />
            </li>
          ))}
        </ul>
      </Panel>
    </div>
  );

  return (
    <>
      <nav aria-label="Breadcrumb" className="mb-3 flex items-center gap-1.5 text-[13px] text-fg-muted">
        <Link to={dashboard("/chains")} onClick={onBackLink} className={cn("inline-flex min-h-6 items-center gap-1.5 rounded-md hover:text-fg", focusRing)}>
          <ArrowLeft className="h-3.5 w-3.5" aria-hidden="true" />
          Chains
        </Link>
        <span aria-hidden="true" className="text-fg-faint">/</span>
        <span className="truncate text-fg" aria-current="page">{isEdit ? existing?.name ?? "Chain" : "New chain"}</span>
      </nav>
      <PageHeader title={isEdit ? `Edit ${existing?.name ?? "chain"}` : "Create chain"} />
      <div className="-mt-3 mb-5 flex min-w-0 items-center gap-2 text-[13px]">
        <span className="shrink-0 text-fg-muted">Model target</span>
        <span className="min-w-0 truncate font-mono text-fg" title={target}>{target}</span>
        <button
          type="button"
          onClick={copyTarget}
          disabled={!trimmedName}
          className={cn("flex h-9 w-9 shrink-0 items-center justify-center rounded-lg text-fg-muted transition-colors hover:bg-hover hover:text-fg disabled:cursor-not-allowed disabled:opacity-40 sm:h-8 sm:w-8", focusRing)}
          aria-label={`Copy model target ${target}`}
          title="Copy model target"
        >
          <Copy className="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
        </button>
      </div>

      {customProvidersQuery.isError && (
        <ErrorBanner
          className="mb-4"
          message="Couldn't load provider settings, so this chain can't be saved yet."
          action={<Button variant="secondary" onClick={() => customProvidersQuery.refetch()} disabled={customProvidersQuery.isFetching} className="min-h-11 sm:min-h-9">Try again</Button>}
        />
      )}
      <EditorTabs active={activeTab} onChange={(next) => { firstPickerFocus.current = false; setActiveTab(next); }} flagged={flaggedTab} />
      <div id={`chain-panel-${activeTab}`} role="tabpanel" aria-labelledby={`chain-tab-${activeTab}`} className="min-w-0">
        {activeTab === "routing" ? routingTab : activeTab === "pricing" ? pricingTab : listingTab}
      </div>

      {error && <div className="mt-4"><ErrorBanner message={error} /></div>}

      <div ref={saveBarRef} className="sticky bottom-4 z-20 mt-5 flex flex-wrap items-center gap-2 rounded-2xl border border-line bg-subtle px-4 py-3 shadow-[var(--shadow-float)] sm:px-5">
        <span className="flex w-full min-w-0 items-center gap-1.5 text-[12.5px] sm:mr-auto sm:w-auto sm:flex-1" role="status">
          {saveMutation.isPending ? (
            <span className="text-fg-muted">Saving…</span>
          ) : !valid && dirty ? (
            <>
              <AlertTriangle className="h-3.5 w-3.5 shrink-0 text-warn" strokeWidth={1.75} aria-hidden="true" />
              <span className="text-fg-muted">{validationMessage}</span>
            </>
          ) : dirty ? (
            <span className="text-fg">Unsaved changes</span>
          ) : (
            <span className="text-fg-muted">{isEdit ? "No changes yet" : valid ? "Ready to create" : validationMessage}</span>
          )}
        </span>
        {!valid && !saveMutation.isPending && issue && !issueInView && (
          <Button variant="ghost" type="button" onClick={showIssue} className="flex-1 sm:flex-none">Show field</Button>
        )}
        {dirty && !saveMutation.isPending && (
          <Button variant="ghost" onClick={discard} className="flex-1 sm:flex-none">Discard</Button>
        )}
        <Button onClick={() => saveMutation.mutate()} disabled={!valid || saveMutation.isPending} aria-busy={saveMutation.isPending || undefined} className="flex-1 sm:flex-none">
          {saveMutation.isPending && <Loader2 className="animate-spin" aria-hidden="true" />}
          {isEdit ? "Save changes" : "Create chain"}
        </Button>
      </div>
      <NewProviderCategoryModal
        open={newProviderOpen}
        onClose={() => setNewProviderOpen(false)}
        onCreated={(id) => { setDisplayProvider(id); setDirty(true); setNewProviderOpen(false); }}
      />
    </>
  );
}

function NewProviderCategoryModal({ open, onClose, onCreated }: { open: boolean; onClose: () => void; onCreated: (id: string) => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [label, setLabel] = useState("");
  const [error, setError] = useState("");
  const create = useMutation({
    mutationFn: () => api.createProviderCategory({ label: label.trim() }),
    onSuccess: (cat) => {
      qc.invalidateQueries({ queryKey: ["provider-categories"] });
      toast.success("Provider added", `${cat.label} is ready to use.`);
      setLabel(""); setError("");
      onCreated(cat.id);
    },
    onError: (e: Error) => setError(e.message),
  });
  const canSubmit = label.trim().length > 0 && !create.isPending;
  const close = () => { setLabel(""); setError(""); onClose(); };
  return (
    <Modal open={open} onClose={close} title="New display provider" subtitle="A label for the public model page filter. The id is derived from the name.">
      <form onSubmit={(e) => { e.preventDefault(); if (canSubmit) create.mutate(); }}>
        <div className="px-5 py-4">
          <Field label="Name" error={error || undefined}>
            <Input value={label} onChange={(e) => { setLabel(e.target.value); setError(""); }} placeholder="e.g. DeepSeek" autoFocus />
          </Field>
        </div>
        <ModalFooter>
          <Button type="button" variant="ghost" onClick={close}>Cancel</Button>
          <Button type="submit" disabled={!canSubmit}>{create.isPending ? "Adding…" : "Add provider"}</Button>
        </ModalFooter>
      </form>
    </Modal>
  );
}
