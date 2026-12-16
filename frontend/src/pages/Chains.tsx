import { useEffect, useLayoutEffect, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type MouseEvent, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate } from "react-router-dom";
import { AlertTriangle, Ban, ChevronDown, Copy, Eye, EyeOff, MoreHorizontal, Pencil, Plus, Power, PowerOff, RotateCcw, Search, Trash2, X } from "lucide-react";
import { cn } from "@/lib/utils";
import { api, type Chain, type HealthChainRow, type Provider } from "../lib/api";
import { dashboard } from "../lib/dashboardRoutes";
import { PageHeader } from "../components/Layout";
import { useToast } from "../components/Toast";
import { Badge, Button, EmptyState, ErrorBanner, Select, Skeleton } from "../components/ui";
import { ICONS } from "../lib/icons";
import { useConfirm } from "../components/ui/confirm-dialog";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuSeparator, DropdownMenuTrigger } from "../components/ui/dropdown-menu";
import { ChainRoutePreview } from "../components/chains/ChainRoutePreview";
import { strategyIcon, strategyLabel } from "../components/chains/chainUtils";
import { fmtRate } from "../components/ModelCatalog";
import { chainVendor } from "../lib/chainVendor";

// Editing opens in a new tab so the list, its filters and scroll stay put.
const editPath = (chain: Pick<Chain, "id">) => dashboard(`/chains/${chain.id}/edit`);
const openEditor = (chain: Pick<Chain, "id">) => { window.open(editPath(chain), "_blank", "noopener"); };


type StrategyFilter = "all" | "priority" | "round_robin" | "latency" | "cost";
type HealthFilter = "all" | "healthy" | "degraded" | "unhealthy" | "unknown";

const STRATEGY_FILTERS: { value: StrategyFilter; label: string }[] = [
  { value: "all", label: "All" },
  { value: "priority", label: "Priority" },
  { value: "round_robin", label: "Round robin" },
  { value: "latency", label: "Latency" },
  { value: "cost", label: "Cost" },
];

const HEALTH_FILTERS: { value: HealthFilter; label: string }[] = [
  { value: "all", label: "Any health" },
  { value: "healthy", label: "Healthy" },
  { value: "degraded", label: "Degraded" },
  { value: "unhealthy", label: "Unhealthy" },
  { value: "unknown", label: "Unknown" },
];

const matchesStrategyFilter = (chain: Chain, strategy: StrategyFilter) =>
  strategy === "all" || chain.strategy === strategy || (strategy === "round_robin" && chain.strategy === "round-robin");

type BulkAction = "sold_out" | "on_sale" | "maintenance" | "enable" | "hide" | "show";

type BulkActionSpec = {
  label: string;
  icon: typeof Ban;
  // Only chains that would actually change are sent.
  needs: (chain: Chain) => boolean;
  patch: { disabled?: boolean; maintenance?: boolean; hidden?: boolean };
  confirm?: { title: (count: number) => string; description: ReactNode; confirmLabel: string };
  done: string;
};

const BULK_ACTIONS: Record<BulkAction, BulkActionSpec> = {
  sold_out: {
    label: "Mark sold out",
    icon: Ban,
    needs: (chain) => !chain.disabled,
    patch: { disabled: true },
    confirm: {
      title: (count) => `Mark ${count} chain${count === 1 ? "" : "s"} sold out?`,
      description: "The catalog shows them as sold out and calls to them are refused right away. You can put them back on sale from this bar or the row menu.",
      confirmLabel: "Mark sold out",
    },
    done: "marked sold out",
  },
  on_sale: {
    label: "Put back on sale",
    icon: RotateCcw,
    needs: (chain) => Boolean(chain.disabled),
    patch: { disabled: false },
    done: "back on sale",
  },
  maintenance: {
    label: "Disable for maintenance",
    icon: PowerOff,
    needs: (chain) => !chain.maintenance,
    patch: { maintenance: true },
    confirm: {
      title: (count) => `Disable ${count} chain${count === 1 ? "" : "s"} for maintenance?`,
      description: "Calls to them are refused right away with a temporarily disabled error, and they are left out of the portal, landing page and catalog. You can enable them again from this bar or the row menu.",
      confirmLabel: "Disable chains",
    },
    done: "disabled for maintenance",
  },
  enable: {
    label: "Enable",
    icon: Power,
    needs: (chain) => Boolean(chain.maintenance),
    patch: { maintenance: false },
    done: "enabled",
  },
  hide: {
    label: "Hide from portal and catalog",
    icon: EyeOff,
    needs: (chain) => !chain.hidden,
    patch: { hidden: true },
    done: "hidden from the portal and catalog",
  },
  show: {
    label: "Show in portal and catalog",
    icon: Eye,
    needs: (chain) => Boolean(chain.hidden),
    patch: { hidden: false },
    done: "shown in the portal and catalog",
  },
};

const BULK_ORDER: BulkAction[] = ["sold_out", "on_sale", "maintenance", "enable", "hide", "show"];

// Requests go out a few at a time so a large selection doesn't flood the API.
const BULK_CONCURRENCY = 5;

const checkboxClass = "h-4 w-4 cursor-pointer rounded border-input accent-accent-500";

// SelectBox pads the native checkbox to a 24×24 target (WCAG 2.5.8).
function SelectBox({ checked, indeterminate = false, onChange, label, className }: { checked: boolean; indeterminate?: boolean; onChange: () => void; label: string; className?: string }) {
  return (
    <label className={cn("inline-flex h-6 w-6 shrink-0 cursor-pointer items-center justify-center rounded", className)} onClick={(event) => event.stopPropagation()}>
      <input
        type="checkbox"
        checked={checked}
        ref={(node) => { if (node) node.indeterminate = indeterminate; }}
        onChange={onChange}
        aria-label={label}
        className={checkboxClass}
      />
    </label>
  );
}

const statusDot = (status?: HealthChainRow["status"]) => {
  switch (status) {
    case "healthy": return "bg-ok";
    case "degraded": return "bg-warn";
    case "unhealthy": return "bg-bad";
    default: return "bg-fg-faint";
  }
};

const statusText = (status?: HealthChainRow["status"]) => {
  switch (status) {
    case "degraded": return "text-warn";
    case "unhealthy": return "text-bad";
    case "healthy": return "text-fg";
    default: return "text-fg-muted";
  }
};

const statusLabel = (status?: HealthChainRow["status"]) =>
  status ? status.charAt(0).toUpperCase() + status.slice(1) : "No data";

// NoValue marks a cell with nothing to show, in words rather than a dash so
// "no data" never reads as zero.
function NoValue({ children }: { children: ReactNode }) {
  return <span className="text-[12px] text-fg-faint">{children}</span>;
}

