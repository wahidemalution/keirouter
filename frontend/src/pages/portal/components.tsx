import { copy, usePublicLanguage } from "../../lib/portalCopy";
import { createContext, useContext, useId, useMemo, useState, type ReactNode } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { NavLink } from "react-router-dom";
import {
  AlertTriangle, ArrowDownRight, ArrowUpRight, Copy, Check,
  type LucideIcon,
} from "lucide-react";
import {
  Button, Badge, ErrorBanner, Input, SegmentedControl, Kpi, KpiGrid,
  SectionTitle as DsSectionTitle, TablePagination, useClientPagination,
} from "../../components/ui";
import { AsciiAreaChart, AsciiBar, AsciiPieChart, AsciiSparkline, type ChartSeries } from "../../components/tk/AsciiCharts";
import { TkLabel } from "../../components/tk/TkLabel";
import { TkSpinner } from "../../components/tk/TkSpinner";
import { claimPortalKey, type KeyUsageData, type PortalRecentRequest } from "../../lib/api";
import { formatCostUSD, formatShareLeft } from "../../lib/format";
import { portal } from "../../lib/portalRoutes";
import { vendorOf } from "../../lib/modelVendor";
import { fillDays } from "../../lib/tk/asciiCharts";

// Token-package usage is not priced in USD for the customer, so the shared
// report sections drop every cost value, column and chart series when false.
const ShowCostContext = createContext(true);
export const ShowCostProvider = ShowCostContext.Provider;
const useShowCost = () => useContext(ShowCostContext);

// ─── Layout primitives ─────────────────────────────────────────────────────

/** Padding of a panel body that does not meet the lines around it. */
export const BODY = "px-4 pb-6 lg:px-6";
/** A form with its order summary at the right (below it on smaller screens). */
export const ORDER = "grid grid-cols-1 border-t border-line lg:grid-cols-[minmax(0,1fr)_320px] xl:grid-cols-[minmax(0,1fr)_380px]";
export const SUMMARY = "flex min-w-0 flex-col border-t border-line px-4 py-6 lg:border-l lg:border-t-0 lg:px-6";
export const TEXT_LINK =
  "font-medium text-link underline-offset-4 hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500";

/** A page's headline figures, for Kpi's valueClassName. */
export const FIGURE = "tk-display text-[24px]!";

/** A page's main button, as large as the public pages' buttons. */
export const CTA = "min-h-11 px-5 text-[14px] font-semibold";

/** The first row of a portal page, like the public pages' title row. */
export function PageHeader({
  title, subtitle, action,
}: {
  title: string;
  subtitle?: ReactNode;
  action?: ReactNode;
}) {
  usePublicLanguage();
  return (
    <div className="flex flex-col gap-5 px-4 py-6 sm:flex-row sm:items-center sm:justify-between sm:gap-8 lg:px-6 lg:py-8">
      <div className="min-w-0 max-w-2xl">
        <h1 className="tk-display text-[26px] leading-tight text-fg lg:text-[30px]">{title}</h1>
        {subtitle && <p className="mt-2 text-pretty text-[14px] leading-relaxed text-fg-muted [overflow-wrap:anywhere]">{subtitle}</p>}
      </div>
      {action && <div className="flex shrink-0 flex-wrap items-center gap-2">{action}</div>}
    </div>
  );
}

/** A state with nothing to show: what is missing and what to do about it. */
export function Empty({ title, hint, action }: { title: string; hint?: string; action?: ReactNode }) {
  usePublicLanguage();
  return (
    <div className="px-4 py-6 lg:px-6">
      <p className="text-[15px] font-semibold text-fg">{title}</p>
      {hint && <p className="mt-1.5 max-w-xl text-[14px] leading-relaxed text-fg-muted">{hint}</p>}
      {action && <div className="mt-5 flex">{action}</div>}
    </div>
  );
}

/** A failed load as a row of a page or as a panel's body. */
export function LoadError({ message, action }: { message: string; action?: ReactNode }) {
  usePublicLanguage();
  return (
    <div className="px-4 py-6 lg:px-6">
      <ErrorBanner message={message} action={action} />
    </div>
  );
}

const NOTICE_TONE = {
  ok: { row: "bg-ok/10", icon: "text-ok" },
  warn: { row: "bg-warn/10", icon: "text-warn" },
  neutral: { row: "bg-subtle", icon: "text-fg-muted" },
};

/** One full-width row of news, such as the result of a payment. */
export function Notice({ tone, icon: Icon, children }: { tone: keyof typeof NOTICE_TONE; icon: LucideIcon; children: ReactNode }) {
  usePublicLanguage();
  return (
    <div role="status" className={`flex items-start gap-3 px-4 py-4 lg:px-6 ${NOTICE_TONE[tone].row}`}>
      <Icon className={`mt-0.5 h-4 w-4 shrink-0 ${NOTICE_TONE[tone].icon}`} strokeWidth={1.75} aria-hidden="true" />
      <p className="text-[14px] leading-relaxed text-fg">{children}</p>
    </div>
  );
}

// The focus look is in styles/tk.css (.tk-prompt).
const PROMPT = "tk-prompt flex min-h-14 items-center gap-3 px-4 lg:px-6";
const PROMPT_FIELD = "tk-prompt-field h-11 min-w-0 flex-1 bg-transparent text-[16px] text-fg placeholder:text-fg-muted lg:text-[14px]";

/** A filter drawn like a prompt ("$ provider ..."), as on the public /model page. */
export function PromptSelect({ label, value, onChange, children }: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  children: ReactNode;
}) {
  usePublicLanguage();
  return (
    <label className={PROMPT}>
      <TkLabel>{label}</TkLabel>
      <select value={value} onChange={(e) => onChange(e.target.value)} className={`${PROMPT_FIELD} bg-surface`}>
        {children}
      </select>
    </label>
  );
}

