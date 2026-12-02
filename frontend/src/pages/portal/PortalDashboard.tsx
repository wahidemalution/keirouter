import { useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import {
  fetchPortalStatus, fetchPortalTopups, fetchPortalUsage, createPortalKey, getPortalTokenStatus,
} from "../../lib/api";
import { formatCostUSD, formatTokens } from "../../lib/format";
import { portal } from "../../lib/portalRoutes";
import { Badge } from "../../components/ui";
import {
  BudgetProgress, DateFilter, LoadError, OverviewSection, PageHeader, PanelCard, RevealPanel, SetupCard, Spinner, TEXT_LINK,
} from "./components";
import { TOKEN_STATUS_QK, formatDate } from "./tokenPackage";

/** A link at the foot of a product panel. */
function FootLink({ to, children }: { to: string; children: ReactNode }) {
  return (
    <Link to={to} className={`inline-flex min-h-11 items-center font-mono text-[13px] ${TEXT_LINK}`}>
      {children} →
    </Link>
  );
}

/** The big figure over its bar. */
function Figure({ label, value }: { label: string; value: string }) {
  return (
    <div>
      <p className="text-[12.5px] text-fg-muted">{label}</p>
      <p className="mt-0.5 tk-display text-[24px] tabular-nums text-fg">{value}</p>
    </div>
  );
}

function PaygPanel() {
  const payg = useQuery({ queryKey: ["portal-topups"], queryFn: fetchPortalTopups, retry: false });
  const balance = payg.data?.balance;
  const limited = !!balance && balance.limit_usd > 0;
  const left = Math.max(0, balance?.usd_remaining ?? 0);

  return (
    <PanelCard
      title="AI PAYG"
      action={limited ? <Badge tone={left > 0 ? "success" : "danger"}>{left > 0 ? "Active" : "Used up"}</Badge> : undefined}
    >
      <div className="space-y-4 px-4 pb-2 lg:px-6">
        {payg.isLoading ? (
          <Spinner label="Loading balance" />
        ) : payg.isError ? (
          <p className="text-[13px] text-bad">Balance not available right now.</p>
        ) : limited ? (
          <>
            <Figure label="Credit remaining" value={formatCostUSD(left)} />
            <BudgetProgress
              label="Credit"
              used={balance.spent_usd}
              limit={balance.limit_usd}
              pct={(balance.spent_usd / balance.limit_usd) * 100}
              alert={left <= 0}
              remaining={left}
              format={formatCostUSD}
            />
          </>
        ) : (
          <Figure label="Credit remaining" value="No limit" />
        )}
        <div className="flex flex-wrap gap-x-6">
          <FootLink to={portal("/key")}>Overview</FootLink>
          <FootLink to={portal("/topup")}>Top up</FootLink>
        </div>
      </div>
    </PanelCard>
  );
}

function TokenPanel() {
  const token = useQuery({ queryKey: TOKEN_STATUS_QK, queryFn: getPortalTokenStatus, retry: false });
  const st = token.data;
  const left = st ? Math.max(0, st.limit_tokens - st.used_tokens) : 0;
  // The bar measures this period's grant. Without it (unknown, or an older
  // server) the all-time limit would mislead, so no bar is drawn, as on the
  // Token Package page.
  const granted = st?.period_tokens ?? 0;

  return (
    <PanelCard
      title="Token Package"
      action={
        st?.exists ? (
          st.disabled ? <Badge tone="danger">Disabled</Badge> : st.active ? <Badge tone="success">Active</Badge> : <Badge tone="danger">Expired</Badge>
        ) : undefined
      }
    >
      <div className="space-y-4 px-4 pb-2 lg:px-6">
        {token.isLoading ? (
          <Spinner label="Loading package" />
        ) : token.isError || !st ? (
          <p className="text-[13px] text-bad">Package not available right now.</p>
        ) : !st.exists ? (
          <p className="text-[13px] text-fg-muted">
            No package yet. A package is a separate key with its own token balance.
          </p>
        ) : !st.active ? (
          <p className="text-[13px] text-fg-muted">
            Expired on <span className="tabular-nums">{formatDate(st.expires_at)}</span>. Tokens left at expiry are forfeited.
          </p>
        ) : (
          <>
            <div className="grid grid-cols-2 gap-4">
              <Figure label="Tokens left" value={formatTokens(left)} />
              <Figure label="Expires" value={formatDate(st.expires_at)} />
            </div>
            {granted > 0 && (
              <BudgetProgress
                label="Tokens"
                used={Math.max(0, granted - left)}
                limit={granted}
                pct={((granted - left) / granted) * 100}
                alert={left <= 0}
                remaining={left}
                format={formatTokens}
              />
            )}
          </>
        )}
        <div className="flex flex-wrap gap-x-6">
          {st?.exists && <FootLink to={portal("/token")}>Overview</FootLink>}
          {!st?.disabled && <FootLink to={portal("/token/buy")}>{st?.exists ? "Buy package" : "Buy a package"}</FootLink>}
        </div>
      </div>
    </PanelCard>
  );
}

/** What is left in each product, side by side. */
function ProductBalances() {
  return (
    <div className="tk-split lg:grid-cols-2">
      <PaygPanel />
      <TokenPanel />
    </div>
  );
}

export function PortalDashboardPage() {
  const queryClient = useQueryClient();
  const [days, setDays] = useState(30);
  const [createdKey, setCreatedKey] = useState("");

  const { data: status, isLoading: statusLoading } = useQuery({
    queryKey: ["portal-status"],
    queryFn: fetchPortalStatus,
    retry: false,
  });

  const create = useMutation({
    mutationFn: createPortalKey,
    onSuccess: (res) => {
      setCreatedKey(res.key);
      queryClient.invalidateQueries({ queryKey: ["portal-status"] });
    },
  });

  const usage = useQuery({
    queryKey: ["portal-usage", days],
    queryFn: () => fetchPortalUsage(days),
    enabled: !!status?.has_key,
    refetchInterval: 30000,
  });

  if (statusLoading) return <Spinner />;
  if (!status) return <LoadError message="Failed to load portal status" />;

  const handleContinue = () => {
    setCreatedKey("");
    queryClient.invalidateQueries({ queryKey: ["portal-status"] });
    queryClient.invalidateQueries({ queryKey: ["portal-key"] });
    queryClient.invalidateQueries({ queryKey: ["portal-usage"] });
  };

  if (createdKey) return <RevealPanel value={createdKey} onDone={handleContinue} doneLabel="Continue" />;

  const setup = (
    <div className="tk-page">
      <PageHeader title="Welcome" subtitle={status.email ? `Signed in as ${status.email}` : undefined} />
      <SetupCard
        provisioning={!!status.provisioning_enabled}
        description="Generate an API key on your plan and start monitoring your usage."
        onCreate={() => create.mutate()}
        creating={create.isPending}
        createError={create.error instanceof Error ? create.error.message : ""}
      />
    </div>
  );

  if (status?.has_key === false) return setup;

  // The status query normally guarantees a claimed key, but a 409 from
  // /portal/api/usage (e.g. the claim raced away) falls back to the setup card.
  const noKey =
    usage.error instanceof Error && /no api key claimed/i.test(usage.error.message);
  if (noKey) return setup;

  if (usage.isLoading) return <Spinner />;
  if (usage.isError) {
    const msg = usage.error instanceof Error ? usage.error.message : "Failed to load usage";
    return (
      <div className="tk-page">
        <PageHeader title="Dashboard" />
        <LoadError message={msg} />
      </div>
    );
  }

  const data = usage.data;
  if (!data) return <Spinner />;

  return (
    <div className="tk-page">
      <PageHeader
        title="Dashboard"
        subtitle={status.email ? `Signed in as ${status.email}` : "Both products' balances, and your AI PAYG usage."}
        action={<DateFilter days={days} onChange={setDays} />}
      />
      <ProductBalances />
      <OverviewSection d={data} days={days} />
    </div>
  );
}