// FilterGroup is a compact segmented radiogroup with roving focus: Tab enters
// the selected option, arrow keys move and select.
function FilterGroup<T extends string>({ label, labelledBy, value, onChange, options }: {
  label?: string;
  labelledBy?: string;
  value: T;
  onChange: (next: T) => void;
  options: { value: T; label: string; count?: number; dot?: string }[];
}) {
  const onKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if (!["ArrowRight", "ArrowDown", "ArrowLeft", "ArrowUp", "Home", "End"].includes(event.key)) return;
    event.preventDefault();
    const index = options.findIndex((option) => option.value === value);
    const next = event.key === "Home" ? 0
      : event.key === "End" ? options.length - 1
        : event.key === "ArrowRight" || event.key === "ArrowDown" ? (index + 1) % options.length
          : (index - 1 + options.length) % options.length;
    onChange(options[next].value);
    event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="radio"]')[next]?.focus();
  };
  return (
    // Below sm the group is one horizontally scrollable row that bleeds to the
    // page edges instead of wrapping into a tall block.
    <div className="-mx-4 min-w-0 overflow-x-auto px-4 [scrollbar-width:none] sm:mx-0 sm:overflow-visible sm:px-0">
      <div role="radiogroup" aria-label={label} aria-labelledby={labelledBy} onKeyDown={onKeyDown} className="inline-flex flex-nowrap rounded-xl border border-line bg-subtle p-0.5 sm:max-w-full sm:flex-wrap">
        {options.map((option) => {
          const active = option.value === value;
          return (
            <button
              key={option.value}
              type="button"
              role="radio"
              aria-checked={active}
              tabIndex={active ? 0 : -1}
              onClick={() => onChange(option.value)}
              className={cn(
                "inline-flex h-11 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-lg px-3 text-[12.5px] font-medium sm:h-8 sm:px-2.5 transition-colors focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500",
                active ? "bg-surface text-fg ring-1 ring-line-strong" : "text-fg-muted hover:text-fg",
              )}
            >
              {option.dot && <span className={cn("h-1.5 w-1.5 rounded-full", option.dot)} aria-hidden="true" />}
              {option.label}
              {option.count !== undefined && (
                <span className="tabular-nums text-fg-muted">
                  <span className="sr-only">, </span>{option.count}
                </span>
              )}
            </button>
          );
        })}
      </div>
    </div>
  );
}

const vendorTabClass = (active: boolean) => cn(
  "-mb-px inline-flex min-h-11 shrink-0 items-center gap-1.5 whitespace-nowrap border-b-2 px-3 text-[13px] font-medium transition-colors",
  "focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-accent-500",
  active ? "border-tone text-fg" : "border-transparent text-fg-muted hover:text-fg",
);

function VendorCount({ count, active }: { count: number; active: boolean }) {
  return (
    <span className={cn("rounded-md px-1.5 text-[12px] tabular-nums", active ? "bg-tone-soft text-tone" : "bg-subtle text-fg-muted")}>
      <span className="sr-only">, </span>{count}
    </span>
  );
}

// VendorTabs filters the table by model vendor. The tabs that fit stay in one
// row; the rest go into a More menu, which names the vendor when the active
// one is inside it. The tabs are a radiogroup: every option shows the same
// table, only filtered.
function VendorTabs({ value, onChange, options }: {
  value: string;
  onChange: (next: string) => void;
  options: { id: string; name: string; count: number }[];
}) {
  const rowRef = useRef<HTMLDivElement>(null);
  const measureRef = useRef<HTMLDivElement>(null);
  const [fit, setFit] = useState(options.length);
  const activeIndex = options.findIndex((option) => option.id === value);

  // The hidden measuring row holds every tab plus the widest More label, so
  // the visible row can be cut without rendering it twice.
  useLayoutEffect(() => {
    const row = rowRef.current;
    const measure = measureRef.current;
    if (!row || !measure) return;
    const compute = () => {
      const items = [...measure.children] as HTMLElement[];
      const widths = items.slice(0, options.length).map((item) => item.offsetWidth);
      const plainMore = items[options.length]?.offsetWidth ?? 0;
      const activeMore = items[options.length + 1]?.offsetWidth ?? plainMore;
      const styles = getComputedStyle(row);
      const room = row.clientWidth - parseFloat(styles.paddingLeft) - parseFloat(styles.paddingRight);
      const total = widths.reduce((sum, width) => sum + width, 0);
      if (total <= room) { setFit(options.length); return; }
      const fitWith = (moreWidth: number) => {
        let used = moreWidth;
        let count = 0;
        while (count < widths.length && used + widths[count] <= room) { used += widths[count]; count += 1; }
        return Math.max(1, count);
      };
      // The More tab is wider when it carries the active vendor's name.
      const plainFit = fitWith(plainMore);
      setFit(activeIndex >= plainFit ? fitWith(activeMore) : plainFit);
    };
    compute();
    const observer = new ResizeObserver(compute);
    observer.observe(row);
    return () => observer.disconnect();
  }, [options, activeIndex]);

  const visible = options.slice(0, fit);
  const hidden = options.slice(fit);
  const activeHidden = activeIndex >= fit;
  const activeOption = options[activeIndex];

  const onKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if (!["ArrowRight", "ArrowLeft", "Home", "End"].includes(event.key)) return;
    event.preventDefault();
    const current = Math.max(0, visible.findIndex((option) => option.id === value));
    const next = event.key === "Home" ? 0
      : event.key === "End" ? visible.length - 1
        : event.key === "ArrowRight" ? (current + 1) % visible.length
          : (current - 1 + visible.length) % visible.length;
    onChange(visible[next].id);
    event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="radio"]')[next]?.focus();
  };

  return (
    <div className="relative">
      <div ref={measureRef} aria-hidden="true" className="pointer-events-none invisible absolute left-0 top-0 flex h-0 overflow-hidden">
        {options.map((option) => (
          <span key={option.id} className={vendorTabClass(false)}>{option.name}<VendorCount count={option.count} active={false} /></span>
        ))}
        <span className={vendorTabClass(false)}>More<VendorCount count={options.length} active={false} /><ChevronDown className="h-4 w-4" /></span>
        <span className={vendorTabClass(true)}>More: {activeOption?.name}<VendorCount count={activeOption?.count ?? 0} active /><ChevronDown className="h-4 w-4" /></span>
      </div>
      <div ref={rowRef} className="flex items-stretch border-b border-line px-2">
        <div role="radiogroup" aria-label="Model vendor" onKeyDown={onKeyDown} className="flex min-w-0">
          {visible.map((option, index) => {
            const active = option.id === value;
            return (
              <button
                key={option.id}
                type="button"
                role="radio"
                aria-checked={active}
                tabIndex={active || (activeHidden && index === 0) ? 0 : -1}
                onClick={() => onChange(option.id)}
                className={vendorTabClass(active)}
              >
                {option.name}
                <VendorCount count={option.count} active={active} />
              </button>
            );
          })}
        </div>
        {hidden.length > 0 && (
          <DropdownMenu>
            <DropdownMenuTrigger
              aria-label={activeHidden && activeOption ? `More vendors, ${activeOption.name} selected` : `More vendors, ${hidden.length} more`}
              className={vendorTabClass(activeHidden)}
            >
              {activeHidden && activeOption ? <>More: {activeOption.name}<VendorCount count={activeOption.count} active /></> : <>More<VendorCount count={hidden.length} active={false} /></>}
              <ChevronDown className="h-4 w-4 shrink-0" strokeWidth={1.75} aria-hidden="true" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="max-h-[60vh] overflow-y-auto">
              <DropdownMenuRadioGroup value={value} onValueChange={onChange}>
                {hidden.map((option) => (
                  <DropdownMenuRadioItem key={option.id} value={option.id}>
                    <span className="flex-1">{option.name}</span>
                    <span className="pl-4 tabular-nums text-fg-muted">{option.count}</span>
                  </DropdownMenuRadioItem>
                ))}
              </DropdownMenuRadioGroup>
            </DropdownMenuContent>
          </DropdownMenu>
        )}
      </div>
    </div>
  );
}