export function PromptSearch({ label, value, onChange, placeholder }: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  placeholder: string;
}) {
  usePublicLanguage();
  return (
    <label className={PROMPT}>
      <TkLabel>{label}</TkLabel>
      <input type="search" value={value} onChange={(e) => onChange(e.target.value)} placeholder={placeholder} className={PROMPT_FIELD} />
    </label>
  );
}

/** One choice in a list or grid of cells, marked the way a terminal would. */
export function ChoiceCell({ selected, onSelect, className = "", children }: {
  selected: boolean;
  onSelect: () => void;
  className?: string;
  children: ReactNode;
}) {
  usePublicLanguage();
  return (
    <button
      type="button"
      aria-pressed={selected}
      onClick={onSelect}
      className={`flex min-w-0 items-start gap-3 px-4 py-4 text-left transition-colors focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-accent-500 lg:px-6 ${
        selected ? "bg-subtle" : "bg-surface hover:bg-hover active:bg-subtle"
      } ${className}`}
    >
      <span className={`whitespace-pre font-mono text-[14px] leading-5 ${selected ? "text-link" : "text-fg-muted"}`} aria-hidden="true">
        {selected ? "[x]" : "[ ]"}
      </span>
      {children}
    </button>
  );
}

// PanelCard is a titled section: a header row, then the body (rows, a table
// or a chart). Portal pages draw it as a ruled row (.tk-page in styles/tk.css).
// The admin key page uses it as a card, so the classes here are the card's.
export function PanelCard({
  icon, title, subtitle, count, action, children, footer, className = "",
}: {
  icon?: LucideIcon;
  title: ReactNode;
  subtitle?: ReactNode;
  count?: number;
  action?: ReactNode;
  children: ReactNode;
  footer?: ReactNode;
  className?: string;
}) {
  usePublicLanguage();
  const headingId = useId();
  return (
    <section aria-labelledby={headingId} className={`overflow-hidden rounded-2xl border border-line bg-surface shadow-[var(--shadow-card)] ${className}`}>
      <div className="tk-panel-head border-b border-line px-4 py-3 sm:px-5">
        <DsSectionTitle
          icon={icon}
          id={headingId}
          title={
            <span className="tk-display inline-flex items-center gap-2">
              {title}
              {count != null && (
                <span className="rounded-md bg-subtle px-1.5 py-px text-[11.5px] font-medium tabular-nums text-fg-muted">{count}</span>
              )}
            </span>
          }
          subtitle={subtitle}
          action={action}
        />
      </div>
      {children}
      {footer}
    </section>
  );
}


// IdField shows a monospace identifier with copy (and optional extra) controls.
export function IdField({ value, children }: { value: string; children?: ReactNode }) {
  usePublicLanguage();
  return (
    <div className="flex items-center gap-1 rounded-lg border border-line bg-subtle py-1 pl-3 pr-1">
      <code className="min-w-0 flex-1 break-all py-1 font-mono text-[13px] text-fg">{value}</code>
      {children}
      <CopyButton value={value} />
    </div>
  );
}

const LOW_PCT = 20;

/** How much is left of a balance: tokens of a package, or PAYG credit. */
export function LeftBar({ label, left, total, format }: {
  label: string;
  left: number;
  total: number;
  format: (n: number) => string;
}) {
  usePublicLanguage();
  const pct = Math.min(100, (Math.max(0, left) / total) * 100);
  const share = formatShareLeft(left, total);
  const amounts = copy(`${format(Math.max(0, left))} dari ${format(total)}`, `${format(Math.max(0, left))} of ${format(total)}`);
  const color = left <= 0 ? "text-bad" : pct <= LOW_PCT ? "text-warn" : "text-link";
  return (
    <div className="mt-3">
      <div
        role="progressbar"
        aria-label={label}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={Math.floor(pct)}
        aria-valuetext={`${share}, ${amounts}`}
      >
        <AsciiBar pct={pct} color={color} className="text-[14px]!" />
      </div>
      <p className="mt-2 flex justify-between gap-3 font-mono text-[13px] tabular-nums text-fg-muted" aria-hidden="true">
        <span><span className="font-semibold text-fg">{share}</span> {copy("tersisa", "left")}</span>
        <span>{amounts}</span>
      </p>
    </div>
  );
}

/** Pages that share one menu entry, as tabs under the page title. */
export function SectionTabs({ label, tabs }: { label: string; tabs: { to: string; label: string }[] }) {
  usePublicLanguage();
  return (
    // Part of the title row (no line above); the current tab is underlined on
    // the line below it.
    <nav aria-label={label} className="-mt-2 flex gap-6 overflow-x-auto border-t-0! px-4 lg:-mt-4 lg:px-6">
      {tabs.map((tab) => (
        <NavLink
          key={tab.to}
          to={tab.to}
          end
          className={({ isActive }) =>
            `flex min-h-11 shrink-0 items-center border-b-2 text-[14px] transition-colors focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-accent-500 ${
              isActive ? "border-[var(--tk-ink)] font-semibold text-fg" : "border-transparent text-fg-muted hover:border-line-strong hover:text-fg"
            }`
          }
        >
          {tab.label}
        </NavLink>
      ))}
    </nav>
  );
}

/** Prices and Settings, the two pages under Models. */
export function ModelTabs() {
  usePublicLanguage();
  return (
    <SectionTabs
      label={copy("Model", "Models")}
      tabs={[
        { to: portal("/models"), label: copy("Harga", "Prices") },
        { to: portal("/models/settings"), label: copy("Pengaturan", "Settings") },
      ]}
    />
  );
}

