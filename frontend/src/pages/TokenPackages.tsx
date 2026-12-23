import { Fragment, useEffect, useMemo, useState, type FormEvent } from "react";
import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { AlertTriangle, BarChart3, Check, ChevronRight, Coins, KeyRound, Layers, LayoutDashboard, Loader2, Package, Pencil, Plus, Power, Receipt, Search, Settings2, ShoppingCart, SlidersHorizontal, Ticket, Trash2, Users, Wallet } from "lucide-react";
import { cn } from "@/lib/utils";
import {
  api,
  APIError,
  type Chain,
  type TokenFamily,
  type TokenFamilyInput,
  type TokenOverview,
  type TokenPackage,
  type TokenPackageInput,
  type TokenPackageKind,
  type TokenSettings,
  type TokenStepRef,
  type ManagementKeyView,
  type TokenKeyFamily,
  type TokenKeyView,
  type TokenOrderView,
  type TokenUserRow,
  type TokenUpstreamCost,
} from "../lib/api";
import { formatDateTime } from "../lib/format";
import { formatTokens } from "../lib/format";
import {
  DISCOUNT_MAX, KEY_LIMIT_DEFAULT, KEY_LIMIT_MAX, KEY_STATUS_LABEL, KEY_STATUS_TONE, REASON_MAX, discountError, effectiveKeyLimit,
  keyLimitError, keyLimitLabel, keyStatus, payMethodLabel, reasonError, sortFamilies, sourceLabel,
} from "../lib/tokenKeys";
import { PageHeader } from "../components/Layout";
import { ChartCard, TimeBars, dayLabel } from "../components/charts/TimeSeries";
import { useToast } from "../components/Toast";
import { useConfirm } from "../components/ui/confirm-dialog";
import {
  Badge,
  Button,
  EmptyState,
  ErrorBanner,
  Field,
  Input,
  Kpi,
  KpiGrid,
  LoadingRegion,
  Modal,
  ModalFooter,
  Select,
  SegmentedControl,
  Skeleton,
  TabBar,
  TablePagination,
  TabPanel,
  Toggle,
  useClientPagination,
} from "../components/ui";
import { CouponsTab } from "./hosting/HostingCoupons";
import { ORDER_STATUS_LABEL, ORDER_STATUS_TONE, PortalOrders } from "./payments/PortalOrders";
import { Panel, REFETCH_MS, TH, THEAD, count, dateID, errorText, idr } from "./payments/shared";

const TABS = ["overview", "families", "packages", "coupons", "users", "orders"] as const;
type Tab = (typeof TABS)[number];
const TABS_ID = "token-package-tabs";

const QK_PACKAGES = ["token-packages"] as const;
const QK_SETTINGS = ["token-settings"] as const;
const QK_USERS = ["token-users"] as const;
const QK_OVERVIEW = ["token-overview"] as const;
const QK_FAMILIES = ["token-families"] as const;
const QK_CHAINS = ["chains"] as const;

/** Every digit, Indonesian grouping: 50.000.000, so an operator sees the exact balance. */
function exactTokens(n: number): string {
  return n.toLocaleString("id-ID");
}

const DESCRIPTION: Record<Tab, string> = {
  overview: "Unspent tokens, subscriber count and daily token usage across all token package keys.",
  families: "Model families sold as token packages: the chains each family serves and the chain steps its requests may use. Balances never move between families.",
  packages: "Token packages sold in the portal, one family each: price, token amount, validity and rate limits.",
  coupons: "Discount codes customers enter when they buy a token package: amount, validity, usage limit and the packages they apply to.",
  users: "Users who hold token keys: their keys, management keys and orders, a per-user discount and key limit, a balance correction per key, and switches to disable keys.",
  orders: "Token package payments from the portal. Approve one manually if the gateway missed it.",
};

/** Price of one million tokens; days packages have no token count to divide by. */
function pricePerMillion(p: Pick<TokenPackage, "kind" | "tokens" | "price_idr">): string {
  if (p.kind !== "tokens" || p.tokens <= 0) return "-";
  return idr(Math.round(p.price_idr / (p.tokens / 1e6)));
}

function packageInput(p: TokenPackage, patch: Partial<TokenPackageInput> = {}): TokenPackageInput {
  return {
    name: p.name,
    kind: p.kind,
    tokens: p.tokens,
    days: p.days,
    price_idr: p.price_idr,
    enabled: p.enabled,
    featured: p.featured,
    sort: p.sort,
    rpm_limit: p.rpm_limit,
    concurrency_limit: p.concurrency_limit,
    family_id: p.family_id ?? "",
    ...patch,
  };
}

/** A package's own key limits for the table; null fields follow the token plan. */
function packageLimits(p: Pick<TokenPackage, "kind" | "rpm_limit" | "concurrency_limit">): string {
  if (p.kind !== "tokens") return "-";
  if (p.rpm_limit == null && p.concurrency_limit == null) return "Plan default";
  const rpm = p.rpm_limit == null ? "plan" : p.rpm_limit.toLocaleString();
  const conc = p.concurrency_limit == null ? "plan" : p.concurrency_limit.toLocaleString();
  return `${rpm} RPM · ${conc} concurrent`;
}

/** Empty means "follow the plan"; anything else must be a whole number of 1 or more. */
function limitFieldValid(v: string): boolean {
  if (v.trim() === "") return true;
  const n = Number(v);
  return Number.isInteger(n) && n >= 1;
}

export function TokenPackagesPage() {
  const [tab, setTab] = useState<Tab>("overview");
  return (
    <div className="space-y-6">
      <PageHeader title="Token Packages" description={DESCRIPTION[tab]} />
      <TabBar
        idPrefix={TABS_ID}
        label="Token package sections"
        active={tab}
        onChange={setTab}
        tabs={[
          { value: "overview", label: "Overview", icon: LayoutDashboard },
          { value: "families", label: "Families", icon: Layers },
          { value: "packages", label: "Packages", icon: Package },
          { value: "coupons", label: "Coupons", icon: Ticket },
          { value: "users", label: "Users", icon: Users },
          { value: "orders", label: "Orders", icon: ShoppingCart },
        ]}
      />
      <TabPanel idPrefix={TABS_ID} value={tab} className="space-y-6">
        {tab === "overview" ? (
          <OverviewPanel />
        ) : tab === "families" ? (
          <FamiliesPanel />
        ) : tab === "packages" ? (
          <>
            <SettingsPanel />
            <PackagesPanel />
          </>
        ) : tab === "coupons" ? (
          <CouponsTab product="token" />
        ) : tab === "users" ? (
          <UsersPanel />
        ) : (
          <PortalOrders product="token" searchable />
        )}
      </TabPanel>
    </div>
  );
}

// ─── Product settings ───────────────────────────────────────────────────────

function SettingsPanel() {
  const settings = useQuery({ queryKey: QK_SETTINGS, queryFn: api.getTokenSettings });
  return (
    <Panel
      icon={Settings2}
      title="Product settings"
      subtitle="Sale switch and the default rate limits. The models a token key may call come from the families it holds a balance in."
    >
      {settings.isLoading ? (
        <LoadingRegion label="Loading token package settings" className="space-y-3 p-4">
          <Skeleton className="h-9 w-full" />
          <Skeleton className="h-20 w-full" />
        </LoadingRegion>
      ) : settings.isError || !settings.data ? (
        <div className="p-4">
          <ErrorBanner message={`Couldn't load settings. ${errorText(settings.error)}`} />
        </div>
      ) : (
        <SettingsForm initial={settings.data} />
      )}
    </Panel>
  );
}

function SettingsForm({ initial }: { initial: TokenSettings }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [enabled, setEnabled] = useState(initial.enabled);
  const [rpm, setRpm] = useState(String(initial.rpm_limit));
  const [concurrency, setConcurrency] = useState(String(initial.concurrency_limit));
  const [touched, setTouched] = useState(false);

  const rpmNum = Number(rpm);
  const concNum = Number(concurrency);
  const rpmError = touched && (rpm.trim() === "" || !Number.isInteger(rpmNum) || rpmNum < 1) ? "Enter 1 or more." : null;
  const concError =
    touched && (concurrency.trim() === "" || !Number.isInteger(concNum) || concNum < 1) ? "Enter 1 or more." : null;

  const save = useMutation({
    mutationFn: () => api.saveTokenSettings({ enabled, rpm_limit: rpmNum, concurrency_limit: concNum }),
    onSuccess: (saved) => {
      toast.success("Settings saved");
      qc.setQueryData(QK_SETTINGS, saved);
    },
  });

  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    setTouched(true);
    const ok =
      rpm.trim() !== "" &&
      Number.isInteger(rpmNum) &&
      rpmNum >= 1 &&
      concurrency.trim() !== "" &&
      Number.isInteger(concNum) &&
      concNum >= 1;
    if (!ok || save.isPending) return;
    save.mutate();
  };

  return (
    <form onSubmit={onSubmit} noValidate className="space-y-4 p-4">
      <div className="flex items-start justify-between gap-4">
        <div className="min-w-0">
          <p id="token-sale-switch" className="text-[13px] font-medium text-fg">
            Sales open
          </p>
          <p className="text-[12px] text-fg-muted">
            When off, the portal stops taking new token package orders. Keys already issued keep working until they run out or expire.
          </p>
        </div>
        <Toggle checked={enabled} onChange={setEnabled} aria-labelledby="token-sale-switch" />
      </div>
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
        <Field label="Requests per minute" error={rpmError} hint={rpmError ? undefined : "Applies per key, unless a package sets its own."} required>
          <Input type="number" inputMode="numeric" min="1" step="1" value={rpm} onChange={(e) => setRpm(e.target.value)} className="tabular-nums" />
        </Field>
        <Field
          label="Concurrent requests"
          error={concError}
          hint={concError ? undefined : "Requests running at the same time per key."}
          required
        >
          <Input
            type="number"
            inputMode="numeric"
            min="1"
            step="1"
            value={concurrency}
            onChange={(e) => setConcurrency(e.target.value)}
            className="tabular-nums"
          />
        </Field>
      </div>
      {save.isError && <ErrorBanner message={`Couldn't save settings. ${errorText(save.error)}`} />}
      <div className="flex justify-end">
        <Button type="submit" disabled={save.isPending}>
          {save.isPending ? <Loader2 className="animate-spin" aria-hidden="true" /> : <Check aria-hidden="true" />}
          Save settings
        </Button>
      </div>
    </form>
  );
}