function ChainListSkeleton() {
  return (
    <div className="space-y-4" aria-busy="true" aria-label="Loading chains">
      <div className="space-y-3 rounded-2xl border border-line bg-surface p-4">
        <div className="grid gap-3 md:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
          <Skeleton className="h-9 w-full" />
          <Skeleton className="h-9 w-full" />
        </div>
        <Skeleton className="h-8 w-full max-w-xl" />
      </div>
      <div className="overflow-hidden rounded-2xl border border-line bg-surface shadow-[var(--shadow-card)]">
        <div className="flex gap-4 border-b border-line px-4 py-3">{[0, 1, 2, 3, 4].map((index) => <Skeleton key={index} className="h-5 w-20" />)}</div>
        <div className="h-12 border-b border-line" />
        <div className="h-14 border-b border-line bg-subtle" />
        <div className="divide-y divide-line">
          {[0, 1, 2, 3, 4].map((index) => (
            <div key={index} className="flex items-center gap-6 px-4 py-3.5">
              <div className="w-52 space-y-1.5"><Skeleton className="h-3.5 w-36" /><Skeleton className="h-3 w-20" /></div>
              <div className="w-40 space-y-1.5"><Skeleton className="h-3 w-24" /><Skeleton className="h-5 w-32 rounded-md" /></div>
              <Skeleton className="h-3.5 w-64" />
              <Skeleton className="ml-auto h-3.5 w-24" />
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}

type ChainRowProps = {
  chain: Chain;
  providers: Provider[];
  health?: HealthChainRow;
  vendor?: string;
  selected: boolean;
  onSelect: () => void;
  onOpen: () => void;
  onCopy: () => void;
  onDelete: () => void;
  onToggleSale: () => void;
  onToggleMaintenance: () => void;
  onToggleHidden: () => void;
};

// ChainActionsMenu is the row menu shared by the desktop table row and the
// mobile card, so both expose exactly the same actions.
function ChainActionsMenu({ chain, onOpen, onCopy, onDelete, onToggleSale, onToggleMaintenance, onToggleHidden, className }: Pick<ChainRowProps, "chain" | "onOpen" | "onCopy" | "onDelete" | "onToggleSale" | "onToggleMaintenance" | "onToggleHidden"> & { className?: string }) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        aria-label={`Actions for ${chain.name}`}
        className={cn(rowIconButton, className)}
      >
        <MoreHorizontal className="h-4 w-4" aria-hidden="true" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        <DropdownMenuItem onSelect={onOpen}>
          <Pencil aria-hidden="true" />
          Edit chain in new tab
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={onCopy}>
          <Copy aria-hidden="true" />
          Copy model target
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={onToggleSale}>
          {chain.disabled ? <RotateCcw aria-hidden="true" /> : <Ban aria-hidden="true" />}
          {chain.disabled ? "Put back on sale" : "Mark sold out"}
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={onToggleMaintenance}>
          {chain.maintenance ? <Power aria-hidden="true" /> : <PowerOff aria-hidden="true" />}
          {chain.maintenance ? "Enable chain" : "Disable for maintenance"}
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={onToggleHidden}>
          {chain.hidden ? <Eye aria-hidden="true" /> : <EyeOff aria-hidden="true" />}
          {chain.hidden ? "Show in portal and catalog" : "Hide from portal and catalog"}
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuItem tone="danger" onSelect={onDelete}>
          <Trash2 aria-hidden="true" />
          Delete chain
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

const rowIconButton = "flex h-9 w-9 shrink-0 items-center justify-center rounded-lg text-fg-muted transition-colors hover:bg-hover hover:text-fg focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500 lg:h-8 lg:w-8";

// RowActions puts Edit in reach next to the menu; the menu keeps every action.
function RowActions(props: Pick<ChainRowProps, "chain" | "onOpen" | "onCopy" | "onDelete" | "onToggleSale" | "onToggleMaintenance" | "onToggleHidden">) {
  return (
    <div className="flex items-center justify-end gap-0.5">
      <Link to={editPath(props.chain)} target="_blank" rel="noopener" onClick={(event) => event.stopPropagation()} className={rowIconButton} aria-label={`Edit ${props.chain.name} (opens in a new tab)`} title="Edit chain in a new tab">
        <Pencil className="h-4 w-4" strokeWidth={1.75} aria-hidden="true" />
      </Link>
      <ChainActionsMenu {...props} />
    </div>
  );
}

// VisibilityBadge marks a chain that is disabled for maintenance or hidden.
// Both keep it out of the portal and catalog; only maintenance refuses calls.
function VisibilityBadge({ chain }: { chain: Chain }) {
  if (chain.maintenance) {
    return (
      <span className="inline-flex" title="Disabled for maintenance. Requests get a temporarily disabled error, and the model is left out of the portal and catalog.">
        <Badge tone="danger"><PowerOff className="h-3 w-3 shrink-0" strokeWidth={1.75} aria-hidden="true" />Maintenance</Badge>
      </span>
    );
  }
  if (!chain.hidden) return null;
  return (
    <span className="inline-flex" title="Left out of the portal and catalog. Keys allowed to call it still can.">
      <Badge tone="neutral"><EyeOff className="h-3 w-3 shrink-0" strokeWidth={1.75} aria-hidden="true" />Hidden</Badge>
    </span>
  );
}

// HealthStatus is a labelled dot: quiet when healthy, coloured text when the
// chain needs attention, and "No data" when the 24h window has no record.
function HealthStatus({ health, issue = true }: { health?: HealthChainRow; issue?: boolean }) {
  const hasIssue = health?.status === "degraded" || health?.status === "unhealthy";
  return (
    <span className="block min-w-0">
      <span className={cn("inline-flex items-center gap-1.5 text-[12.5px] font-medium", statusText(health?.status))}>
        <span className={cn("h-2 w-2 shrink-0 rounded-full", statusDot(health?.status))} aria-hidden="true" />
        {statusLabel(health?.status)}
      </span>
      {issue && hasIssue && health?.main_issue && (
        <span className="mt-0.5 block truncate text-[12px] text-fg-muted" title={health.main_issue}>{health.main_issue}</span>
      )}
    </span>
  );
}

// chainPriceState reads which of the three pricing displays applies: sold out
// (by the operator or the market) with the last stored price, no price set,
// or the four billed rates.
const chainPriceState = (chain: Chain): "sold_out" | "none" | "rates" => {
  if (chain.sold_out || chain.disabled) return "sold_out";
  const hasPricing = chain.input_per_m > 0 || chain.output_per_m > 0 || chain.cache_write_per_m > 0 || chain.cache_read_per_m > 0;
  return hasPricing ? "rates" : "none";
};

function SoldOut({ chain }: { chain: Chain }) {
  return (
    <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
      <span
        className="inline-flex"
        title={chain.disabled
          ? "Marked sold out by an admin; requests are refused with 503 until it is put back on sale."
          : "No market offer currently meets this chain's price floor; requests are refused with 503 until one does."}
      >
        <Badge tone="danger">Sold out</Badge>
      </span>
      <span className="text-[12px] tabular-nums text-fg-muted">
        {chain.disabled ? "Set manually · " : ""}Last price {fmtRate(chain.input_per_m)} / {fmtRate(chain.output_per_m)}
      </span>
    </span>
  );
}

// The four rates in display order. Cache read comes before cache write here,
// unlike the old 2x2 grid; each value still reads its own field.
const RATE_COLUMNS: { label: string; value: (chain: Chain) => number }[] = [
  { label: "Input", value: (chain) => chain.input_per_m },
  { label: "Output", value: (chain) => chain.output_per_m },
  { label: "Cache read", value: (chain) => chain.cache_read_per_m },
  { label: "Cache write", value: (chain) => chain.cache_write_per_m },
];

// ChainCard is the below-lg rendering of a chain row: identity + health on
// the first line, the route on the second, prices and activity after.
function ChainCard({ chain, providers, health, vendor, selected, onSelect, onOpen, onCopy, onDelete, onToggleSale, onToggleMaintenance, onToggleHidden }: ChainRowProps) {
  const StrategyIcon = strategyIcon(chain.strategy);
  const price = chainPriceState(chain);
  return (
    <li className={cn("space-y-3 px-4 py-3", selected && "bg-tone-soft")}>
      <div className="flex items-start gap-3">
        <SelectBox checked={selected} onChange={onSelect} label={`Select ${chain.name}`} className="mt-0.5" />
        <div className="min-w-0 flex-1">
          <Link
            to={editPath(chain)}
            target="_blank"
            rel="noopener"
            className="block break-all rounded-sm text-[13.5px] leading-6 font-medium text-fg hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500"
          >
            {chain.name}<span className="sr-only"> (opens in a new tab)</span>
          </Link>
          <span className="mt-0.5 flex flex-wrap items-center gap-1.5">
            {vendor && <span className="text-[12px] text-fg-muted">{vendor}</span>}
            <VisibilityBadge chain={chain} />
          </span>
        </div>
        <RowActions chain={chain} onOpen={onOpen} onCopy={onCopy} onDelete={onDelete} onToggleSale={onToggleSale} onToggleMaintenance={onToggleMaintenance} onToggleHidden={onToggleHidden} />
      </div>
      <div className="space-y-1.5">
        <p className="flex items-center gap-1.5 text-[12px] text-fg-muted">
          <StrategyIcon className="h-3.5 w-3.5 shrink-0 text-fg-faint" strokeWidth={1.75} aria-hidden="true" />
          {strategyLabel(chain.strategy)} · {chain.steps.length} step{chain.steps.length === 1 ? "" : "s"}
        </p>
        <ChainRoutePreview chain={chain} providers={providers} compact />
      </div>
      <div>
        <p className="mb-1 text-[12px] font-medium text-fg-muted">Pricing · USD / 1M tokens</p>
        {price === "sold_out" ? (
          <SoldOut chain={chain} />
        ) : price === "none" ? (
          <NoValue>No price set</NoValue>
        ) : (
          <dl className="grid grid-cols-2 gap-x-4 gap-y-1 text-[12.5px] tabular-nums">
            {RATE_COLUMNS.map((column) => (
              <div key={column.label} className="flex items-baseline justify-between gap-2">
                <dt className="text-fg-muted">{column.label}</dt>
                <dd className="font-mono text-fg">{fmtRate(column.value(chain))}</dd>
              </div>
            ))}
          </dl>
        )}
      </div>
      <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2 border-t border-line pt-2.5">
        <div className="min-w-0 flex-1">
          <p className="mb-0.5 text-[12px] text-fg-muted">Health (24h)</p>
          <HealthStatus health={health} />
        </div>
        <dl className="flex gap-4 text-right text-[12.5px] tabular-nums">
          <div>
            <dt className="text-[12px] text-fg-muted">Requests</dt>
            <dd className="text-fg">{health ? health.requests.toLocaleString() : <NoValue>No data</NoValue>}</dd>
          </div>
          <div>
            <dt className="text-[12px] text-fg-muted">Fallback rate</dt>
            <dd className="text-fg">{health ? `${health.fallback_rate.toFixed(1)}%` : <NoValue>No data</NoValue>}</dd>
          </div>
        </dl>
      </div>
    </li>
  );
}

const cell = "border-b border-line px-2.5 py-3 align-middle";
// While the table scrolls sideways, Edit and the menu stay pinned to the right.
const pinnedActions = "sticky right-0 shadow-[inset_1px_0_0_var(--color-line)] @min-[1110px]:static @min-[1110px]:shadow-none";

function ChainRow({ chain, providers, health, vendor, selected, onSelect, onOpen, onCopy, onDelete, onToggleSale, onToggleMaintenance, onToggleHidden }: ChainRowProps) {
  const StrategyIcon = strategyIcon(chain.strategy);
  const stop = (event: MouseEvent) => event.stopPropagation();
  const price = chainPriceState(chain);
  return (
    <tr className={cn("group cursor-pointer transition-colors", selected ? "bg-tone-soft" : "hover:bg-hover")} onClick={onOpen}>
      <td className={cn(cell, "w-10 pl-3 pr-0")} onClick={stop}>
        <SelectBox checked={selected} onChange={onSelect} label={`Select ${chain.name}`} />
      </td>
      <td className={cn(cell, "w-[200px] max-w-[200px] pl-3")}>
        <Link
          to={editPath(chain)}
          target="_blank"
          rel="noopener"
          onClick={stop}
          className="block truncate rounded-sm text-[13.5px] leading-6 font-medium text-fg hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500"
          title={`${chain.name} (opens in a new tab)`}
        >
          {chain.name}<span className="sr-only"> (opens in a new tab)</span>
        </Link>
        <span className="mt-0.5 flex min-w-0 flex-wrap items-center gap-1.5">
          {vendor && <span className="truncate text-[12px] text-fg-muted">{vendor}</span>}
          <VisibilityBadge chain={chain} />
        </span>
      </td>
      <td className={cell}>
        <span className="mb-1 flex items-center gap-1.5 whitespace-nowrap text-[12.5px] text-fg">
          <StrategyIcon className="h-3.5 w-3.5 shrink-0 text-fg-faint" strokeWidth={1.75} aria-hidden="true" />
          {strategyLabel(chain.strategy)}
          <span className="text-fg-muted">· {chain.steps.length} step{chain.steps.length === 1 ? "" : "s"}</span>
        </span>
        <ChainRoutePreview chain={chain} providers={providers} compact />
      </td>
      {price === "rates" ? (
        RATE_COLUMNS.map((column) => (
          <td key={column.label} className={cn(cell, "whitespace-nowrap text-right font-mono text-[12.5px] tabular-nums text-fg")}>{fmtRate(column.value(chain))}</td>
        ))
      ) : (
        <td colSpan={4} className={cell}>
          {price === "sold_out" ? <SoldOut chain={chain} /> : <NoValue>No price set</NoValue>}
        </td>
      )}
      <td className={cn(cell, "w-[150px] max-w-[150px]")}><HealthStatus health={health} /></td>
      <td className={cn(cell, "whitespace-nowrap text-right tabular-nums text-fg")}>{health ? health.requests.toLocaleString() : <NoValue>No data</NoValue>}</td>
      <td className={cn(cell, "whitespace-nowrap text-right tabular-nums text-fg")}>{health ? `${health.fallback_rate.toFixed(1)}%` : <NoValue>No data</NoValue>}</td>
      <td className={cn(cell, pinnedActions, "pl-0 pr-2", selected ? "bg-tone-soft" : "bg-surface group-hover:bg-hover")} onClick={stop}>
        <RowActions chain={chain} onOpen={onOpen} onCopy={onCopy} onDelete={onDelete} onToggleSale={onToggleSale} onToggleMaintenance={onToggleMaintenance} onToggleHidden={onToggleHidden} />
      </td>
    </tr>
  );
}

export function ChainsPage() {
  const navigate = useNavigate();
  const toast = useToast();
  const confirmAction = useConfirm();
  const queryClient = useQueryClient();
  const [query, setQuery] = useState("");
  const [strategy, setStrategy] = useState<StrategyFilter>("all");
  const [healthFilter, setHealthFilter] = useState<HealthFilter>("all");
  const [providerFilter, setProviderFilter] = useState("all");
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [bulkRunning, setBulkRunning] = useState<BulkAction | null>(null);
  const chainsQuery = useQuery({ queryKey: ["chains"], queryFn: () => api.listChains() });
  const providersQuery = useQuery({ queryKey: ["providers"], queryFn: () => api.providers(), staleTime: 300_000 });
  const categoriesQuery = useQuery({ queryKey: ["provider-categories"], queryFn: () => api.listProviderCategories(), staleTime: 300_000 });
  const healthQuery = useQuery({ queryKey: ["health-chains", "24h"], queryFn: () => api.healthChains("24h"), staleTime: 30_000, retry: 1 });
  const deleteMutation = useMutation({
    mutationFn: (id: string) => api.deleteChain(id),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ["chains"] });
      queryClient.invalidateQueries({ queryKey: ["health-chains"] });
      toast.success("Chain deleted", "It will no longer resolve as a model target.");
    },
    onError: (error: Error) => toast.error("Deletion failed", error.message),
  });
  const saleMutation = useMutation({
    mutationFn: ({ id, disabled }: { id: string; disabled: boolean }) => api.updateChain(id, { disabled }),
    onSuccess: (_data, { disabled }) => {
      queryClient.invalidateQueries({ queryKey: ["chains"] });
      toast.success(
        disabled ? "Chain marked sold out" : "Chain back on sale",
        disabled ? "Requests to it now get a sold-out error." : "It accepts requests again.",
      );
    },
    onError: (error: Error) => toast.error("Couldn't update the chain", error.message),
  });
  const maintenanceMutation = useMutation({
    mutationFn: ({ id, maintenance }: { id: string; maintenance: boolean }) => api.updateChain(id, { maintenance }),
    onSuccess: (_data, { maintenance }) => {
      queryClient.invalidateQueries({ queryKey: ["chains"] });
      toast.success(
        maintenance ? "Chain disabled" : "Chain enabled",
        maintenance ? "Requests to it now get a temporarily disabled error." : "It accepts requests again.",
      );
    },
    onError: (error: Error) => toast.error("Couldn't update the chain", error.message),
  });
  const hiddenMutation = useMutation({
    mutationFn: ({ id, hidden }: { id: string; hidden: boolean }) => api.updateChain(id, { hidden }),
    onSuccess: (_data, { hidden }) => {
      queryClient.invalidateQueries({ queryKey: ["chains"] });
      toast.success(
        hidden ? "Chain hidden" : "Chain shown",
        hidden ? "The portal and catalog no longer show it. Allowed keys can still call it." : "It shows in the portal and catalog again.",
      );
    },
    onError: (error: Error) => toast.error("Couldn't update the chain", error.message),
  });
  const vendorByID = useMemo(() => {
    const labels = new Map((categoriesQuery.data?.categories ?? []).map((category) => [category.id.toLowerCase(), category.label]));
    return new Map((chainsQuery.data?.chains ?? []).map((chain) => [chain.id, chainVendor(chain, labels)]));
  }, [chainsQuery.data, categoriesQuery.data]);
  const healthByID = useMemo(() => new Map((healthQuery.data?.chains ?? []).map((item) => [item.chain_id, item])), [healthQuery.data]);
  const allChains = chainsQuery.data?.chains ?? [];
  const chains = useMemo(() => {
    const normalizedQuery = query.trim().toLowerCase();
    return (chainsQuery.data?.chains ?? []).filter((chain) => {
      const matchesQuery = !normalizedQuery || [chain.name, chain.strategy, vendorByID.get(chain.id)?.label ?? "", ...chain.steps.map((step) => `${step.provider}/${step.model}`)].join(" ").toLowerCase().includes(normalizedQuery);
      const matchesStrategy = matchesStrategyFilter(chain, strategy);
      const matchesHealth = healthFilter === "all" || healthByID.get(chain.id)?.status === healthFilter;
      const matchesProvider = providerFilter === "all" || vendorByID.get(chain.id)?.id === providerFilter;
      return matchesQuery && matchesStrategy && matchesHealth && matchesProvider;
    });
  }, [chainsQuery.data, healthByID, healthFilter, providerFilter, query, strategy, vendorByID]);
  // Model vendors (DeepSeek, Anthropic, OpenAI) with how many chains each has.
  // "Other" sorts last.
  const providerOptions = useMemo(() => {
    const options = new Map<string, { id: string; name: string; count: number }>();
    for (const vendor of vendorByID.values()) {
      const option = options.get(vendor.id) ?? { id: vendor.id, name: vendor.label, count: 0 };
      option.count += 1;
      options.set(vendor.id, option);
    }
    return [...options.values()].sort((a, b) => Number(a.id === "other") - Number(b.id === "other") || a.name.localeCompare(b.name));
  }, [vendorByID]);

  const vendorTabOptions = useMemo(() => [{ id: "all", name: "All", count: allChains.length }, ...providerOptions], [allChains.length, providerOptions]);

  // Selection follows the filters: a chain filtered out of view is dropped
  // from the selection, so a bulk action never touches rows you can't see.
  useEffect(() => {
    setSelected((previous) => {
      if (previous.size === 0) return previous;
      const visible = new Set(chains.map((chain) => chain.id));
      const next = new Set([...previous].filter((id) => visible.has(id)));
      return next.size === previous.size ? previous : next;
    });
  }, [chains]);
  const selectedChains = chains.filter((chain) => selected.has(chain.id));
  const allSelected = chains.length > 0 && selectedChains.length === chains.length;
  const someSelected = selectedChains.length > 0 && !allSelected;
  const toggleSelected = (id: string) => setSelected((previous) => {
    const next = new Set(previous);
    if (next.has(id)) next.delete(id);
    else next.add(id);
    return next;
  });
  const toggleAll = () => setSelected(allSelected ? new Set() : new Set(chains.map((chain) => chain.id)));

  const runBulk = async (action: BulkAction) => {
    const spec = BULK_ACTIONS[action];
    const targets = selectedChains.filter(spec.needs);
    if (targets.length === 0) return;
    if (spec.confirm) {
      const ok = await confirmAction({
        title: spec.confirm.title(targets.length),
        description: (
          <>
            {spec.confirm.description}
            <span className="mt-2 block font-mono text-[12px] text-fg">
              {targets.slice(0, 5).map((chain) => `chain:${chain.name}`).join(", ")}
              {targets.length > 5 ? ` and ${targets.length - 5} more` : ""}
            </span>
          </>
        ),
        confirmLabel: spec.confirm.confirmLabel,
        tone: "danger",
      });
      if (!ok) return;
    }
    setBulkRunning(action);
    const failed: string[] = [];
    try {
      for (let index = 0; index < targets.length; index += BULK_CONCURRENCY) {
        const batch = targets.slice(index, index + BULK_CONCURRENCY);
        const results = await Promise.allSettled(batch.map((chain) => api.updateChain(chain.id, spec.patch)));
        results.forEach((result, position) => { if (result.status === "rejected") failed.push(batch[position].name); });
      }
    } finally {
      setBulkRunning(null);
      queryClient.invalidateQueries({ queryKey: ["chains"] });
    }
    const updated = targets.length - failed.length;
    if (failed.length === 0) {
      toast.success(`${updated} chain${updated === 1 ? "" : "s"} ${spec.done}`);
    } else {
      toast.error(
        `${failed.length} of ${targets.length} chains not updated`,
        `Failed: ${failed.slice(0, 5).join(", ")}${failed.length > 5 ? ` and ${failed.length - 5} more` : ""}. Try those again.`,
      );
    }
  };
  const strategyCounts = useMemo(() => {
    const list = chainsQuery.data?.chains ?? [];
    return Object.fromEntries(STRATEGY_FILTERS.map((f) => [f.value, list.filter((chain) => matchesStrategyFilter(chain, f.value)).length])) as Record<StrategyFilter, number>;
  }, [chainsQuery.data]);
  const healthCounts = useMemo(() => {
    const list = chainsQuery.data?.chains ?? [];
    return Object.fromEntries(HEALTH_FILTERS.map((f) => [f.value, f.value === "all" ? list.length : list.filter((chain) => healthByID.get(chain.id)?.status === f.value).length])) as Record<HealthFilter, number>;
  }, [chainsQuery.data, healthByID]);
  const filtersActive = Boolean(query || strategy !== "all" || healthFilter !== "all" || providerFilter !== "all");
  const providers = providersQuery.data?.providers ?? [];
  const isEmpty = !chainsQuery.isLoading && !chainsQuery.isError && allChains.length === 0;

  const copyTarget = async (chain: Chain) => {
    try {
      await navigator.clipboard.writeText(`chain:${chain.name}`);
      toast.success("Chain target copied", `Use chain:${chain.name} as the model.`);
    } catch {
      toast.error("Copy failed", "Your browser did not allow access to the clipboard.");
    }
  };

  const deleteChain = async (chain: Chain) => {
    const ok = await confirmAction({
      title: `Delete ${chain.name}?`,
      description: <>This permanently removes <span className="font-mono text-fg">chain:{chain.name}</span>. Requests that use this target stop resolving immediately.</>,
      confirmLabel: "Delete chain",
      tone: "danger",
    });
    if (ok) deleteMutation.mutate(chain.id);
  };

  const toggleSale = async (chain: Chain) => {
    if (chain.disabled) {
      saleMutation.mutate({ id: chain.id, disabled: false });
      return;
    }
    const ok = await confirmAction({
      title: `Mark ${chain.name} sold out?`,
      description: <>The catalog shows it as sold out and calls to <span className="font-mono text-fg">chain:{chain.name}</span> are refused right away. You can put it back on sale from this menu.</>,
      confirmLabel: "Mark sold out",
      tone: "danger",
    });
    if (ok) saleMutation.mutate({ id: chain.id, disabled: true });
  };

  const toggleMaintenance = async (chain: Chain) => {
    if (chain.maintenance) {
      maintenanceMutation.mutate({ id: chain.id, maintenance: false });
      return;
    }
    const ok = await confirmAction({
      title: `Disable ${chain.name} for maintenance?`,
      description: <>Calls to <span className="font-mono text-fg">chain:{chain.name}</span> are refused right away with a temporarily disabled error, and the model is left out of the portal, landing page and catalog. You can enable it again from this menu.</>,
      confirmLabel: "Disable chain",
      tone: "danger",
    });
    if (ok) maintenanceMutation.mutate({ id: chain.id, maintenance: true });
  };

  const toggleHidden = (chain: Chain) => hiddenMutation.mutate({ id: chain.id, hidden: !chain.hidden });

  const clearFilters = () => {
    setQuery("");
    setStrategy("all");
    setHealthFilter("all");
    setProviderFilter("all");
  };

  const bulkOptions = BULK_ORDER
    .map((action) => ({ action, spec: BULK_ACTIONS[action], count: selectedChains.filter(BULK_ACTIONS[action].needs).length }))
    .filter((option) => option.count > 0);
  const rowHandlers = (chain: Chain) => ({
    onSelect: () => toggleSelected(chain.id),
    onOpen: () => openEditor(chain),
    onCopy: () => copyTarget(chain),
    onDelete: () => deleteChain(chain),
    onToggleSale: () => toggleSale(chain),
    onToggleMaintenance: () => toggleMaintenance(chain),
    onToggleHidden: () => toggleHidden(chain),
  });
  const fieldLabel = "mb-1.5 block text-[12.5px] font-medium text-fg";
  const headCell = "border-b border-line bg-subtle px-2.5 font-medium";

  return (
    <>
      <PageHeader
        title="Chains"
        description="Fallback routes you call as chain:<name>."
        action={isEmpty ? undefined : <Button onClick={() => navigate(dashboard("/chains/new"))}><Plus aria-hidden="true" />New chain</Button>}
      />

      {chainsQuery.isLoading ? (
        <ChainListSkeleton />
      ) : chainsQuery.isError ? (
        <ErrorBanner message="Couldn't load chains. Refresh the page to try again." />
      ) : allChains.length === 0 ? (
        <EmptyState
          variant="card"
          icon={ICONS.chains}
          title="No chains yet"
          hint="A chain tries models in order, so one failing provider doesn't fail the request."
          action={(
            <Button onClick={() => navigate(dashboard("/chains/new"))}>
              <Plus aria-hidden="true" />
              Create chain
            </Button>
          )}
        />
      ) : (
        <div className="space-y-4">
          <section aria-label="Filter chains" className="rounded-2xl border border-line bg-surface p-4 shadow-[var(--shadow-card)]">
            <div className="grid gap-3 md:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
              <div className="min-w-0">
                <label htmlFor="chains-search" className={fieldLabel}>Find a chain</label>
                <div className="relative">
                  <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-fg-faint" strokeWidth={1.75} aria-hidden="true" />
                  <input
                    id="chains-search"
                    type="search"
                    value={query}
                    onChange={(event) => setQuery(event.target.value)}
                    placeholder="Chain, model or provider"
                    className="h-11 w-full rounded-lg border border-input bg-surface pl-9 pr-10 text-[13px] text-fg placeholder:text-fg-faint hover:border-fg-faint focus:border-accent-500 focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500 sm:h-9"
                  />
                  {query && (
                    <button
                      type="button"
                      onClick={() => setQuery("")}
                      className="absolute right-1 top-1/2 flex h-9 w-9 -translate-y-1/2 items-center justify-center rounded-md text-fg-muted hover:bg-hover hover:text-fg focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500 sm:right-1.5 sm:h-6 sm:w-6"
                      aria-label="Clear search"
                    >
                      <X className="h-3.5 w-3.5" aria-hidden="true" />
                    </button>
                  )}
                </div>
              </div>
              <label className="min-w-0">
                <span className={fieldLabel}>Routing strategy</span>
                <Select
                  value={strategy}
                  onChange={(event) => setStrategy(event.target.value as StrategyFilter)}
                  className="h-11 min-h-11 py-0 pl-2.5 pr-7 text-[13px] sm:h-9 sm:min-h-9"
                >
                  {STRATEGY_FILTERS.map((f) => (
                    <option key={f.value} value={f.value}>{f.value === "all" ? "All strategies" : f.label} ({strategyCounts[f.value]})</option>
                  ))}
                </Select>
              </label>
            </div>
            <div className="mt-3 flex flex-col gap-2 sm:flex-row sm:flex-wrap sm:items-center sm:gap-x-3">
              <span id="chains-health-label" className="shrink-0 text-[12.5px] font-medium text-fg">
                Health (24h)<span className="sr-only">, counts cover every chain</span>
              </span>
              <FilterGroup
                labelledBy="chains-health-label"
                value={healthFilter}
                onChange={setHealthFilter}
                options={HEALTH_FILTERS.map((f) => ({ ...f, count: healthCounts[f.value], dot: f.value === "all" ? undefined : statusDot(f.value) }))}
              />
              {filtersActive && (
                <Button variant="ghost" type="button" onClick={clearFilters} className="self-start sm:ml-auto sm:self-auto">
                  <X aria-hidden="true" />
                  Clear filters
                </Button>
              )}
            </div>
          </section>

          {healthQuery.isError && (
            <div role="status" className="flex items-start gap-2.5 rounded-lg border border-warn/30 bg-warn/5 px-3 py-2 text-[12.5px] leading-5 text-fg">
              <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warn" strokeWidth={1.75} aria-hidden="true" />
              Health data is unavailable right now. Chains still route and can be edited.
            </div>
          )}

          {/* The header sticks to the page scroller only when the table fits its
              container; narrower, the table scrolls sideways in its own box. */}
          <div className="@container">
          <section aria-labelledby="chains-table-heading" className="overflow-hidden rounded-2xl border border-line bg-surface shadow-[var(--shadow-card)] @min-[1110px]:overflow-visible">
            <VendorTabs
              value={providerFilter}
              onChange={setProviderFilter}
              options={vendorTabOptions}
            />
            <div className="flex min-h-[52px] flex-wrap items-center gap-x-3 gap-y-2 border-b border-line px-4 py-2">
              {selectedChains.length > 0 ? (
                <div role="group" aria-label="Bulk actions" aria-busy={bulkRunning !== null} className="flex w-full flex-wrap items-center gap-2 text-[12.5px]">
                  <span role="status" className="mr-1 font-medium tabular-nums text-fg">
                    {selectedChains.length} selected{bulkRunning ? ", updating…" : ""}
                  </span>
                  <DropdownMenu>
                    <DropdownMenuTrigger
                      disabled={bulkRunning !== null || bulkOptions.length === 0}
                      className="inline-flex min-h-11 items-center gap-1.5 rounded-lg border border-line-strong bg-surface px-3 text-[13px] font-medium text-fg transition-colors hover:bg-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500 disabled:cursor-not-allowed disabled:opacity-50 sm:min-h-9"
                    >
                      Apply to selected
                      <ChevronDown className="h-4 w-4 text-fg-muted" strokeWidth={1.75} aria-hidden="true" />
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="start">
                      {bulkOptions.map(({ action, spec, count }) => {
                        const Icon = spec.icon;
                        return (
                          <DropdownMenuItem key={action} onSelect={() => { void runBulk(action); }}>
                            <Icon strokeWidth={1.75} aria-hidden="true" />
                            {spec.label}
                            {count !== selectedChains.length && <span className="ml-auto pl-3 tabular-nums text-fg-muted">{count}</span>}
                          </DropdownMenuItem>
                        );
                      })}
                    </DropdownMenuContent>
                  </DropdownMenu>
                  <button
                    type="button"
                    onClick={() => setSelected(new Set())}
                    disabled={bulkRunning !== null}
                    className="inline-flex min-h-11 items-center rounded-lg px-2 text-fg-muted transition-colors hover:text-fg focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500 disabled:cursor-not-allowed disabled:opacity-50 sm:min-h-9"
                  >
                    Clear selection
                  </button>
                </div>
              ) : (
                <>
                  <h2 id="chains-table-heading" className="flex items-baseline gap-2 text-[14px] font-semibold text-fg">
                    Chains
                    <span className="text-[12.5px] font-normal tabular-nums text-fg-muted">
                      {filtersActive ? `${chains.length} of ${allChains.length} shown` : `${allChains.length} total`}
                    </span>
                  </h2>
                  <span className="ml-auto hidden text-[12px] text-fg-muted lg:block">Health, requests and fallback: last 24h</span>
                </>
              )}
              {selectedChains.length > 0 && <h2 id="chains-table-heading" className="sr-only">Chains</h2>}
              <span className="sr-only" role="status">{filtersActive ? `${chains.length} of ${allChains.length} chains shown` : ""}</span>
            </div>
            {chains.length === 0 ? (
              <EmptyState icon={Search} title="No chains match" hint="Clear the search or a filter to see every chain." />
            ) : (
              <>
                {/* Below lg there is no table header, so select-all lives here. */}
                <div className="flex items-center border-b border-line px-4 py-1.5 lg:hidden">
                  <label className="inline-flex min-h-11 cursor-pointer items-center gap-2 text-[12.5px] text-fg-muted">
                    <span className="inline-flex h-6 w-6 items-center justify-center">
                      <input
                        type="checkbox"
                        checked={allSelected}
                        ref={(node) => { if (node) node.indeterminate = someSelected; }}
                        onChange={toggleAll}
                        className={checkboxClass}
                      />
                    </span>
                    {filtersActive ? "Select all shown chains" : "Select all chains"}
                  </label>
                </div>
                <ul className="divide-y divide-line lg:hidden" aria-label="Chains">
                  {chains.map((chain) => (
                    <ChainCard
                      key={chain.id}
                      chain={chain}
                      providers={providers}
                      health={healthByID.get(chain.id)}
                      vendor={vendorByID.get(chain.id)?.label}
                      selected={selected.has(chain.id)}
                      {...rowHandlers(chain)}
                    />
                  ))}
                </ul>
                <div className="hidden overflow-x-auto lg:block @min-[1110px]:overflow-visible">
                  <table className="w-full min-w-[1110px] border-separate border-spacing-0 text-[13px]">
                    <caption className="sr-only">Chains, with prices in USD per 1M tokens and health for the last 24 hours</caption>
                    <thead className="text-left text-[12px] text-fg-muted @min-[1110px]:sticky @min-[1110px]:top-0 @min-[1110px]:z-10">
                      <tr>
                        <th scope="col" rowSpan={2} className={cn(headCell, "w-10 py-1 pl-3 pr-0")}>
                          <SelectBox
                            checked={allSelected}
                            indeterminate={someSelected}
                            onChange={toggleAll}
                            label={filtersActive ? "Select all shown chains" : "Select all chains"}
                          />
                        </th>
                        <th scope="col" rowSpan={2} className={cn(headCell, "py-2 pl-3")}>Chain</th>
                        <th scope="col" rowSpan={2} className={cn(headCell, "py-2")}>Routing</th>
                        <th scope="colgroup" colSpan={4} className="bg-subtle px-2.5 pb-0.5 pt-2 text-center font-medium">
                          <span className="block border-b border-line pb-1">Pricing · USD / 1M tokens</span>
                        </th>
                        <th scope="col" rowSpan={2} className={cn(headCell, "py-2")}>Health (24h)</th>
                        <th scope="col" rowSpan={2} className={cn(headCell, "py-2 text-right")}>Requests</th>
                        <th scope="col" rowSpan={2} className={cn(headCell, "py-2 text-right")}>Fallback rate</th>
                        <th scope="col" rowSpan={2} className={cn(headCell, pinnedActions, "w-[76px] py-2")}><span className="sr-only">Actions</span></th>
                      </tr>
                      <tr>
                        {RATE_COLUMNS.map((column) => (
                          <th key={column.label} scope="col" className={cn(headCell, "whitespace-nowrap pb-2 pt-1 text-right")}>{column.label}</th>
                        ))}
                      </tr>
                    </thead>
                    <tbody>
                      {chains.map((chain) => (
                        <ChainRow
                          key={chain.id}
                          chain={chain}
                          providers={providers}
                          health={healthByID.get(chain.id)}
                          vendor={vendorByID.get(chain.id)?.label}
                          selected={selected.has(chain.id)}
                          {...rowHandlers(chain)}
                        />
                      ))}
                    </tbody>
                  </table>
                </div>
              </>
            )}
          </section>
          </div>
        </div>
      )}
    </>
  );
}