export function Spinner({ label = copy("Memuat", "Loading") }: { label?: string }) {
  usePublicLanguage();
  return (
    <div className="flex justify-center py-10 text-fg-muted">
      <TkSpinner label={label} />
    </div>
  );
}

// ─── Shared portal onboarding surfaces ────────────────────────────────────

// RevealPanel shows a freshly created plaintext key exactly once. The Done
// button clears it and refetches status/metadata at the call site.
export function RevealPanel({
  value,
  onDone,
  doneLabel = copy("Lanjutkan", "Continue"),
}: {
  value: string;
  onDone: () => void;
  doneLabel?: string;
}) {
  usePublicLanguage();
  return (
    <div className="tk-page">
      <PageHeader
        title={copy("API key siap digunakan", "Your API key is ready")}
        subtitle={copy("Salin dan simpan key ini dengan aman. Demi keamanan, key hanya ditampilkan sekali dan tidak dapat diambil kembali.", "Copy this key now and store it securely. For your protection it is shown only once and cannot be retrieved later.")}
      />
      <div className="space-y-4 px-4 py-6 lg:px-6">
        <IdField value={value} />
        <Button onClick={onDone} className={CTA}>{doneLabel}</Button>
      </div>
    </div>
  );
}

// ClaimForm binds an existing key to the signed-in account.
export function ClaimForm({
  label = copy("Saya sudah punya key", "I already have a key"),
  submitLabel = "Claim existing key",
}: {
  label?: string;
  submitLabel?: string;
}) {
  usePublicLanguage();
  const queryClient = useQueryClient();
  const [value, setValue] = useState("");
  const claim = useMutation({
    mutationFn: () => claimPortalKey(value.trim()),
    onSuccess: () => {
      setValue("");
      queryClient.invalidateQueries({ queryKey: ["portal-status"] });
      queryClient.invalidateQueries({ queryKey: ["portal-key"] });
    },
  });

  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        if (value.trim()) claim.mutate();
      }}
      className="space-y-2"
    >
      <label htmlFor="portal-claim-key" className="block text-[12.5px] font-medium text-fg">
        {label}
      </label>
      <div className="flex flex-col gap-2 sm:flex-row">
        <Input
          id="portal-claim-key"
          type="password"
          value={value}
          onChange={(e) => setValue(e.target.value)}
          placeholder="kr_..."
          className="font-mono"
        />
        <Button type="submit" variant="ghost" className="shrink-0" disabled={!value.trim() || claim.isPending}>
          {claim.isPending ? "Claiming…" : submitLabel}
        </Button>
      </div>
      {claim.error instanceof Error && (
        <p role="alert" className="text-[12.5px] text-bad">{claim.error.message}</p>
      )}
    </form>
  );
}

// SetupCard is the onboarding surface for a signed-in user without a binding.
export function SetupCard({
  provisioning,
  description = "Generate an API key on your plan and start monitoring your usage.",
  claimLabel,
  claimSubmitLabel,
  onCreate,
  creating,
  createError,
}: {
  provisioning: boolean;
  description?: string;
  claimLabel?: string;
  claimSubmitLabel?: string;
  onCreate: () => void;
  creating: boolean;
  createError: string;
}) {
  usePublicLanguage();
  return (
    <PanelCard title={copy("Siapkan API key", "Set up your API key")}>
      <div className={`space-y-4 ${BODY}`}>
        {provisioning ? (
          <>
            <p className="text-[14px] text-fg-muted">{description}</p>
            {createError && <p role="alert" className="text-[12.5px] text-bad">{createError}</p>}
            <Button onClick={onCreate} disabled={creating} className={CTA}>
              {creating ? "Creating…" : copy("Buat API key", "Create API key")}
            </Button>
          </>
        ) : (
          <p className="text-[14px] text-fg-muted">
            {copy("Pembuatan key otomatis nonaktif. Hubungi admin untuk menyiapkan key.", "Automatic key provisioning is disabled. Contact an administrator to set up your key.")}</p>
        )}
      </div>

      <div className="border-t border-line px-4 py-6 lg:px-6">
        <ClaimForm label={claimLabel} submitLabel={claimSubmitLabel} />
      </div>
    </PanelCard>
  );
}

// Set per theme in styles/tk.css. A chart with one series uses the first.
const C_INPUT = "var(--tk-chart-1)";
const C_OUTPUT = "var(--tk-chart-2)";

export const DATE_RANGES = [
  { value: 7, label: "7D" },
  { value: 14, label: "14D" },
  { value: 30, label: "30D" },
  { value: 90, label: "90D" },
];

// ─── Date Filter ───────────────────────────────────────────────────────────
export function DateFilter({ days, onChange }: { days: number; onChange: (v: number) => void }) {
  usePublicLanguage();
  return (
    <SegmentedControl<string>
      label={copy("Rentang waktu", "Time range")}
      value={String(days)}
      onChange={(v) => onChange(Number(v))}
      options={DATE_RANGES.map((r) => ({ value: String(r.value), label: r.label }))}
    />
  );
}

// ─── Overview: KPI strip + limits ──────────────────────────────────────────

/** A headline figure over its daily trend. */
function Trended({ value, trend }: { value: string; trend: number[] }) {
  usePublicLanguage();
  return (
    <>
      {value}
      {trend.some((v) => v > 0) && (
        <AsciiSparkline values={trend} className="mt-2 block text-[14px] font-normal leading-none tracking-normal text-link" />
      )}
    </>
  );
}