// ─── Families ───────────────────────────────────────────────────────────────

/** Identifies a chain step the way the step lock matches it. */
function stepKey(s: TokenStepRef): string {
  return [s.provider, s.model, s.account_id ?? "", (s.market_slug ?? "").trim().toLowerCase()].join("\u0000");
}

function stepLabel(s: { provider: string; model: string }): string {
  return `${s.provider}/${s.model}`;
}

/** A step's price per 1M tokens, input / output, as a cost reference. */
function stepPrice(s: Chain["steps"][number]): string {
  const inP = s.static_input_per_m ?? 0;
  const outP = s.static_output_per_m ?? 0;
  if (inP === 0 && outP === 0) return s.market_slug ? "Market price" : "No price";
  return `$${inP.toFixed(2)} / $${outP.toFixed(2)}`;
}

/** The step lock of one chain in words, for the family list. */
function lockSummary(c: TokenFamily["chains"][number]): string {
  if (c.allowed_steps.length === 0) return "All steps";
  const n = c.allowed_steps.filter((s) => !s.missing).length;
  const of = c.steps.length;
  const steps = `${n} of ${of} ${of === 1 ? "step" : "steps"}`;
  return c.allow_fallback ? `${steps}, fallback allowed` : `${steps}, no fallback`;
}

/** What is wrong with a chain's step lock, in plain words; [] when nothing is. */
function lockProblems(c: TokenFamily["chains"][number]): string[] {
  const out: string[] = [];
  if (!c.chain_name) out.push("This chain was deleted. Edit the family and save it to drop the chain.");
  const missing = c.allowed_steps.filter((s) => s.missing);
  if (c.chain_name && missing.length > 0) {
    const names = missing.map(stepLabel).join(", ");
    out.push(
      missing.length === c.allowed_steps.length
        ? `None of the allowed steps is in the chain any more (${names}), so every request to it fails. Edit the family to pick steps again.`
        : `Allowed ${missing.length === 1 ? "step" : "steps"} no longer in the chain: ${names}. Requests cannot use ${missing.length === 1 ? "it" : "them"}.`,
    );
  }
  if (c.chain_name && c.fallback_missing) {
    out.push(
      c.fallback_provider
        ? `The chain's fallback changed since it was approved, so requests do not use it. Edit the family to approve ${c.fallback_provider}/${c.fallback_model}.`
        : "The chain no longer has a fallback, so the approved one is not used.",
    );
  }
  return out;
}

function LockWarning({ messages }: { messages: string[] }) {
  if (messages.length === 0) return null;
  return (
    <div role="alert" className="flex items-start gap-2.5 rounded-lg border border-warn/30 bg-warn/10 px-3 py-2.5">
      <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warn" strokeWidth={1.75} aria-hidden="true" />
      <div className="space-y-1 text-[12.5px] text-fg">
        {messages.map((m) => (
          <p key={m}>{m}</p>
        ))}
      </div>
    </div>
  );
}

function FamiliesPanel() {
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const families = useQuery({ queryKey: QK_FAMILIES, queryFn: api.listTokenFamilies });
  const [editing, setEditing] = useState<TokenFamily | "new" | null>(null);
  const [deleteError, setDeleteError] = useState<{ id: string; message: string } | null>(null);

  const remove = useMutation({
    mutationFn: (f: TokenFamily) => api.deleteTokenFamily(f.id),
    onSuccess: (_, f) => {
      toast.success("Family deleted", f.name);
      setDeleteError(null);
      qc.invalidateQueries({ queryKey: QK_FAMILIES });
    },
    onError: (e, f) => {
      if (e instanceof APIError && e.code === "family_in_use") {
        const why = e.message.replace(/^this family cannot be deleted:\s*/i, "");
        setDeleteError({
          id: f.id,
          message: `${f.name} cannot be deleted: ${why}. Turn its sale off instead, so nobody new can buy it.`,
        });
        return;
      }
      setDeleteError({ id: f.id, message: `Couldn't delete ${f.name}. ${errorText(e)}` });
    },
  });

  const onDelete = async (f: TokenFamily) => {
    setDeleteError(null);
    const ok = await confirm({
      title: `Delete family ${f.name}?`,
      description: "Its chains become free to put in another family. A family that still has packages or active balances cannot be deleted.",
      confirmLabel: "Delete family",
      cancelLabel: "Cancel",
      tone: "danger",
    });
    if (ok) remove.mutate(f);
  };

  const list = families.data ?? [];

  return (
    <Panel
      icon={Layers}
      title="Families"
      subtitle="Each family has its own balance and expiry per buyer. Chain and step changes apply to every holder on their next request."
      action={
        <Button onClick={() => setEditing("new")}>
          <Plus aria-hidden="true" />
          Add family
        </Button>
      }
    >
      {families.isLoading ? (
        <LoadingRegion label="Loading families" className="space-y-2 p-4">
          {[0, 1].map((i) => (
            <Skeleton key={i} className="h-16 w-full" />
          ))}
        </LoadingRegion>
      ) : families.isError ? (
        <div className="p-4">
          <ErrorBanner message={`Couldn't load families. ${errorText(families.error)}`} />
        </div>
      ) : list.length === 0 ? (
        <EmptyState icon={Layers} size="sm" title="No families yet" hint="Add a family, pick its chains, then give it packages to sell." />
      ) : (
        <ul className="divide-y divide-line" aria-label="Token families">
          {list.map((f) => {
            const problems = f.chains.flatMap((c) => lockProblems(c));
            const deleting = remove.isPending && remove.variables?.id === f.id;
            return (
              <li key={f.id} className="space-y-3 px-4 py-4">
                <div className="flex flex-wrap items-start justify-between gap-3">
                  <div className="min-w-0 space-y-1">
                    <p className="flex flex-wrap items-center gap-2 text-[14px] font-medium text-fg">
                      {f.name}
                      {f.enabled ? <Badge tone="success">On sale</Badge> : <Badge>Off sale</Badge>}
                      {problems.length > 0 && <Badge tone="warning">Step lock broken</Badge>}
                    </p>
                    <p className="text-[12px] tabular-nums text-fg-muted">
                      {count(f.active_holders)} active {f.active_holders === 1 ? "balance" : "balances"} · sort {f.sort}
                    </p>
                  </div>
                  <div className="flex gap-1">
                    <Button variant="ghost" onClick={() => setEditing(f)} title="Edit family" aria-label={`Edit family ${f.name}`}>
                      <Pencil aria-hidden="true" />
                    </Button>
                    <Button variant="ghost" onClick={() => onDelete(f)} disabled={deleting} title="Delete family" aria-label={`Delete family ${f.name}`}>
                      {deleting ? <Loader2 className="animate-spin" aria-hidden="true" /> : <Trash2 aria-hidden="true" />}
                    </Button>
                  </div>
                </div>
                {f.chains.length === 0 ? (
                  <p className="text-[12.5px] text-fg-muted">No chains yet, so a balance in this family cannot call any model.</p>
                ) : (
                  <ul className="divide-y divide-line rounded-md border border-line" aria-label={`Chains of ${f.name}`}>
                    {f.chains.map((c) => (
                      <li key={c.chain_id} className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-0.5 px-3 py-2 text-[13px]">
                        <span className="min-w-0 font-mono text-fg [overflow-wrap:anywhere]">{c.chain_name || "Deleted chain"}</span>
                        <span className="text-[12px] text-fg-muted">{lockSummary(c)}</span>
                      </li>
                    ))}
                  </ul>
                )}
                <LockWarning messages={problems} />
                {deleteError?.id === f.id && <ErrorBanner message={deleteError.message} />}
              </li>
            );
          })}
        </ul>
      )}
      {editing && <FamilyModal family={editing === "new" ? null : editing} all={list} onClose={() => setEditing(null)} />}
    </Panel>
  );
}

type ChainLock = {
  /** "all" sends an empty step list, which allows every step. */
  mode: "all" | "some";
  steps: Set<string>;
  fallback: boolean;
};

function initialLocks(family: TokenFamily | null): Record<string, ChainLock> {
  const out: Record<string, ChainLock> = {};
  for (const c of family?.chains ?? []) {
    out[c.chain_id] = {
      mode: c.allowed_steps.length > 0 ? "some" : "all",
      // Missing steps are left out: the server refuses a step the chain no longer has.
      steps: new Set(c.allowed_steps.filter((s) => !s.missing).map(stepKey)),
      // A changed fallback is not approved again without the admin ticking it.
      fallback: c.allow_fallback && !c.fallback_missing,
    };
  }
  return out;
}

/** The family name in a chain_in_other_family message, if it names one. */
function otherFamilyName(message: string): string | null {
  const m = /family "([^"]+)"/.exec(message);
  return m ? m[1] : null;
}