export function OverviewSection({ d, days }: { d: KeyUsageData; days: number }) {
  usePublicLanguage();
  // The filled window is for the sparklines only. Totals come from the days
  // the server returned, so a skewed browser clock cannot drop one.
  const daily = useMemo(() => fillDays(d.daily ?? [], days, Date.now(), emptyDay), [d.daily, days]);
  const t = useMemo(() => aggregate(d.daily ?? []), [d.daily]);
  const totalTokens = t.prompt + t.completion;
  const inputPct = totalTokens ? Math.round((t.prompt / totalTokens) * 100) : 0;
  const activeDays = (d.daily ?? []).filter((x) => x.requests > 0).length;
  const avgPerReq = t.requests ? Math.round(totalTokens / t.requests) : 0;
  // A lone all-time USD limit is the PAYG credit, already shown above this
  // section. With several limits the credit panel shows only the first, so
  // every one is listed.
  const allBudgets = d.budgets ?? [];
  const onlyCredit = allBudgets.length === 1 && allBudgets[0].period === "total" && !(allBudgets[0].limit_tokens > 0);
  const budgets = onlyCredit ? [] : allBudgets;
  const showCost = useShowCost();
  const monthCost = formatCostUSD(d.current_period.cost_usd ?? 0);

  return (
    <>
      <KpiGrid cols={showCost ? 4 : 3} label={copy("Ringkasan periode", "Period summary")}>
        <Kpi
          label={copy("Request", "Requests")}
          valueClassName={FIGURE}
          value={<Trended value={formatNumber(t.requests)} trend={daily.map((x) => x.requests)} />}
          hint={copy(`${avgPerReq ? formatTokens(avgPerReq) : 0} token / request · ${activeDays} hari aktif`, `${avgPerReq ? formatTokens(avgPerReq) : 0} tokens / req · ${activeDays} active day${activeDays === 1 ? "" : "s"}`)}
        />
        {showCost && (
          <Kpi
            label={copy("Total biaya", "Total cost")}
            valueClassName={FIGURE}
            value={<Trended value={formatCostUSD(t.cost)} trend={daily.map((x) => x.cost_usd ?? 0)} />}
            hint={copy(`${activeDays ? `~${formatCostUSD(t.cost / activeDays)} / hari` : "belum ada biaya"} · ${monthCost} bulan ini`, `${activeDays ? `~${formatCostUSD(t.cost / activeDays)} / day` : "no spend yet"} · ${monthCost} this month`)}
          />
        )}
        <Kpi
          label={copy("Token input", "Input tokens")}
          valueClassName={FIGURE}
          value={<Trended value={formatTokens(t.prompt)} trend={daily.map((x) => x.prompt_tokens)} />}
          hint={copy(`${inputPct}% dari token`, `${inputPct}% of tokens`)}
        />
        <Kpi
          label={copy("Token output", "Output tokens")}
          valueClassName={FIGURE}
          value={<Trended value={formatTokens(t.completion)} trend={daily.map((x) => x.completion_tokens)} />}
          hint={copy(`${totalTokens ? 100 - inputPct : 0}% dari token`, `${totalTokens ? 100 - inputPct : 0}% of tokens`)}
        />
      </KpiGrid>

      {budgets.length > 0 && (
        <PanelCard
          title={copy("Batas pemakaian", "Limits")}
          action={
            <Badge tone={budgets.some((b) => b.alert) ? "danger" : "neutral"}>
              {budgets.length} {copy("batas", "limit")}{budgets.length === 1 ? "" : "s"}
            </Badge>
          }
        >
          <div className="divide-y divide-line border-t border-line">
            {budgets.map((b, i) => (
              <div key={i} className="space-y-4 px-4 py-4 lg:px-6">
                <div className="flex items-center justify-between gap-3">
                  <p className="text-[13px] font-medium text-fg">
                    {b.period === "total" ? "All-time" : b.period.charAt(0).toUpperCase() + b.period.slice(1)} {copy("batas", "limit")}</p>
                  {b.alert && (
                    <Badge tone="danger">
                      <span className="inline-flex items-center gap-1"><AlertTriangle className="h-3 w-3" aria-hidden="true" /> {copy("Melebihi batas", "Exceeded")}</span>
                    </Badge>
                  )}
                </div>
                {b.limit_tokens > 0 && (
                  <BudgetProgress label={copy("Token", "Tokens")} used={b.tokens_used} limit={b.limit_tokens} pct={b.tokens_pct_used} alert={b.alert} remaining={b.tokens_remaining} format={formatTokens} />
                )}
                {showCost && b.limit_usd > 0 && (
                  <BudgetProgress label={copy("Biaya", "Spend")} used={b.spent_usd} limit={b.limit_usd} pct={b.usd_pct_used} alert={b.alert} remaining={b.usd_remaining} format={formatCostUSD} />
                )}
              </div>
            ))}
          </div>
        </PanelCard>
      )}
    </>
  );
}

// ─── Usage trend chart with metric toggle ─────────────────────────────────
export type Metric = "tokens" | "requests" | "cost";

const METRIC_LABEL: Record<Metric, string> = { tokens: "Tokens", requests: "Requests", cost: "Cost" };
const METRIC_FORMAT: Record<Metric, (value: number) => string> = {
  tokens: formatTokens,
  requests: formatNumber,
  cost: formatCostUSD,
};

const emptyDay = (date: string) => ({ date, requests: 0, prompt_tokens: 0, completion_tokens: 0, cost_usd: 0 });