function FamilyModal({ family, all, onClose }: { family: TokenFamily | null; all: TokenFamily[]; onClose: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const chains = useQuery({ queryKey: QK_CHAINS, queryFn: api.listChains });
  const [name, setName] = useState(family?.name ?? "");
  const [sort, setSort] = useState(family ? String(family.sort) : "0");
  const [enabled, setEnabled] = useState(family?.enabled ?? true);
  const [picked, setPicked] = useState<string[]>(() => (family?.chains ?? []).filter((c) => c.chain_name).map((c) => c.chain_id));
  const [locks, setLocks] = useState<Record<string, ChainLock>>(() => initialLocks(family));
  const [query, setQuery] = useState("");
  const [touched, setTouched] = useState(false);

  const chainList = useMemo(() => (chains.data?.chains ?? []).slice().sort((a, b) => a.name.localeCompare(b.name)), [chains.data]);
  const chainById = useMemo(() => new Map(chainList.map((c) => [c.id, c])), [chainList]);
  // Which other family holds a chain: a chain belongs to one family at most.
  const takenBy = useMemo(() => {
    const m = new Map<string, string>();
    for (const f of all) if (f.id !== family?.id) for (const c of f.chains) m.set(c.chain_id, f.name);
    return m;
  }, [all, family?.id]);
  const before = useMemo(() => new Map((family?.chains ?? []).map((c) => [c.chain_id, c])), [family]);

  const sortNum = Number(sort);
  const nameError = touched && !name.trim() ? "Family name is required." : null;
  const sortError = touched && (sort.trim() === "" || !Number.isInteger(sortNum)) ? "Enter a whole number." : null;
  const lockError = (id: string): string | null => {
    const l = locks[id];
    return touched && l?.mode === "some" && l.steps.size === 0 ? "Tick at least one step, or allow all steps." : null;
  };

  const lockOf = (id: string): ChainLock => locks[id] ?? { mode: "all", steps: new Set(), fallback: false };
  const setLock = (id: string, patch: Partial<ChainLock>) => {
    setLocks((prev) => ({ ...prev, [id]: { ...lockOf(id), ...patch } }));
    save.reset();
  };
  const togglePick = (id: string) => {
    setPicked((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
    save.reset();
  };
  const toggleStep = (id: string, key: string) => {
    const next = new Set(lockOf(id).steps);
    if (next.has(key)) next.delete(key);
    else next.add(key);
    setLock(id, { steps: next });
  };

  const body = (): TokenFamilyInput => ({
    name: name.trim(),
    enabled,
    sort: sortNum,
    chains: picked
      .filter((id) => chainById.has(id))
      .map((id) => {
        const chain = chainById.get(id)!;
        const l = lockOf(id);
        if (l.mode === "all") return { chain_id: id, allowed_steps: [], allow_fallback: false };
        const allowed = chain.steps
          .filter((st) => l.steps.has(stepKey({ ...st, account_id: st.account_id ?? "" })))
          .map((st) => ({ provider: st.provider, model: st.model, account_id: st.account_id ?? "", market_slug: st.market_slug ?? "" }));
        return { chain_id: id, allowed_steps: allowed, allow_fallback: l.fallback && !!chain.fallback_provider };
      }),
  });

  const save = useMutation({
    mutationFn: (input: TokenFamilyInput) => (family ? api.updateTokenFamily(family.id, input) : api.createTokenFamily(input)),
    onSuccess: (saved) => {
      toast.success(family ? "Family saved" : "Family added", saved.name);
      qc.invalidateQueries({ queryKey: QK_FAMILIES });
      onClose();
    },
    onError: (e) => {
      if (e instanceof APIError && e.code === "chain_in_other_family") qc.invalidateQueries({ queryKey: QK_FAMILIES });
    },
  });

  const saveError = (() => {
    if (!save.isError) return null;
    const e = save.error;
    if (e instanceof APIError && e.code === "chain_in_other_family") {
      const other = otherFamilyName(e.message);
      return `A chain you picked already belongs to ${other ? `family ${other}` : "another family"}. A chain can be in one family only, so untick it here or remove it from ${other ?? "that family"} first.`;
    }
    return `Couldn't save the family. ${errorText(e)}`;
  })();

  const onSubmit = async (e: FormEvent) => {
    e.preventDefault();
    setTouched(true);
    const locksOk = picked.every((id) => !(lockOf(id).mode === "some" && lockOf(id).steps.size === 0));
    if (!name.trim() || sort.trim() === "" || !Number.isInteger(sortNum) || !locksOk || save.isPending) return;
    if (family && family.active_holders > 0) {
      const n = family.active_holders;
      const ok = await confirm({
        title: `Save changes to ${family.name}?`,
        description: `${count(n)} ${n === 1 ? "user holds" : "users hold"} an active balance in this family. The chains and step locks apply to their next request. Their tokens and expiry stay the same.`,
        confirmLabel: "Save family",
        cancelLabel: "Keep editing",
      });
      if (!ok) return;
    }
    save.mutate(body());
  };

  const q = query.trim().toLowerCase();
  const shown = q ? chainList.filter((c) => c.name.toLowerCase().includes(q)) : chainList;
  const pickedChains = picked.map((id) => chainById.get(id)).filter((c): c is Chain => !!c);

  return (
    <Modal
      open
      onClose={save.isPending ? () => {} : onClose}
      title={family ? `Edit family ${family.name}` : "Add family"}
      subtitle="Pick the chains this family serves, then the steps each chain may use."
      maxWidth="max-w-3xl"
    >
      <form onSubmit={onSubmit} noValidate>
        <div className="space-y-5 px-5 py-4">
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-[minmax(0,1fr)_120px]">
            <Field label="Family name" error={nameError} hint={nameError ? undefined : "Buyers see this name, for example Claude or DeepSeek."} required>
              <Input value={name} onChange={(e) => setName(e.target.value)} maxLength={80} autoComplete="off" autoFocus />
            </Field>
            <Field label="Sort" error={sortError} hint={sortError ? undefined : "Lowest first."}>
              <Input type="number" inputMode="numeric" step="1" value={sort} onChange={(e) => setSort(e.target.value)} className="tabular-nums" />
            </Field>
          </div>
          <div className="flex items-start justify-between gap-4">
            <div className="min-w-0">
              <p id="family-enabled" className="text-[13px] font-medium text-fg">
                On sale
              </p>
              <p className="text-[12px] text-fg-muted">
                When off, new buyers cannot buy this family. People with an active balance keep using it and can still buy more.
              </p>
            </div>
            <Toggle checked={enabled} onChange={setEnabled} aria-labelledby="family-enabled" />
          </div>

          <section aria-labelledby="family-chains" className="space-y-2">
            <h3 id="family-chains" className="text-[13px] font-medium text-fg">
              Chains
            </h3>
            {chains.isLoading ? (
              <Skeleton className="h-32 w-full" />
            ) : chains.isError ? (
              <ErrorBanner message={`Couldn't load chains. ${errorText(chains.error)}`} />
            ) : (
              <div className="rounded-md border border-line">
                <div className="flex items-center gap-2 border-b border-line p-2">
                  <Input type="search" value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Search chains" aria-label="Search chains" className="h-8" />
                  <span className="shrink-0 text-[12px] tabular-nums text-fg-muted">{picked.length} selected</span>
                </div>
                {chainList.length === 0 ? (
                  <p className="p-3 text-[12.5px] text-fg-muted">No chains yet. Create a chain first, then pick it here.</p>
                ) : (
                  <ul className="max-h-56 divide-y divide-line overflow-y-auto" aria-label="Chains">
                    {shown.length === 0 && <li className="p-3 text-[12.5px] text-fg-muted">No chain matches “{query}”.</li>}
                    {shown.map((c) => {
                      const other = takenBy.get(c.id);
                      const checked = picked.includes(c.id);
                      return (
                        <li key={c.id}>
                          <label
                            className={cn(
                              "flex min-h-10 items-center gap-2.5 px-3 py-1.5 text-[13px]",
                              other && !checked ? "cursor-not-allowed text-fg-muted" : "cursor-pointer hover:bg-subtle",
                            )}
                          >
                            <input
                              type="checkbox"
                              checked={checked}
                              disabled={!!other && !checked}
                              onChange={() => togglePick(c.id)}
                              className="h-4 w-4 shrink-0 rounded border-input accent-accent-500 disabled:cursor-not-allowed"
                            />
                            <span className="min-w-0 flex-1 truncate font-mono">{c.name}</span>
                            {other && <span className="shrink-0 text-[11.5px] text-fg-muted">In {other}</span>}
                            <span className="shrink-0 text-[11.5px] text-fg-faint">
                              {c.steps.length} {c.steps.length === 1 ? "step" : "steps"}
                            </span>
                          </label>
                        </li>
                      );
                    })}
                  </ul>
                )}
              </div>
            )}
          </section>

          {pickedChains.map((chain) => {
            const l = lockOf(chain.id);
            const prev = before.get(chain.id);
            const missing = prev ? prev.allowed_steps.filter((s) => s.missing) : [];
            const warnings = [
              ...(missing.length > 0
                ? [`Allowed ${missing.length === 1 ? "step" : "steps"} no longer in the chain: ${missing.map(stepLabel).join(", ")}. Saving drops ${missing.length === 1 ? "it" : "them"}.`]
                : []),
              ...(prev?.fallback_missing && chain.fallback_provider
                ? [`The chain's fallback changed since it was approved. Tick the fallback box to approve ${chain.fallback_provider}/${chain.fallback_model}.`]
                : []),
            ];
            const err = lockError(chain.id);
            const radio = `lock-${chain.id}`;
            return (
              <fieldset key={chain.id} className="space-y-3 rounded-md border border-line p-3">
                <legend className="px-1 font-mono text-[13px] text-fg">{chain.name}</legend>
                <LockWarning messages={warnings} />
                <div className="flex flex-col gap-1.5 text-[13px] sm:flex-row sm:gap-5">
                  <label className="flex min-h-10 cursor-pointer items-center gap-2">
                    <input type="radio" name={radio} checked={l.mode === "all"} onChange={() => setLock(chain.id, { mode: "all" })} className="h-4 w-4 accent-accent-500" />
                    All steps, fallback as the key allows
                  </label>
                  <label className="flex min-h-10 cursor-pointer items-center gap-2">
                    <input type="radio" name={radio} checked={l.mode === "some"} onChange={() => setLock(chain.id, { mode: "some" })} className="h-4 w-4 accent-accent-500" />
                    Only the steps ticked below
                  </label>
                </div>
                {l.mode === "some" && (
                  <>
                    <div className="overflow-x-auto rounded-md border border-line">
                      <table className="w-full min-w-[520px] text-[12.5px]">
                        <thead>
                          <tr className={THEAD}>
                            <th scope="col" className="w-10 px-3 py-2">
                              <span className="sr-only">Allowed</span>
                            </th>
                            <th scope="col" className="px-3 py-2 font-medium">Step</th>
                            <th scope="col" className="px-3 py-2 font-medium">Account</th>
                            <th scope="col" className="px-3 py-2 text-right font-medium">Per 1M in / out</th>
                          </tr>
                        </thead>
                        <tbody className="divide-y divide-line">
                          {chain.steps.map((st, i) => {
                            const key = stepKey({ ...st, account_id: st.account_id ?? "" });
                            const id = `${chain.id}-step-${i}`;
                            return (
                              <tr key={key} className="hover:bg-subtle">
                                <td className="px-3 py-1.5">
                                  <input
                                    id={id}
                                    type="checkbox"
                                    checked={l.steps.has(key)}
                                    onChange={() => toggleStep(chain.id, key)}
                                    className="h-4 w-4 cursor-pointer rounded border-input accent-accent-500"
                                  />
                                </td>
                                <td className="px-3 py-1.5">
                                  <label htmlFor={id} className="block cursor-pointer">
                                    <span className="font-mono text-fg">{stepLabel(st)}</span>
                                    {st.display_name && <span className="ml-2 text-fg-muted">{st.display_name}</span>}
                                  </label>
                                </td>
                                <td className="px-3 py-1.5 font-mono text-[12px] text-fg-muted">{st.account_id || "Any"}</td>
                                <td className="whitespace-nowrap px-3 py-1.5 text-right tabular-nums text-fg-muted">{stepPrice(st)}</td>
                              </tr>
                            );
                          })}
                        </tbody>
                      </table>
                    </div>
                    {err && (
                      <p role="alert" className="text-[12.5px] text-bad">
                        {err}
                      </p>
                    )}
                    {chain.fallback_provider ? (
                      <label className="flex min-h-10 cursor-pointer items-start gap-2 text-[13px]">
                        <input
                          type="checkbox"
                          checked={l.fallback}
                          onChange={(e) => setLock(chain.id, { fallback: e.target.checked })}
                          className="mt-0.5 h-4 w-4 shrink-0 rounded border-input accent-accent-500"
                        />
                        <span>
                          Allow the chain's fallback, <span className="font-mono">{chain.fallback_provider}/{chain.fallback_model}</span>, after the ticked steps fail
                        </span>
                      </label>
                    ) : (
                      <p className="text-[12.5px] text-fg-muted">This chain has no fallback.</p>
                    )}
                  </>
                )}
              </fieldset>
            );
          })}

          {saveError && <ErrorBanner message={saveError} />}
        </div>
        <ModalFooter>
          <Button type="button" variant="ghost" onClick={onClose} disabled={save.isPending}>
            Cancel
          </Button>
          <Button type="submit" disabled={save.isPending || chains.isLoading}>
            {save.isPending ? <Loader2 className="animate-spin" aria-hidden="true" /> : <Check aria-hidden="true" />}
            {family ? "Save family" : "Add family"}
          </Button>
        </ModalFooter>
      </form>
    </Modal>
  );
}

// ─── Package list ───────────────────────────────────────────────────────────

function PackagesPanel() {
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const [editing, setEditing] = useState<TokenPackage | "new" | null>(null);
  const packages = useQuery({ queryKey: QK_PACKAGES, queryFn: api.listTokenPackages });
  const families = useQuery({ queryKey: QK_FAMILIES, queryFn: api.listTokenFamilies });
  const familyName = (id: string) => families.data?.find((f) => f.id === id)?.name;

  const setEnabled = useMutation({
    mutationFn: ({ pkg, enabled }: { pkg: TokenPackage; enabled: boolean }) =>
      api.updateTokenPackage(pkg.id, packageInput(pkg, { enabled })),
    onSuccess: (saved) => {
      toast.success(saved.enabled ? "Package on sale" : "Package hidden", saved.name);
      qc.invalidateQueries({ queryKey: QK_PACKAGES });
    },
    onError: (e) => toast.error("Couldn't change package status", errorText(e)),
  });

  const remove = useMutation({
    mutationFn: (id: string) => api.deleteTokenPackage(id),
    onSuccess: () => {
      toast.success("Package deleted");
      qc.invalidateQueries({ queryKey: QK_PACKAGES });
    },
    onError: (e) => toast.error("Couldn't delete package", errorText(e)),
  });

  const onDelete = async (p: TokenPackage) => {
    const ok = await confirm({
      title: `Delete package ${p.name}?`,
      description: "The package disappears from the portal. Keys already bought and order history are unchanged.",
      confirmLabel: "Delete package",
      cancelLabel: "Cancel",
      tone: "danger",
    });
    if (ok) remove.mutate(p.id);
  };

  const list = packages.data ?? [];

  return (
    <Panel
      icon={Package}
      title="Package list"
      subtitle="The portal orders packages by the Sort column, lowest first."
      action={
        <Button onClick={() => setEditing("new")}>
          <Plus aria-hidden="true" />
          Add package
        </Button>
      }
    >
      {packages.isLoading ? (
        <LoadingRegion label="Loading packages" className="space-y-2 p-4">
          {[0, 1, 2].map((i) => (
            <Skeleton key={i} className="h-10 w-full" />
          ))}
        </LoadingRegion>
      ) : packages.isError ? (
        <div className="p-4">
          <ErrorBanner message={`Couldn't load packages. ${errorText(packages.error)}`} />
        </div>
      ) : list.length === 0 ? (
        <EmptyState icon={Package} size="sm" title="No packages yet" hint="Add the first package so customers can buy tokens in the portal." />
      ) : (
        <div className="overflow-x-auto" role="region" aria-label="Token packages table" tabIndex={0}>
          <table className="w-full min-w-[980px] text-[13px]">
            <thead>
              <tr className={THEAD}>
                <th scope="col" className={TH}>Name</th>
                <th scope="col" className={TH}>Family</th>
                <th scope="col" className={TH}>Type</th>
                <th scope="col" className={cn(TH, "text-right")}>Tokens</th>
                <th scope="col" className={cn(TH, "text-right")}>Validity</th>
                <th scope="col" className={cn(TH, "text-right")}>Price</th>
                <th scope="col" className={cn(TH, "text-right")}>Per 1M tokens</th>
                <th scope="col" className={TH}>Rate limit</th>
                <th scope="col" className={cn(TH, "text-right")}>Sort</th>
                <th scope="col" className={TH}>On sale</th>
                <th scope="col" className={cn(TH, "text-right")}>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-line">
              {list.map((p) => {
                const toggling = setEnabled.isPending && setEnabled.variables?.pkg.id === p.id;
                const deleting = remove.isPending && remove.variables === p.id;
                return (
                  <tr key={p.id} className="transition-colors hover:bg-hover">
                    <td className="px-4 py-2.5">
                      <span className="flex flex-wrap items-center gap-1.5 font-medium text-fg">
                        {p.name}
                        {p.featured && <Badge tone="accent">Recommended</Badge>}
                      </span>
                    </td>
                    <td className="whitespace-nowrap px-4 py-2.5">
                      {p.family_id ? (
                        <span className="text-fg">{familyName(p.family_id) ?? (families.isLoading ? "…" : "Unknown family")}</span>
                      ) : (
                        <Badge tone="warning">No family</Badge>
                      )}
                    </td>
                    <td className="whitespace-nowrap px-4 py-2.5 text-fg-muted">{p.kind === "tokens" ? "Token quota" : "Daily"}</td>
                    <td className="whitespace-nowrap px-4 py-2.5 text-right tabular-nums">{p.kind === "tokens" ? formatTokens(p.tokens) : "-"}</td>
                    <td className="whitespace-nowrap px-4 py-2.5 text-right tabular-nums">{p.days} days</td>
                    <td className="whitespace-nowrap px-4 py-2.5 text-right font-semibold tabular-nums">{idr(p.price_idr)}</td>
                    <td className="whitespace-nowrap px-4 py-2.5 text-right tabular-nums text-fg-muted">{pricePerMillion(p)}</td>
                    <td className="whitespace-nowrap px-4 py-2.5 tabular-nums text-fg-muted">{packageLimits(p)}</td>
                    <td className="whitespace-nowrap px-4 py-2.5 text-right tabular-nums text-fg-muted">{p.sort}</td>
                    <td className="px-4 py-2.5">
                      <Toggle
                        checked={p.enabled}
                        disabled={toggling}
                        onChange={(enabled) => setEnabled.mutate({ pkg: p, enabled })}
                        label={`${p.enabled ? "Hide" : "Sell"} package ${p.name}`}
                      />
                    </td>
                    <td className="px-4 py-2.5">
                      <div className="flex justify-end gap-1">
                        <Button variant="ghost" onClick={() => setEditing(p)} title="Edit package" aria-label={`Edit ${p.name}`}>
                          <Pencil aria-hidden="true" />
                        </Button>
                        <Button variant="ghost" onClick={() => onDelete(p)} disabled={deleting} title="Delete package" aria-label={`Delete ${p.name}`}>
                          {deleting ? <Loader2 className="animate-spin" aria-hidden="true" /> : <Trash2 aria-hidden="true" />}
                        </Button>
                      </div>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
      {editing && <PackageModal pkg={editing === "new" ? null : editing} onClose={() => setEditing(null)} />}
    </Panel>
  );
}

function PackageModal({ pkg, onClose }: { pkg: TokenPackage | null; onClose: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [name, setName] = useState(pkg?.name ?? "");
  const [kind, setKind] = useState<TokenPackageKind>(pkg?.kind ?? "tokens");
  const [millions, setMillions] = useState(pkg && pkg.kind === "tokens" ? String(pkg.tokens / 1e6) : "");
  const [days, setDays] = useState(pkg ? String(pkg.days) : "30");
  const [price, setPrice] = useState(pkg ? String(pkg.price_idr) : "");
  const [sort, setSort] = useState(pkg ? String(pkg.sort) : "0");
  const [enabled, setEnabled] = useState(pkg?.enabled ?? true);
  const [featured, setFeatured] = useState(pkg?.featured ?? false);
  const [rpmLimit, setRpmLimit] = useState(pkg?.rpm_limit != null ? String(pkg.rpm_limit) : "");
  const [concLimit, setConcLimit] = useState(pkg?.concurrency_limit != null ? String(pkg.concurrency_limit) : "");
  const [familyId, setFamilyId] = useState(pkg?.family_id ?? "");
  const [touched, setTouched] = useState(false);
  const settings = useQuery({ queryKey: QK_SETTINGS, queryFn: api.getTokenSettings });
  const families = useQuery({ queryKey: QK_FAMILIES, queryFn: api.listTokenFamilies });
  const family = families.data?.find((f) => f.id === familyId);

  const millionsNum = Number(millions);
  const daysNum = Number(days);
  const priceNum = Number(price);
  const sortNum = Number(sort);
  const nameError = touched && !name.trim() ? "Package name is required." : null;
  const tokensError = touched && kind === "tokens" && !(millionsNum > 0) ? "Enter a token amount above 0." : null;
  const daysError = touched && (!Number.isInteger(daysNum) || daysNum < 1) ? "Enter a whole number, 1 or more." : null;
  const priceError = touched && (!Number.isInteger(priceNum) || priceNum <= 0) ? "Enter a price in Rupiah above 0." : null;
  const sortError = touched && (sort.trim() === "" || !Number.isInteger(sortNum)) ? "Enter a whole number." : null;
  const familyError = touched && enabled && !familyId ? "Choose a family. A package without one cannot be on sale." : null;
  const limitError = "Enter a whole number, 1 or more, or leave empty to use the plan limit.";
  const rpmLimitError = touched && kind === "tokens" && !limitFieldValid(rpmLimit) ? limitError : null;
  const concLimitError = touched && kind === "tokens" && !limitFieldValid(concLimit) ? limitError : null;
  const planLimit = (n: number | undefined) => (n === undefined ? "the plan limit" : n > 0 ? `plan: ${n.toLocaleString()}` : "plan: unlimited");

  const save = useMutation({
    mutationFn: (body: TokenPackageInput) => (pkg ? api.updateTokenPackage(pkg.id, body) : api.createTokenPackage(body)),
    onSuccess: (saved) => {
      toast.success(pkg ? "Package updated" : "Package added", saved.name);
      qc.invalidateQueries({ queryKey: QK_PACKAGES });
      onClose();
    },
  });

  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    setTouched(true);
    const ok =
      name.trim() !== "" &&
      (kind === "days" || millionsNum > 0) &&
      Number.isInteger(daysNum) &&
      daysNum >= 1 &&
      Number.isInteger(priceNum) &&
      priceNum > 0 &&
      sort.trim() !== "" &&
      Number.isInteger(sortNum) &&
      (!enabled || familyId !== "") &&
      (kind === "days" || (limitFieldValid(rpmLimit) && limitFieldValid(concLimit)));
    if (!ok || save.isPending) return;
    const limitValue = (v: string) => (kind === "tokens" && v.trim() !== "" ? Number(v) : null);
    save.mutate({
      name: name.trim(),
      kind,
      tokens: kind === "tokens" ? Math.round(millionsNum * 1e6) : 0,
      days: daysNum,
      price_idr: priceNum,
      enabled,
      featured,
      sort: sortNum,
      rpm_limit: limitValue(rpmLimit),
      concurrency_limit: limitValue(concLimit),
      family_id: familyId,
    });
  };

  const perMillion =
    kind === "tokens" && millionsNum > 0 && priceNum > 0 ? pricePerMillion({ kind, tokens: millionsNum * 1e6, price_idr: priceNum }) : null;

  return (
    <Modal open onClose={save.isPending ? () => {} : onClose} title={pkg ? `Edit package ${pkg.name}` : "Add package"} subtitle={family ? `${family.name} token package` : "Token package"}>
      <form onSubmit={onSubmit} noValidate>
        <div className="space-y-4 px-5 py-4">
          <Field label="Package name" error={nameError} required>
            <Input value={name} onChange={(e) => setName(e.target.value)} maxLength={80} autoComplete="off" autoFocus />
          </Field>
          <Field
            label="Family"
            error={familyError ?? (families.isError ? `Couldn't load families. ${errorText(families.error)}` : null)}
            hint={familyError ? undefined : "Buyers get the tokens and days in this family's balance only."}
            required
          >
            <Select value={familyId} onChange={(e) => setFamilyId(e.target.value)} disabled={families.isLoading}>
              <option value="">{families.isLoading ? "Loading families…" : "Choose a family"}</option>
              {(families.data ?? []).map((f) => (
                <option key={f.id} value={f.id}>
                  {f.enabled ? f.name : `${f.name} (off sale)`}
                </option>
              ))}
            </Select>
          </Field>
          <Field
            label="Type"
            hint={
              kind === "tokens"
                ? "Customers buy a token amount in the family, valid for the validity period."
                : "Extends the family's expiry with no tokens. Only buyers with an active balance in the family can buy it."
            }
          >
            <Select value={kind} onChange={(e) => setKind(e.target.value as TokenPackageKind)}>
              <option value="tokens">Token quota</option>
              <option value="days">Daily</option>
            </Select>
          </Field>
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            {kind === "tokens" && (
              <Field label="Tokens (millions)" error={tokensError} hint={tokensError ? undefined : "100 means 100M tokens."} required>
                <Input
                  type="number"
                  inputMode="decimal"
                  min="0"
                  step="any"
                  value={millions}
                  onChange={(e) => setMillions(e.target.value)}
                  className="tabular-nums"
                />
              </Field>
            )}
            <Field label="Validity (days)" error={daysError} required>
              <Input type="number" inputMode="numeric" min="1" step="1" value={days} onChange={(e) => setDays(e.target.value)} className="tabular-nums" />
            </Field>
          </div>
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <Field
              label="Price (IDR)"
              error={priceError}
              hint={priceError ? undefined : perMillion ? `${perMillion} per 1M tokens` : priceNum > 0 ? idr(priceNum) : undefined}
              required
            >
              <Input type="number" inputMode="numeric" min="1" step="1" value={price} onChange={(e) => setPrice(e.target.value)} className="tabular-nums" />
            </Field>
            <Field label="Sort" error={sortError} hint={sortError ? undefined : "Lowest shows first."}>
              <Input type="number" inputMode="numeric" step="1" value={sort} onChange={(e) => setSort(e.target.value)} className="tabular-nums" />
            </Field>
          </div>
          {kind === "tokens" && (
            <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
              <Field
                label="Requests per minute"
                error={rpmLimitError}
                hint={rpmLimitError ? undefined : `Empty uses ${planLimit(settings.data?.rpm_limit)}.`}
              >
                <Input
                  type="number"
                  inputMode="numeric"
                  min="1"
                  step="1"
                  value={rpmLimit}
                  onChange={(e) => setRpmLimit(e.target.value)}
                  placeholder="Plan limit"
                  className="tabular-nums"
                />
              </Field>
              <Field
                label="Concurrent requests"
                error={concLimitError}
                hint={concLimitError ? undefined : `Empty uses ${planLimit(settings.data?.concurrency_limit)}.`}
              >
                <Input
                  type="number"
                  inputMode="numeric"
                  min="1"
                  step="1"
                  value={concLimit}
                  onChange={(e) => setConcLimit(e.target.value)}
                  placeholder="Plan limit"
                  className="tabular-nums"
                />
              </Field>
              <p className="text-[12px] text-fg-muted sm:col-span-2">
                A buyer keeps the highest limits among the packages bought while their package is active. The limits reset when they buy after it expires.
              </p>
            </div>
          )}
          <div className="flex items-start justify-between gap-4">
            <div className="min-w-0">
              <p id="pkg-enabled" className="text-[13px] font-medium text-fg">
                On sale
              </p>
              <p className="text-[12px] text-fg-muted">When off, the package is hidden from the portal.</p>
            </div>
            <Toggle checked={enabled} onChange={setEnabled} aria-labelledby="pkg-enabled" />
          </div>
          <div className="flex items-start justify-between gap-4">
            <div className="min-w-0">
              <p id="pkg-featured" className="text-[13px] font-medium text-fg">
                Mark as recommended
              </p>
              <p className="text-[12px] text-fg-muted">The portal and the public page show a Recommended label on this package.</p>
            </div>
            <Toggle checked={featured} onChange={setFeatured} aria-labelledby="pkg-featured" />
          </div>
          {save.isError && <ErrorBanner message={`Couldn't save package. ${errorText(save.error)}`} />}
        </div>
        <ModalFooter>
          <Button type="button" variant="ghost" onClick={onClose} disabled={save.isPending}>
            Cancel
          </Button>
          <Button type="submit" disabled={save.isPending}>
            {save.isPending ? <Loader2 className="animate-spin" aria-hidden="true" /> : <Check aria-hidden="true" />}
            {pkg ? "Save" : "Add"}
          </Button>
        </ModalFooter>
      </form>
    </Modal>
  );
}

// ─── Overview ───────────────────────────────────────────────────────────────

// Days arrive as UTC dates; midnight UTC falls on the same date in the
// server zone the chart labels use.
const dayMs = (d: { day: string }) => Date.parse(`${d.day}T00:00:00Z`);

function OverviewPanel() {
  const overview = useQuery({ queryKey: QK_OVERVIEW, queryFn: api.getTokenOverview, refetchInterval: REFETCH_MS });

  if (overview.isLoading) {
    return (
      <LoadingRegion label="Loading token package overview" className="space-y-4">
        <Skeleton className="h-[104px] w-full rounded-2xl" />
        <Skeleton className="h-[260px] w-full rounded-2xl" />
      </LoadingRegion>
    );
  }
  if (!overview.data) {
    return <ErrorBanner message={`Couldn't load the overview. ${errorText(overview.error)}`} />;
  }
  return <OverviewBody o={overview.data} stale={overview.isError ? errorText(overview.error) : null} />;
}

function OverviewBody({ o, stale }: { o: TokenOverview; stale: string | null }) {
  return (
    <div className="space-y-4">
      {stale && <ErrorBanner message={`The last refresh failed, so these numbers may be out of date. ${stale}`} />}
      <KpiGrid cols={4} label="Token package totals">
        <Kpi
          icon={Coins}
          label="Unused tokens"
          value={exactTokens(o.unused_tokens)}
          hint="Left on family balances that have not expired"
        />
        <Kpi
          icon={Users}
          label="Users with token keys"
          value={count(o.subscribers_total)}
          hint={`${count(o.subscribers_active)} with an active key · ${count(o.token_keys_total)} ${o.token_keys_total === 1 ? "key" : "keys"} in all${
            o.subscribers_disabled > 0 ? ` · ${count(o.subscribers_disabled)} with every key disabled` : ""
          }`}
        />
        <Kpi
          icon={BarChart3}
          label={`Tokens used, last ${o.range_days} days`}
          value={exactTokens(o.used_tokens_range)}
          hint={`${exactTokens(o.used_tokens_total)} since the first package`}
        />
        <UpstreamCostKpi cost={o.upstream_cost} rangeDays={o.range_days} />
      </KpiGrid>
      <UpstreamCostNote cost={o.upstream_cost} />
      <ChartCard
        title="Token usage per day"
        icon={BarChart3}
        subtitle={`Prompt plus completion tokens of every token package key, last ${o.range_days} days (UTC days).`}
      >
        <TimeBars
          data={o.daily}
          x={dayMs}
          xFormat={dayLabel}
          format={exactTokens}
          label={`Token package usage per day, last ${o.range_days} days`}
          height={220}
          series={[{ key: "tokens", label: "Tokens", color: "var(--color-accent-500)", value: (d) => d.tokens }]}
        />
      </ChartCard>
    </div>
  );
}

/** Dollars with enough decimals that a few cents of upstream cost still show. */
function costUSD(n: number): string {
  const digits = n !== 0 && Math.abs(n) < 10 ? 4 : 2;
  return `$${n.toLocaleString("en-US", { minimumFractionDigits: 2, maximumFractionDigits: digits })}`;
}

/**
 * What the operator paid upstream for token package usage, before markup.
 * Provider names come from the usage rows, so spend that fell back to another
 * provider is named instead of being counted as a6api.
 */
function UpstreamCostKpi({ cost, rangeDays }: { cost: TokenUpstreamCost | undefined; rangeDays: number }) {
  if (!cost) return null;
  const names = cost.providers.map((p) => p.provider).join(", ");
  return (
    <Kpi
      icon={Wallet}
      label={names ? `Paid to ${names}` : "Paid upstream"}
      value={costUSD(cost.total_usd)}
      hint={`Before markup · ${costUSD(cost.range_usd)} last ${rangeDays} days`}
    />
  );
}

/** Says which requests the upstream total leaves out or still estimates, when there are any. */
function UpstreamCostNote({ cost }: { cost: TokenUpstreamCost | undefined }) {
  if (!cost || (cost.pending_requests === 0 && cost.unpriced_requests === 0)) return null;
  return (
    <p className="text-[12.5px] text-fg-muted">
      {cost.unpriced_requests > 0 &&
        `${count(cost.unpriced_requests)} ${cost.unpriced_requests === 1 ? "request has" : "requests have"} no upstream cost recorded, so the amount paid leaves them out. `}
      {cost.pending_requests > 0 &&
        `${count(cost.pending_requests)} ${cost.pending_requests === 1 ? "request still uses" : "requests still use"} the provisional ceiling price until the provider's usage log settles ${cost.pending_requests === 1 ? "it" : "them"}.`}
    </p>
  );
}

// ─── Users ──────────────────────────────────────────────────────────────────

const USERS_PER_PAGE = 20;
const tokenUserKey = (sub: string) => ["token-user", sub] as const;

/** One line per family balance of a key: tokens left and expiry. */
function KeyBalanceLines({ families }: { families: TokenKeyFamily[] }) {
  if (families.length === 0) return <span className="text-fg-muted">No balance</span>;
  return (
    <ul className="space-y-1">
      {families.map((f) => (
        <li key={f.id} className="grid grid-cols-[minmax(0,1fr)_auto] gap-x-4 tabular-nums">
          <span className={cn("truncate", f.active ? "text-fg" : "text-fg-muted")}>
            {f.name || "Deleted family"} <span className="font-semibold">{exactTokens(f.tokens_left)}</span>
          </span>
          <span className="text-right text-[12px] text-fg-muted">
            {f.active ? `until ${dateID(f.expires_at, true)}` : `expired ${dateID(f.expires_at, true)}`}
          </span>
        </li>
      ))}
    </ul>
  );
}

function UsersPanel() {
  const [search, setSearch] = useState("");
  const [q, setQ] = useState("");
  const [page, setPage] = useState(1);
  // Search hits the server, so wait for the typing to stop.
  useEffect(() => {
    const t = setTimeout(() => {
      setQ(search.trim());
      setPage(1);
    }, 300);
    return () => clearTimeout(t);
  }, [search]);

  const users = useQuery({
    queryKey: [...QK_USERS, q, page],
    queryFn: () => api.listTokenUsers({ q, page, limit: USERS_PER_PAGE }),
    refetchInterval: REFETCH_MS,
    placeholderData: keepPreviousData,
  });
  const [open, setOpen] = useState<string | null>(null);
  const [editing, setEditing] = useState<{ kind: "discount" | "limit"; user: TokenUserRow } | null>(null);

  const list = users.data?.users ?? [];
  const total = users.data?.total ?? 0;
  const pages = Math.max(1, Math.ceil(total / USERS_PER_PAGE));

  return (
    <Panel
      icon={Users}
      title="Token package users"
      subtitle="Everyone who holds a token key or a management key. Search an email to find any portal user, including one who hasn't bought yet, and set their discount or key limit before the first order. Open a user to see their keys, management keys and orders, to disable a key or to correct a balance."
    >
      <div className="border-b border-line px-4 py-3" role="search" aria-label="Filter users">
        <label className="relative block min-w-0 sm:w-80">
          <span className="sr-only">Search users</span>
          <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-fg-faint" strokeWidth={1.75} aria-hidden="true" />
          <Input type="search" value={search} onChange={(e) => setSearch(e.target.value)} placeholder="Search email or key" className="pl-8" />
        </label>
      </div>
      {users.isLoading ? (
        <LoadingRegion label="Loading users" className="space-y-2 p-4">
          {[0, 1, 2].map((i) => (
            <Skeleton key={i} className="h-10 w-full" />
          ))}
        </LoadingRegion>
      ) : users.isError && !users.data ? (
        <div className="p-4">
          <ErrorBanner message={`Couldn't load users. ${errorText(users.error)}`} />
        </div>
      ) : list.length === 0 ? (
        q ? (
          <EmptyState icon={Search} size="sm" title="No user matches" hint={`Nothing matches "${q}". Search by email or key, or clear the search.`} />
        ) : (
          <EmptyState icon={Users} size="sm" title="No token package users yet" hint="Users show up here once they hold a token key or a management key." />
        )
      ) : (
        <>
          <div className="overflow-x-auto" role="region" aria-label="Token package users table" tabIndex={0}>
            <table className="w-full min-w-[960px] text-[13px]">
              <thead>
                <tr className={THEAD}>
                  <th scope="col" className={TH}>User</th>
                  <th scope="col" className={TH}>Token keys</th>
                  <th scope="col" className={cn(TH, "text-right")}>Management keys</th>
                  <th scope="col" className={cn(TH, "text-right")}>Spend, 30 days</th>
                  <th scope="col" className={cn(TH, "text-right")}>Discount</th>
                  <th scope="col" className={cn(TH, "text-right")}>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {list.map((u) => {
                  const owner = u.email || u.google_sub;
                  const isOpen = open === u.google_sub;
                  const detailId = `token-user-${u.google_sub}`;
                  return (
                    <Fragment key={u.google_sub}>
                      <tr className="transition-colors hover:bg-hover">
                        <td className="px-4 py-2.5">
                          <button
                            type="button"
                            onClick={() => setOpen(isOpen ? null : u.google_sub)}
                            aria-expanded={isOpen}
                            aria-controls={detailId}
                            className="inline-flex items-center gap-1.5 rounded text-left text-fg underline-offset-2 hover:underline focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500"
                          >
                            <ChevronRight className={cn("h-3.5 w-3.5 shrink-0 text-fg-muted transition-transform", isOpen && "rotate-90")} aria-hidden="true" />
                            {owner}
                          </button>
                        </td>
                        <td className="px-4 py-2.5 tabular-nums">
                          <span className="text-fg">{keyLimitLabel(u.token_keys, u.token_key_limit)}</span>
                          <span className="block text-[12px] text-fg-muted">{count(u.active_keys)} active</span>
                        </td>
                        <td className="px-4 py-2.5 text-right tabular-nums text-fg">{count(u.management_keys)}</td>
                        <td className="px-4 py-2.5 text-right tabular-nums text-fg">{idr(u.spend_30d_idr)}</td>
                        <td className="px-4 py-2.5 text-right tabular-nums">
                          {u.discount_pct > 0 ? <span className="font-medium text-ok">{u.discount_pct}%</span> : <span className="text-fg-muted">None</span>}
                        </td>
                        <td className="px-4 py-2.5">
                          <div className="flex justify-end gap-2">
                            <Button variant="secondary" onClick={() => setEditing({ kind: "discount", user: u })} aria-label={`Edit discount of ${owner}`}>
                              <Pencil aria-hidden="true" />
                              Discount
                            </Button>
                            <Button variant="secondary" onClick={() => setEditing({ kind: "limit", user: u })} aria-label={`Edit key limit of ${owner}`}>
                              <Pencil aria-hidden="true" />
                              Key limit
                            </Button>
                          </div>
                        </td>
                      </tr>
                      {isOpen && (
                        <tr id={detailId}>
                          <td colSpan={6} className="bg-subtle/50 p-0">
                            <UserDetail sub={u.google_sub} owner={owner} />
                          </td>
                        </tr>
                      )}
                    </Fragment>
                  );
                })}
              </tbody>
            </table>
          </div>
          <TablePagination page={page} pages={pages} total={total} onPage={setPage} label="User pages" />
        </>
      )}
      {editing?.kind === "discount" && <DiscountModal user={editing.user} onClose={() => setEditing(null)} />}
      {editing?.kind === "limit" && <KeyLimitModal user={editing.user} onClose={() => setEditing(null)} />}
    </Panel>
  );
}

const SUB_TH = "px-3 py-2 font-medium";

/** A user's token keys, management keys and orders. */
function UserDetail({ sub, owner }: { sub: string; owner: string }) {
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const detail = useQuery({ queryKey: tokenUserKey(sub), queryFn: () => api.getTokenUser(sub) });
  const [adjusting, setAdjusting] = useState<TokenKeyView | null>(null);

  const refresh = () => {
    qc.invalidateQueries({ queryKey: tokenUserKey(sub) });
    qc.invalidateQueries({ queryKey: QK_USERS });
    qc.invalidateQueries({ queryKey: QK_OVERVIEW });
  };
  // The endpoints flip the current state, so one toggle at a time keeps the
  // result predictable.
  const toggleKey = useMutation({
    mutationFn: (id: string) => api.toggleTokenKey(id),
    onSuccess: (res) => {
      toast.success(res.disabled ? "Token key disabled" : "Token key enabled again");
      refresh();
    },
    onError: (e) => toast.error("Couldn't change key status", errorText(e)),
  });
  const toggleMgmt = useMutation({
    mutationFn: (id: string) => api.toggleManagementKey(id),
    onSuccess: (res) => {
      toast.success(res.disabled ? "Management key disabled" : "Management key enabled again");
      refresh();
    },
    onError: (e) => toast.error("Couldn't change key status", errorText(e)),
  });

  const onToggleKey = async (k: TokenKeyView) => {
    if (!k.disabled) {
      const ok = await confirm({
        title: `Disable token key ${k.display}?`,
        description: `Every request with this key is refused at once, and ${owner} cannot enable it again. Its tokens and expiry stay as they are.`,
        confirmLabel: "Disable key",
        tone: "danger",
      });
      if (!ok) return;
    }
    toggleKey.mutate(k.id);
  };
  const onToggleMgmt = async (k: ManagementKeyView) => {
    if (!k.disabled) {
      const ok = await confirm({
        title: `Disable management key ${k.display}?`,
        description: `${owner} can no longer buy packages or manage token keys through the API with it. Their token keys keep working.`,
        confirmLabel: "Disable key",
        tone: "danger",
      });
      if (!ok) return;
    }
    toggleMgmt.mutate(k.id);
  };

  if (detail.isLoading) {
    return (
      <LoadingRegion label="Loading user" className="space-y-2 p-4">
        <Skeleton className="h-10 w-full" />
        <Skeleton className="h-10 w-full" />
      </LoadingRegion>
    );
  }
  if (detail.isError || !detail.data) {
    return (
      <div className="p-4">
        <ErrorBanner message={`Couldn't load this user. ${errorText(detail.error)}`} />
      </div>
    );
  }
  const d = detail.data;
  const keys = d.token_keys ?? [];
  const mgmt = d.management_keys ?? [];
  const orders = d.orders ?? [];
  const busy = toggleKey.isPending || toggleMgmt.isPending;

  return (
    <div className="space-y-5 px-4 py-4">
      <section aria-labelledby={`${sub}-keys`}>
        <h3 id={`${sub}-keys`} className="mb-2 flex items-center gap-1.5 text-[13px] font-medium text-fg">
          <Coins className="h-3.5 w-3.5 text-fg-muted" aria-hidden="true" />
          Token keys
        </h3>
        {keys.length === 0 ? (
          <p className="text-[12.5px] text-fg-muted">No token keys.</p>
        ) : (
          <div className="overflow-x-auto rounded-xl border border-line bg-surface">
            <table className="w-full min-w-[720px] text-[13px]">
              <thead>
                <tr className={THEAD}>
                  <th scope="col" className={SUB_TH}>Key</th>
                  <th scope="col" className={SUB_TH}>Tokens left per family</th>
                  <th scope="col" className={SUB_TH}>Status</th>
                  <th scope="col" className={cn(SUB_TH, "text-right")}><span className="sr-only">Actions</span></th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {keys.map((k) => {
                  const st = keyStatus(k);
                  const families = sortFamilies(k.families);
                  return (
                    <tr key={k.id} className="align-top">
                      <td className="px-3 py-2">
                        <p className="max-w-52 truncate text-fg">{k.name.trim() || "Unnamed key"}</p>
                        <p className="font-mono text-[12px] text-fg-muted">{k.display}</p>
                      </td>
                      <td className="min-w-[260px] px-3 py-2">
                        <KeyBalanceLines families={families} />
                      </td>
                      <td className="px-3 py-2">
                        <Badge tone={KEY_STATUS_TONE[st]}>{st === "disabled" ? "Disabled by owner" : KEY_STATUS_LABEL[st]}</Badge>
                      </td>
                      <td className="px-3 py-2">
                        <div className="flex justify-end gap-2">
                          <Button variant="secondary" onClick={() => setAdjusting(k)} disabled={families.length === 0} aria-label={`Adjust tokens of ${k.display}`}>
                            <SlidersHorizontal aria-hidden="true" />
                            Adjust tokens
                          </Button>
                          <Button
                            variant={k.disabled ? "ghost" : "danger"}
                            onClick={() => onToggleKey(k)}
                            disabled={busy}
                            aria-label={`${k.disabled ? "Enable" : "Disable"} ${k.display}`}
                          >
                            {toggleKey.isPending && toggleKey.variables === k.id ? <Loader2 className="animate-spin" aria-hidden="true" /> : <Power aria-hidden="true" />}
                            {k.disabled ? "Enable" : "Disable"}
                          </Button>
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <section aria-labelledby={`${sub}-mgmt`}>
        <h3 id={`${sub}-mgmt`} className="mb-2 flex items-center gap-1.5 text-[13px] font-medium text-fg">
          <KeyRound className="h-3.5 w-3.5 text-fg-muted" aria-hidden="true" />
          Management keys
        </h3>
        {mgmt.length === 0 ? (
          <p className="text-[12.5px] text-fg-muted">No management keys. This user buys in the portal only.</p>
        ) : (
          <ul className="divide-y divide-line rounded-xl border border-line bg-surface">
            {mgmt.map((k) => (
              <li key={k.id} className="flex flex-wrap items-center justify-between gap-3 px-3 py-2.5 text-[13px]">
                <div className="min-w-0">
                  <p className="text-fg">
                    {k.name.trim() || "Unnamed key"} <span className="font-mono text-[12px] text-fg-muted">{k.display}</span>
                  </p>
                  <p className="text-[12px] tabular-nums text-fg-muted">
                    {k.last_used_at && new Date(k.last_used_at).getFullYear() > 2000 ? `Last used ${formatDateTime(k.last_used_at)}` : "Never used"} · created {dateID(k.created_at, true)}
                  </p>
                </div>
                <div className="flex items-center gap-2">
                  {k.admin_disabled ? (
                    <Badge tone="danger">Disabled by admin</Badge>
                  ) : k.disabled ? (
                    <Badge tone="danger">Disabled</Badge>
                  ) : (
                    <Badge tone="success">Active</Badge>
                  )}
                  <Button variant={k.disabled ? "ghost" : "danger"} onClick={() => onToggleMgmt(k)} disabled={busy} aria-label={`${k.disabled ? "Enable" : "Disable"} management key ${k.display}`}>
                    <Power aria-hidden="true" />
                    {k.disabled ? "Enable" : "Disable"}
                  </Button>
                </div>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section aria-labelledby={`${sub}-orders`}>
        <h3 id={`${sub}-orders`} className="mb-2 flex items-center gap-1.5 text-[13px] font-medium text-fg">
          <Receipt className="h-3.5 w-3.5 text-fg-muted" aria-hidden="true" />
          Orders
        </h3>
        {orders.length === 0 ? (
          <p className="text-[12.5px] text-fg-muted">No token package orders from this user.</p>
        ) : (
          <UserOrders orders={orders} />
        )}
      </section>

      {adjusting && <AdjustTokensModal tokenKey={adjusting} owner={owner} sub={sub} onClose={() => setAdjusting(null)} />}
    </div>
  );
}

function UserOrders({ orders }: { orders: TokenOrderView[] }) {
  const { paged, page, pages, setPage, total } = useClientPagination(orders, 10);
  return (
    <div className="overflow-hidden rounded-xl border border-line bg-surface">
      <div className="overflow-x-auto">
        <table className="w-full min-w-[820px] text-[13px]">
          <thead>
            <tr className={THEAD}>
              <th scope="col" className={SUB_TH}>Date</th>
              <th scope="col" className={SUB_TH}>Package</th>
              <th scope="col" className={SUB_TH}>Source</th>
              <th scope="col" className={SUB_TH}>Payment</th>
              <th scope="col" className={cn(SUB_TH, "text-right")}>Normal</th>
              <th scope="col" className={cn(SUB_TH, "text-right")}>Discount</th>
              <th scope="col" className={cn(SUB_TH, "text-right")}>Paid</th>
              <th scope="col" className={SUB_TH}>Status</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-line">
            {paged.map((o) => (
              <tr key={o.id}>
                <td className="whitespace-nowrap px-3 py-2 tabular-nums text-fg-muted">{dateID(o.created_at, true)}</td>
                <td className="px-3 py-2 text-fg">{o.package_name || "Deleted package"}</td>
                <td className="px-3 py-2 text-fg">{sourceLabel(o.source)}</td>
                <td className="whitespace-nowrap px-3 py-2 text-fg">{payMethodLabel(o.pay_method)}</td>
                <td className="px-3 py-2 text-right tabular-nums text-fg-muted">{idr(o.normal_idr)}</td>
                <td className="px-3 py-2 text-right tabular-nums">
                  {o.discount_pct > 0 ? `${o.discount_pct}%` : !o.coupon_code && <span className="text-fg-muted">None</span>}
                  {o.coupon_code && <p className="text-[12px] text-fg-muted"><span className="font-mono">{o.coupon_code}</span> -{idr(o.coupon_idr ?? 0)}</p>}
                </td>
                <td className="px-3 py-2 text-right font-medium tabular-nums text-fg">{idr(o.amount_idr)}</td>
                <td className="px-3 py-2">
                  <Badge tone={ORDER_STATUS_TONE[o.status] ?? "neutral"}>{ORDER_STATUS_LABEL[o.status] ?? o.status}</Badge>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <TablePagination page={page} pages={pages} total={total} onPage={setPage} label="Order pages" />
    </div>
  );
}

/** Percent off every Token Package the user buys, from the next order on. */
function DiscountModal({ user, onClose }: { user: TokenUserRow; onClose: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [value, setValue] = useState(String(user.discount_pct ?? 0));
  const [reason, setReason] = useState("");
  const [touched, setTouched] = useState(false);
  const valueErr = discountError(value);
  const reasonErr = reasonError(reason);
  const owner = user.email || user.google_sub;
  const save = useMutation({
    mutationFn: () => api.setTokenUserDiscount(user.google_sub, { discount_pct: Number(value.trim()), reason: reason.trim() }),
    onSuccess: (res) => {
      toast.success("Discount saved", `${owner} gets ${res.discount_pct}% off from the next order.`);
      qc.invalidateQueries({ queryKey: QK_USERS });
      qc.invalidateQueries({ queryKey: tokenUserKey(user.google_sub) });
      onClose();
    },
  });
  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    setTouched(true);
    if (valueErr || reasonErr || save.isPending) return;
    save.mutate();
  };
  return (
    <Modal
      open
      onClose={save.isPending ? () => {} : onClose}
      title="Edit discount"
      subtitle={`Percent off every Token Package ${owner} buys, in the portal or by API. Past orders and an open checkout keep their price.`}
    >
      <form onSubmit={onSubmit} noValidate>
        <div className="space-y-4 px-5 py-4">
          <Field label="Discount (%)" error={touched || value !== String(user.discount_pct ?? 0) ? valueErr : null} hint={`0 to ${DISCOUNT_MAX}. Now ${user.discount_pct ?? 0}%.`} required>
            <Input type="number" inputMode="numeric" min="0" max={DISCOUNT_MAX} step="1" value={value} onChange={(e) => setValue(e.target.value)} className="tabular-nums" autoFocus />
          </Field>
          <Field label="Reason" error={touched ? reasonErr : null} hint="Saved to the audit log." required>
            <Input value={reason} onChange={(e) => setReason(e.target.value)} placeholder="reseller agreement, December" maxLength={REASON_MAX} autoComplete="off" />
          </Field>
          {save.isError && <ErrorBanner message={`Couldn't save the discount. ${errorText(save.error)}`} />}
        </div>
        <ModalFooter>
          <Button type="button" variant="ghost" onClick={onClose} disabled={save.isPending}>Cancel</Button>
          <Button type="submit" disabled={save.isPending}>
            {save.isPending ? <Loader2 className="animate-spin" aria-hidden="true" /> : <Check aria-hidden="true" />}
            Save discount
          </Button>
        </ModalFooter>
      </form>
    </Modal>
  );
}

/** How many token keys the user may hold. Lowering it blocks new keys only. */
function KeyLimitModal({ user, onClose }: { user: TokenUserRow; onClose: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const [value, setValue] = useState(String(user.token_key_limit ?? 0));
  const [reason, setReason] = useState("");
  const [touched, setTouched] = useState(false);
  const valueErr = keyLimitError(value);
  const reasonErr = reasonError(reason);
  const owner = user.email || user.google_sub;
  const next = valueErr ? null : Number(value.trim());
  const save = useMutation({
    mutationFn: () => api.setTokenUserKeyLimit(user.google_sub, { token_key_limit: Number(value.trim()), reason: reason.trim() }),
    onSuccess: (res) => {
      toast.success("Key limit saved", `${owner} may hold ${effectiveKeyLimit(res.token_key_limit).toLocaleString("en-US")} token keys.`);
      qc.invalidateQueries({ queryKey: QK_USERS });
      qc.invalidateQueries({ queryKey: tokenUserKey(user.google_sub) });
      onClose();
    },
  });
  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    setTouched(true);
    if (valueErr || reasonErr || save.isPending) return;
    save.mutate();
  };
  return (
    <Modal
      open
      onClose={save.isPending ? () => {} : onClose}
      title="Edit key limit"
      subtitle={`How many token keys ${owner} may hold. Now ${keyLimitLabel(user.token_keys, user.token_key_limit)}.`}
    >
      <form onSubmit={onSubmit} noValidate>
        <div className="space-y-4 px-5 py-4">
          <Field
            label="Token key limit"
            error={touched || value !== String(user.token_key_limit ?? 0) ? valueErr : null}
            hint={`0 uses the default of ${KEY_LIMIT_DEFAULT}. Otherwise 1 to ${KEY_LIMIT_MAX.toLocaleString("en-US")}.`}
            required
          >
            <Input type="number" inputMode="numeric" min="0" max={KEY_LIMIT_MAX} step="1" value={value} onChange={(e) => setValue(e.target.value)} className="tabular-nums" autoFocus />
          </Field>
          {next != null && (
            <div className="flex items-center justify-between rounded-xl border border-line bg-subtle px-4 py-3 text-[13px]">
              <span className="text-fg-muted">After saving</span>
              <span className="font-semibold tabular-nums text-fg">{keyLimitLabel(user.token_keys, next)}</span>
            </div>
          )}
          {next != null && user.token_keys > effectiveKeyLimit(next) && (
            <p className="text-[12.5px] text-fg">
              This is below the {count(user.token_keys)} keys the user already holds. Those keys keep working; new keys are refused until the count drops below the limit.
            </p>
          )}
          <Field label="Reason" error={touched ? reasonErr : null} hint="Saved to the audit log." required>
            <Input value={reason} onChange={(e) => setReason(e.target.value)} placeholder="reseller with many customers" maxLength={REASON_MAX} autoComplete="off" />
          </Field>
          {save.isError && <ErrorBanner message={`Couldn't save the key limit. ${errorText(save.error)}`} />}
        </div>
        <ModalFooter>
          <Button type="button" variant="ghost" onClick={onClose} disabled={save.isPending}>Cancel</Button>
          <Button type="submit" disabled={save.isPending}>
            {save.isPending ? <Loader2 className="animate-spin" aria-hidden="true" /> : <Check aria-hidden="true" />}
            Save limit
          </Button>
        </ModalFooter>
      </form>
    </Modal>
  );
}

const MAX_TOKENS_LEFT = 1_000_000_000_000;

type AdjustMode = "add" | "remove" | "set";

const ADJUST_MODES: { value: AdjustMode; label: string }[] = [
  { value: "add", label: "Add" },
  { value: "remove", label: "Remove" },
  { value: "set", label: "Set balance" },
];

/**
 * Adds tokens to one family balance of a token key, removes them, or sets
 * that balance. Add and Remove send a delta, so usage while the dialog is open
 * does not change what is added. Set sends the balance; the server adds the
 * family's usage at that moment to get the new limit.
 */
function AdjustTokensModal({ tokenKey, owner, sub, onClose }: { tokenKey: TokenKeyView; owner: string; sub: string; onClose: () => void }) {
  const qc = useQueryClient();
  const toast = useToast();
  const balances = sortFamilies(tokenKey.families);
  const [familyId, setFamilyId] = useState(() => (balances.find((b) => b.active) ?? balances[0])?.id ?? "");
  const bal = balances.find((b) => b.id === familyId);
  const current = bal?.tokens_left ?? 0;
  const used = bal ? Math.max(0, bal.tokens_total - bal.tokens_left) : 0;
  const [mode, setMode] = useState<AdjustMode>("add");
  const [amount, setAmount] = useState("");
  const [reason, setReason] = useState("");
  const [idem, setIdem] = useState(() => crypto.randomUUID());
  const [touched, setTouched] = useState(false);

  const amountStr = amount.trim();
  const whole = /^\d+$/.test(amountStr);
  const n = whole ? Number(amountStr) : NaN;
  const after = mode === "add" ? current + n : mode === "remove" ? current - n : n;

  let amountError: string | null = null;
  if (!whole || n > MAX_TOKENS_LEFT) amountError = mode === "set" ? "Enter a whole number of tokens, 0 or more." : "Enter a whole number of tokens.";
  else if (mode !== "set" && n === 0) amountError = "Enter more than 0 tokens.";
  else if (mode === "remove" && n > current) amountError = `Only ${exactTokens(current)} tokens are left, so at most that many can be removed.`;
  else if (after === 0 && used === 0) amountError = "This balance has used no tokens, so 0 left would make it unlimited. Disable the key instead.";
  else if (after > MAX_TOKENS_LEFT) amountError = "That balance is too large.";
  const unchanged = !amountError && mode === "set" && n === current;
  const reasonErr = touched && !reason.trim() ? "Write why the balance changes. It is saved to the audit log." : null;

  const save = useMutation({
    mutationFn: () =>
      api.adjustTokenKey(tokenKey.id, {
        ...(mode === "set" ? { tokens_left: n } : { delta_tokens: mode === "add" ? n : -n }),
        family_id: familyId,
        reason: reason.trim(),
        idempotency_key: idem,
      }),
    onSuccess: (res) => {
      toast.success(
        "Tokens adjusted",
        `${tokenKey.display} now has ${exactTokens(res.adjustment.tokens_left_after)} ${bal?.name ?? ""} tokens left.`,
      );
      qc.invalidateQueries({ queryKey: tokenUserKey(sub) });
      qc.invalidateQueries({ queryKey: QK_USERS });
      qc.invalidateQueries({ queryKey: QK_OVERVIEW });
      onClose();
    },
  });

  // A new mode or amount is a new request, not a retry of the last one.
  const edit = (fn: () => void) => {
    fn();
    setIdem(crypto.randomUUID());
    save.reset();
  };

  const onSubmit = (e: FormEvent) => {
    e.preventDefault();
    setTouched(true);
    if (!bal || amountError || !reason.trim() || unchanged || save.isPending) return;
    save.mutate();
  };

  return (
    <Modal open onClose={save.isPending ? () => {} : onClose} title="Adjust tokens" subtitle={`Add or remove tokens in one family balance of key ${tokenKey.display} (${owner}). Use this to correct a balance, not to sell a package.`}>
      <form onSubmit={onSubmit} noValidate>
        <div className="space-y-4 px-5 py-4">
          <Field
            label="Family"
            hint={balances.length > 1 ? "Each family has its own balance. Only the chosen one changes." : undefined}
            required
          >
            <Select value={familyId} onChange={(e) => edit(() => setFamilyId(e.target.value))} disabled={balances.length < 2}>
              {balances.map((b) => (
                <option key={b.id} value={b.id}>
                  {b.name || "Deleted family"}: {exactTokens(b.tokens_left)} left{b.active ? "" : ", expired"}
                </option>
              ))}
            </Select>
          </Field>
          <SegmentedControl value={mode} onChange={(m) => edit(() => setMode(m))} options={ADJUST_MODES} label="Adjustment type" />
          <Field
            label={mode === "add" ? "Tokens to add" : mode === "remove" ? "Tokens to remove" : "Tokens left"}
            error={touched || amountStr !== "" ? amountError : null}
            hint={
              mode === "set"
                ? `${exactTokens(used)} tokens used in this family so far. The new limit is used plus tokens left.`
                : `${exactTokens(current)} tokens left now.`
            }
            required
          >
            <Input
              type="number"
              inputMode="numeric"
              min="0"
              step="1"
              value={amount}
              onChange={(e) => edit(() => setAmount(e.target.value))}
              className="tabular-nums"
              autoFocus
            />
          </Field>
          {!amountError && (
            <div className="flex items-center justify-between rounded-xl border border-line bg-subtle px-4 py-3 text-[13px]">
              <span className="text-fg-muted">Tokens left</span>
              <span className="font-semibold tabular-nums text-fg">
                {exactTokens(current)} → {exactTokens(after)}
              </span>
            </div>
          )}
          {unchanged && touched && <p className="text-[12.5px] text-fg-muted">The balance is already {exactTokens(current)} tokens.</p>}
          {bal && !bal.active && (
            <p className="text-[12.5px] text-fg-muted">
              This family balance has expired. The key cannot spend these tokens, and they are dropped when the next package of this family starts a new period.
            </p>
          )}
          <Field label="Reason" error={reasonErr} required>
            <Input value={reason} onChange={(e) => setReason(e.target.value)} placeholder="refund for failed requests" maxLength={500} autoComplete="off" />
          </Field>
          {save.isError && <ErrorBanner message={`Couldn't adjust tokens. ${errorText(save.error)}`} />}
        </div>
        <ModalFooter>
          <Button type="button" variant="ghost" onClick={onClose} disabled={save.isPending}>
            Cancel
          </Button>
          <Button type="submit" disabled={save.isPending || unchanged}>
            {save.isPending ? <Loader2 className="animate-spin" aria-hidden="true" /> : <Check aria-hidden="true" />}
            {mode === "add" ? "Add tokens" : mode === "remove" ? "Remove tokens" : "Set balance"}
          </Button>
        </ModalFooter>
      </form>
    </Modal>
  );
}