export function TrendSection({ daily, days }: { daily: NonNullable<KeyUsageData["daily"]>; days: number }) {
  const language = usePublicLanguage();
  const [metric, setMetric] = useState<Metric>("tokens");
  const t = useMemo(() => aggregate(daily), [daily]);
  const showCost = useShowCost();
  const { labels, series } = useMemo(() => {
    const all = fillDays(daily, days, Date.now(), emptyDay);
    const bySeries: Record<Metric, ChartSeries[]> = {
      tokens: [
        { label: "Input", data: all.map((d) => d.prompt_tokens), color: C_INPUT },
        { label: "Output", data: all.map((d) => d.completion_tokens), color: C_OUTPUT },
      ],
      requests: [{ label: copy("Request", "Requests"), data: all.map((d) => d.requests), color: C_INPUT }],
      cost: [{ label: copy("Biaya", "Cost"), data: all.map((d) => d.cost_usd ?? 0), color: C_INPUT }],
    };
    return { labels: all.map((d) => d.date.slice(5)), series: bySeries[metric] };
  }, [daily, days, metric, language]);

  const headline =
    metric === "tokens" ? formatTokens(t.prompt + t.completion) + copy(" token", " tokens")
      : metric === "requests" ? formatNumber(t.requests) + copy(" request", " requests")
        : formatCostUSD(t.cost);

  return (
    <PanelCard
      title={copy("Tren pemakaian", "Usage trend")}
      action={
        <SegmentedControl<Metric>
          label={copy("Metrik grafik", "Chart metric")}
          value={metric}
          onChange={setMetric}
          options={[
            { value: "tokens", label: copy("Token", "Tokens") },
            { value: "requests", label: copy("Request", "Requests") },
            ...(showCost ? [{ value: "cost" as const, label: copy("Biaya", "Cost") }] : []),
          ]}
        />
      }
    >
      <div className={BODY}>
        <div className="mb-5">
          <p className="text-[12px] text-fg-muted">{days}{copy(" hari terakhir", "-day total")}</p>
          <p className="mt-0.5 tk-display text-[22px] tabular-nums text-fg">{headline}</p>
        </div>
        {/* The key draws the chart again for another metric or range. */}
        <AsciiAreaChart
          key={`${metric}-${days}`}
          label={copy(`${(metric === "tokens" ? "Token" : metric === "requests" ? "Request" : "Biaya")} per hari, ${days} hari terakhir`, `${METRIC_LABEL[metric]} per day, last ${days} days`)}
          labels={labels}
          series={series}
          format={METRIC_FORMAT[metric]}
        />
      </div>
    </PanelCard>
  );
}

// Dashboard table chrome, shared by every portal table.
// Its first and last columns line up with the titles around it.
const EDGES = "px-4 lg:first:pl-6 lg:last:pr-6";
export const THEAD = "border-y border-line text-[12px] text-fg-muted";
export const TH = `${EDGES} py-2.5 font-medium whitespace-nowrap`;
export const TD = `${EDGES} py-3`;

/**
 * Previous / Next under a cursor-paged table. It looks like TablePagination,
 * but a cursor list has no total, so it shows the page number only.
 */
export function CursorPagination({ page, hasNext, onPrev, onNext, label }: {
  page: number;
  hasNext: boolean;
  onPrev: () => void;
  onNext: () => void;
  label: string;
}) {
  usePublicLanguage();
  if (page <= 1 && !hasNext) return null;
  const btn =
    "inline-flex h-9 items-center justify-center rounded-lg border border-transparent px-3 font-medium text-fg-muted transition-colors hover:border-line hover:bg-surface hover:text-fg focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500 disabled:cursor-not-allowed disabled:opacity-40";
  return (
    <nav aria-label={label} className="flex items-center justify-between gap-2 border-t border-line bg-subtle px-4 py-2.5 text-xs lg:px-6">
      <span className="font-medium tabular-nums text-fg-muted" aria-live="polite" aria-atomic="true">{copy("Halaman ", "Page ")}{page}</span>
      <div className="flex items-center gap-1">
        <button type="button" disabled={page <= 1} onClick={onPrev} className={btn}>{copy("Sebelumnya", "Previous")}</button>
        <button type="button" disabled={!hasNext} onClick={onNext} className={btn}>{copy("Berikutnya", "Next")}</button>
      </div>
    </nav>
  );
}

// ─── Recent Requests table ─────────────────────────────────────────────────
export function RecentRequestsSection({ recent, showProvider = true, showFamily = false, action }: {
  recent: PortalRecentRequest[];
  /** False hides who served each request; icons then show the model's maker. */
  showProvider?: boolean;
  /** Token keys: a column naming the family each request drew on. */
  showFamily?: boolean;
  action?: ReactNode;
}) {
  usePublicLanguage();
  const { page, pages, paged, setPage, total } = useClientPagination(recent, 15);
  const showCost = useShowCost();

  return (
    <PanelCard
      title={copy("Riwayat request", "Request log")}
      count={recent.length}
      action={action}
      footer={
        <TablePagination page={page} pages={pages} total={total} onPage={setPage} label={copy("Halaman riwayat request", "Request log pages")} />
      }
    >
      <div className="overflow-x-auto">
        <table className={`w-full text-[13px] ${showProvider ? "min-w-[860px]" : "min-w-[640px]"}`}>
          <thead className={THEAD}>
            <tr>
              <th scope="col" className={`${TH} text-left`}>Model</th>
              <th scope="col" className={`${TH} text-right`}>
                <span className="inline-flex items-center justify-end gap-1">
                  <ArrowDownRight className="h-3 w-3 text-[var(--tk-chart-1)]" aria-hidden="true" /> {copy("Input", "In")}</span>
              </th>
              <th scope="col" className={`${TH} text-right`}>
                <span className="inline-flex items-center justify-end gap-1">
                  <ArrowUpRight className="h-3 w-3 text-[var(--tk-chart-2)]" aria-hidden="true" /> {copy("Output", "Out")}</span>
              </th>
              {showFamily && <th scope="col" className={`${TH} text-left`}>{copy("Keluarga model", "Family")}</th>}
              {showProvider && <th scope="col" className={`${TH} text-left`}>{copy("Penyedia", "Provider")}</th>}
              {showCost && <th scope="col" className={`${TH} text-right`}>{copy("Biaya", "Cost")}</th>}
              {showCost && <th scope="col" className={`${TH} text-right`}>{copy("Diskon", "Discount")}</th>}
              <th scope="col" className={`${TH} text-right`}>{copy("Latensi", "Latency")}</th>
              <th scope="col" className={`${TH} text-right`}>{copy("Tanggal", "Date")}</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-line">
            {paged.map((r) => {
              return (
                <tr key={r.id} className="transition-colors hover:bg-hover">
                  <td className={TD}>
                    <div className="flex items-center gap-2.5">
                      <ProviderIcon provider={showProvider ? r.provider : vendorOf({ name: r.model }).id} className="h-7 w-7" />
                      <span className="truncate font-mono text-[12.5px] text-fg">{r.model}</span>
                    </div>
                  </td>
                  {(r.image_count ?? 0) > 0 ? (
                    <td colSpan={2} className={`${TD} text-right tabular-nums text-fg`}>{r.image_count} {copy("gambar", "images")}</td>
                  ) : (
                    <>
                      <td className={`${TD} text-right font-mono text-[12.5px] tabular-nums text-fg`}>{formatTokens(r.prompt_tokens)}</td>
                      <td className={`${TD} text-right font-mono text-[12.5px] tabular-nums text-fg`}>{formatTokens(r.completion_tokens)}</td>
                    </>
                  )}
                  {showFamily && <td className={`${TD} whitespace-nowrap text-fg`}>{r.family || "-"}</td>}
                  {showProvider && (
                    <td className={`${TD} max-w-48 truncate text-fg`} title={r.provider_name || r.provider}>
                      {r.provider_name || r.provider}
                    </td>
                  )}
                  {showCost && <td className={`${TD} text-right tabular-nums text-fg`}>{formatCostUSD(r.cost_usd ?? 0)}</td>}
                  {showCost && (
                  <td className={`${TD} text-right tabular-nums`}>
                    {r.cost_usd === 0 && r.prompt_tokens + r.completion_tokens > 0 ? (
                      <span className="font-medium text-ok" title={copy("Biaya di bawah $0.000001, tidak ditagih", "Cost below $0.000001, nothing billed")}>
                        {copy("Gratis", "Free")}<span className="sr-only">{copy(": biaya di bawah $0.000001, tidak ditagih", ": cost below $0.000001, nothing billed")}</span>
                      </span>
                    ) : r.discount_pct == null ? (
                      <span className="text-fg-muted">{copy("tidak tersedia", "n/a")}</span>
                    ) : r.discount_pct > 0 ? (
                      <span className="font-medium text-ok">{r.discount_pct}{copy("% diskon", "% off")}</span>
                    ) : (
                      <span className="text-fg-muted">{copy("Tidak ada", "None")}</span>
                    )}
                  </td>
                  )}
                  <td className={`${TD} text-right tabular-nums text-fg-muted`}>
                    {r.latency_ms > 0 ? `${r.latency_ms}ms` : r.cache_hit ? "cache" : "-"}
                  </td>
                  <td className={`${TD} whitespace-nowrap text-right`}>
                    <div className="flex flex-col items-end leading-tight">
                      <span className="tabular-nums text-fg">{formatDateTime(r.created_at)}</span>
                      <span className="text-[11.5px] tabular-nums text-fg-faint">{relTime(r.created_at)} {copy("lalu", "ago")}</span>
                    </div>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </PanelCard>
  );
}

// ─── Token composition donut + activity highlights ────────────────────────
export function InsightsSection({ d }: { d: KeyUsageData }) {
  usePublicLanguage();
  const daily = d.daily ?? [];
  const t = aggregate(daily);
  const totalTokens = t.prompt + t.completion;
  const busiest = daily.reduce<null | NonNullable<KeyUsageData["daily"]>[number]>(
    (max, dp) => (dp.requests > (max?.requests ?? -1) ? dp : max), null,
  );
  const avgPerReq = t.requests ? Math.round(totalTokens / t.requests) : 0;
  const showCost = useShowCost();
  const monthTokens = (d.current_period?.prompt_tokens ?? 0) + (d.current_period?.completion_tokens ?? 0);
  const composition = useMemo(
    () => [
      { label: "Input", value: t.prompt, color: C_INPUT },
      { label: "Output", value: t.completion, color: C_OUTPUT },
    ],
    [t.prompt, t.completion],
  );

  return (
    <div className="tk-split lg:grid-cols-2">
      <PanelCard title={copy("Komposisi token", "Token composition")}>
        <div className={BODY}>
          {totalTokens > 0 ? (
            <AsciiPieChart label={copy("Komposisi token", "Token composition")} unit={copy("token", "tokens")} data={composition} format={formatTokens} />
          ) : (
            <p className="text-[14px] text-fg-muted">{copy("Belum ada pemakaian token.", "No token usage recorded yet.")}</p>
          )}
        </div>
      </PanelCard>

      <PanelCard title={copy("Ringkasan", "Highlights")}>
        <dl className="grid grid-cols-2 gap-px border-t border-line bg-line">
          <Highlight label={copy("Hari tersibuk", "Busiest day")} value={busiest && busiest.requests > 0 ? busiest.date.slice(5) : "-"} sub={busiest && busiest.requests > 0 ? copy(`${formatNumber(busiest.requests)} request`, `${formatNumber(busiest.requests)} requests`) : copy("belum ada aktivitas", "no activity")} />
          <Highlight label={copy("Model digunakan", "Models used")} value={String(d.models?.length ?? 0)} sub="in period" />
          <Highlight label={copy("Rata-rata / request", "Avg / request")} value={formatTokens(avgPerReq)} sub={copy("token", "tokens")} />
          <Highlight
            label={copy("Bulan ini", "This month")}
            value={showCost ? formatCostUSD(d.current_period.cost_usd ?? 0) : formatTokens(monthTokens)}
            sub={showCost ? copy(`${formatNumber(d.current_period.total_requests)} request`, `${formatNumber(d.current_period.total_requests)} requests`) : copy(`token · ${formatNumber(d.current_period.total_requests)} request`, `tokens · ${formatNumber(d.current_period.total_requests)} requests`)}
          />
        </dl>
      </PanelCard>
    </div>
  );
}

// ─── Per-model breakdown ──────────────────────────────────────────────────
export function ModelSection({ models, showProvider = true }: {
  models: NonNullable<KeyUsageData["models"]>;
  /** False for token packages, whose reports never name the provider. */
  showProvider?: boolean;
}) {
  usePublicLanguage();
  const showCost = useShowCost();
  const sorted = useMemo(() => [...models].sort((a, b) => b.total_requests - a.total_requests), [models]);
  const totals = useMemo(() => sorted.reduce(
    (acc, m) => ({
      requests: acc.requests + m.total_requests,
      prompt: acc.prompt + m.prompt_tokens,
      completion: acc.completion + m.completion_tokens,
      cost: acc.cost + (m.cost_usd ?? 0),
    }),
    { requests: 0, prompt: 0, completion: 0, cost: 0 },
  ), [sorted]);

  return (
    <PanelCard title={copy("Rincian per model", "Model breakdown")} count={sorted.length}>
      <div className="overflow-x-auto">
        <table className="w-full min-w-[720px] text-[13px]">
          <thead className={THEAD}>
            <tr>
              <th scope="col" className={`${TH} text-left`}>Model</th>
              <th scope="col" className={`${TH} w-[26%] text-left`}>{copy("Request", "Requests")}</th>
              <th scope="col" className={`${TH} text-right`}>Input</th>
              <th scope="col" className={`${TH} text-right`}>Output</th>
              <th scope="col" className={`${TH} text-right`}>{copy("Rata-rata / request", "Avg / req")}</th>
              {showCost && <th scope="col" className={`${TH} text-right`}>{copy("Biaya", "Cost")}</th>}
            </tr>
          </thead>
          <tbody className="divide-y divide-line">
            {sorted.map((m, i) => {
              const share = totals.requests ? (m.total_requests / totals.requests) * 100 : 0;
              const avg = m.total_requests ? Math.round((m.prompt_tokens + m.completion_tokens) / m.total_requests) : 0;
              return (
                <tr key={i} className="transition-colors hover:bg-hover">
                  <td className={TD}>
                    <div className="flex items-center gap-2.5">
                      {showProvider && <ProviderIcon provider={m.provider} className="h-7 w-7" />}
                      <span className="truncate font-mono text-[12.5px] text-fg">{m.model}</span>
                      {i === 0 && totals.requests > 0 && <Badge tone="accent" title={copy("Model paling banyak digunakan", "Most used model")}>{copy("Teratas", "Top")}</Badge>}
                    </div>
                  </td>
                  <td className={TD}>
                    <div className="flex items-center gap-3">
                      <span className="w-12 font-medium tabular-nums text-fg">{formatNumber(m.total_requests)}</span>
                      <AsciiBar pct={share} className="min-w-[48px] flex-1" />
                      <span className="w-9 text-right text-[12px] tabular-nums text-fg-muted">{share.toFixed(0)}%</span>
                    </div>
                  </td>
                  <td className={`${TD} text-right font-mono text-[12.5px] tabular-nums text-fg-muted`}>{formatTokens(m.prompt_tokens)}</td>
                  <td className={`${TD} text-right font-mono text-[12.5px] tabular-nums text-fg-muted`}>{formatTokens(m.completion_tokens)}</td>
                  <td className={`${TD} text-right font-mono text-[12.5px] tabular-nums text-fg-muted`}>{formatTokens(avg)}</td>
                  {showCost && <td className={`${TD} text-right font-semibold tabular-nums ${(m.cost_usd ?? 0) > 0 ? "text-fg" : "text-fg-muted"}`}>{formatCostUSD(m.cost_usd ?? 0)}</td>}
                </tr>
              );
            })}
          </tbody>
          {sorted.length > 1 && (
            <tfoot className="border-t border-line">
              <tr>
                <td className={`${TD} font-medium text-fg`}>{copy("Total · ", "Total · ")}{sorted.length} {copy("model", "models")}</td>
                <td className={`${TD} font-medium tabular-nums text-fg`}>{formatNumber(totals.requests)}</td>
                <td className={`${TD} text-right font-mono text-[12.5px] tabular-nums text-fg-muted`}>{formatTokens(totals.prompt)}</td>
                <td className={`${TD} text-right font-mono text-[12.5px] tabular-nums text-fg-muted`}>{formatTokens(totals.completion)}</td>
                <td className={TD} />
                {showCost && <td className={`${TD} text-right font-semibold tabular-nums text-fg`}>{formatCostUSD(totals.cost)}</td>}
              </tr>
            </tfoot>
          )}
        </table>
      </div>
    </PanelCard>
  );
}

// ─── Small presentational helpers ─────────────────────────────────────────

export function CopyButton({ value, label = copy("Salin", "Copy") }: { value: string; label?: string }) {
  usePublicLanguage();
  const [copied, setCopied] = useState(false);
  const copyValue = async () => {
    try {
      await navigator.clipboard.writeText(value);
      setCopied(true);
      setTimeout(() => setCopied(false), 1500);
    } catch {
      // clipboard unavailable
    }
  };
  return (
    <button
      type="button"
      onClick={copyValue}
      className="flex h-8 w-8 shrink-0 items-center justify-center rounded-md text-fg-muted transition-colors hover:bg-hover hover:text-fg focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500"
      title={copied ? copy("Tersalin", "Copied") : label}
      aria-label={copied ? copy("Tersalin", "Copied") : label}
    >
      {copied ? <Check className="h-4 w-4 text-ok" aria-hidden="true" /> : <Copy className="h-4 w-4" aria-hidden="true" />}
    </button>
  );
}

export function BudgetProgress({ label, used, limit, pct, alert, remaining, format }: {
  label: string; used: number; limit: number; pct: number; alert: boolean; remaining: number; format: (v: number) => string;
}) {
  usePublicLanguage();
  if (limit <= 0) return null;
  const safePct = Math.min(Math.max(pct, 0), 100);
  const isWarning = safePct > 80 && !alert;
  const barColor = alert ? "text-bad" : isWarning ? "text-warn" : "text-link";
  return (
    <div>
      <div className="mb-1.5 flex items-baseline justify-between gap-3 text-[13px]">
        <span className="text-fg-muted">{label}</span>
        <span className="tabular-nums">
          <span className="font-semibold text-fg">{format(used)}</span>
          <span className="text-fg-muted"> {copy("dari ", "of ")}{format(limit)}</span>
        </span>
      </div>
      <div
        role="progressbar"
        aria-label={copy(`${label} terpakai`, `${label} used`)}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={Math.round(safePct)}
      >
        <AsciiBar pct={safePct} color={barColor} />
      </div>
      <div className="mt-1.5 flex items-center justify-between text-[12px] tabular-nums text-fg-muted">
        <span>{safePct.toFixed(1)}{copy("% terpakai", "% used")}</span>
        <span>{format(remaining)} {copy("tersisa", "left")}</span>
      </div>
    </div>
  );
}

export function Highlight({ label, value, sub }: { label: string; value: string; sub: string }) {
  usePublicLanguage();
  return (
    <div className="bg-surface px-4 py-3.5 lg:px-6">
      <dt className="text-[12px] font-medium text-fg-muted">{label}</dt>
      <dd className="mt-0.5 tk-display text-[18px] tabular-nums text-fg">{value}</dd>
      <dd className="mt-0.5 text-[12px] text-fg-faint">{sub}</dd>
    </div>
  );
}

export function ProviderIcon({ provider, className }: { provider: string; className?: string }) {
  usePublicLanguage();
  const [errored, setErrored] = useState(false);
  const sizeClass = className || "h-9 w-9";
  if (errored) {
    return (
      <div className={`flex shrink-0 items-center justify-center rounded-lg border border-line bg-subtle font-mono text-[10.5px] font-medium uppercase text-fg-muted ${sizeClass}`}>
        {provider ? provider.slice(0, 2) : "-"}
      </div>
    );
  }
  return (
    <div className={`flex shrink-0 items-center justify-center rounded-lg border border-line bg-surface p-1 ${sizeClass}`}>
      <img src={`/providers/${provider}.png`} alt="" onError={() => setErrored(true)} className="h-full w-full object-contain" />
    </div>
  );
}

// ─── Utilities ────────────────────────────────────────────────────────────

export function aggregate(daily: NonNullable<KeyUsageData["daily"]>) {
  return daily.reduce(
    (acc, dp) => ({
      requests: acc.requests + dp.requests,
      prompt: acc.prompt + dp.prompt_tokens,
      completion: acc.completion + dp.completion_tokens,
      cost: acc.cost + (dp.cost_usd ?? 0),
    }),
    { requests: 0, prompt: 0, completion: 0, cost: 0 },
  );
}

export function formatTokens(n: number): string {
  if (n >= 1_000_000_000) return `${(n / 1_000_000_000).toFixed(1)}B`;
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}K`;
  return n.toLocaleString(copy("id-ID", "en-US"));
}

export function formatNumber(n: number): string {
  return Math.round(n).toLocaleString(copy("id-ID", "en-US"));
}

export function relativeTime(ts: number): string {
  const s = Math.max(0, Math.floor((Date.now() - ts) / 1000));
  if (s < 10) return copy("baru saja", "just now");
  if (s < 60) return copy(`${s} detik`, `${s}s ago`);
  const m = Math.floor(s / 60);
  if (m < 60) return copy(`${m} menit`, `${m}m ago`);
  return copy(`${Math.floor(m / 60)} jam`, `${Math.floor(m / 60)}h ago`);
}

export function relTime(iso: string): string {
  const t = new Date(iso).getTime();
  if (Number.isNaN(t)) return "-";
  const diff = Date.now() - t;
  const s = Math.floor(diff / 1000);
  if (s < 60) return copy(` ${s} detik`.trim(), `${s}s`);
  const m = Math.floor(s / 60);
  if (m < 60) return copy(`${m} menit`, `${m}m`);
  const h = Math.floor(m / 60);
  if (h < 24) return copy(`${h} jam`, `${h}h`);
  return copy(`${Math.floor(h / 24)} hari`, `${Math.floor(h / 24)}d`);
}

export function formatDateTime(iso: string): string {
  const t = new Date(iso);
  if (Number.isNaN(t.getTime())) return "-";
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${t.getFullYear()}-${pad(t.getMonth() + 1)}-${pad(t.getDate())} ${pad(t.getHours())}:${pad(t.getMinutes())}`;
}
