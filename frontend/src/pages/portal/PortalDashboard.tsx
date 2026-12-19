import { copy, usePublicLanguage } from "../../lib/portalCopy";
import { useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import {
  fetchPortalStatus, fetchPortalTopups, fetchPortalUsage, createPortalKey, getPortalTokenStatus,
} from "../../lib/api";
import { formatCostUSD } from "../../lib/format";
import { portal } from "../../lib/portalRoutes";
import { Badge } from "../../components/ui";
import {
  BudgetProgress, DateFilter, LoadError, OverviewSection, PageHeader, PanelCard, RevealPanel, SetupCard, Spinner, TEXT_LINK,
} from "./components";
import { TOKEN_STATUS_QK } from "./tokenPackage";

/** A link at the foot of a product panel. */
function FootLink({ to, children }: { to: string; children: ReactNode }) {
  usePublicLanguage();
  return (
    <Link to={to} className={`inline-flex min-h-11 items-center font-mono text-[13px] ${TEXT_LINK}`}>
      {children} →
    </Link>
  );
}

/** The big figure over its bar. */
function Figure({ label, value }: { label: string; value: string }) {
  usePublicLanguage();
  return (
    <div>
      <p className="text-[12.5px] text-fg-muted">{label}</p>
      <p className="mt-0.5 tk-display text-[24px] tabular-nums text-fg">{value}</p>
    </div>
  );
}

function PaygPanel() {
  usePublicLanguage();
  const payg = useQuery({ queryKey: ["portal-topups"], queryFn: fetchPortalTopups, retry: false });
  const balance = payg.data?.balance;
  const limited = !!balance && balance.limit_usd > 0;
  const left = Math.max(0, balance?.usd_remaining ?? 0);

  return (
    <PanelCard
      title="AI PAYG"
      action={limited ? <Badge tone={left > 0 ? "success" : "danger"}>{left > 0 ? copy("Aktif", "Active") : copy("Saldo habis", "Used up")}</Badge> : undefined}
    >
      <div className="space-y-4 px-4 pb-2 lg:px-6">
        {payg.isLoading ? (
          <Spinner label={copy("Memuat saldo", "Loading balance")} />
        ) : payg.isError ? (
          <p className="text-[13px] text-bad">{copy("Saldo belum dapat ditampilkan. Coba lagi nanti.", "Balance not available right now.")}</p>
        ) : limited ? (
          <>
            <Figure label={copy("Sisa saldo", "Credit remaining")} value={formatCostUSD(left)} />
            <BudgetProgress
              label={copy("Saldo", "Credit")}
              used={balance.spent_usd}
              limit={balance.limit_usd}
              pct={(balance.spent_usd / balance.limit_usd) * 100}
              alert={left <= 0}
              remaining={left}
              format={formatCostUSD}
            />
          </>
        ) : (
          <Figure label={copy("Sisa saldo", "Credit remaining")} value="No limit" />
        )}
        <div className="flex flex-wrap gap-x-6">
          <FootLink to={portal("/key")}>{copy("Ringkasan", "Overview")}</FootLink>
          <FootLink to={portal("/topup")}>{copy("Isi saldo", "Top up")}</FootLink>
        </div>
      </div>
    </PanelCard>
  );
}

function TokenPanel() {
  usePublicLanguage();
  const token = useQuery({ queryKey: TOKEN_STATUS_QK, queryFn: getPortalTokenStatus, retry: false });
  const st = token.data;
  const total = st?.token_keys ?? 0;
  const active = st?.active_keys ?? 0;

  return (
    <PanelCard title={copy("Paket Token", "Token Package")}>
      <div className="space-y-4 px-4 pb-2 lg:px-6">
        {token.isLoading ? (
          <Spinner label={copy("Memuat key token", "Loading token keys")} />
        ) : token.isError || !st ? (
          <p className="text-[13px] text-bad">{copy("Key token belum dapat ditampilkan.", "Token keys not available right now.")}</p>
        ) : total === 0 ? (
          <p className="text-[13px] text-fg-muted">
            {copy("Belum punya key token. Key ini memiliki kuota token per keluarga model, terpisah dari saldo PAYG.", "No token key yet. A token key has its own token balance per model family, apart from your PAYG credit.")}</p>
        ) : (
          <dl className="grid grid-cols-2 gap-4">
            <div>
              <dt className="text-[12.5px] text-fg-muted">{copy("Key token", "Token keys")}</dt>
              <dd className="mt-0.5 tk-display text-[24px] tabular-nums text-fg">{total.toLocaleString("en-US")}</dd>
            </div>
            <div>
              <dt className="text-[12.5px] text-fg-muted">{copy("Aktif", "Active")}</dt>
              <dd className="mt-0.5 tk-display text-[24px] tabular-nums text-fg">{active.toLocaleString("en-US")}</dd>
            </div>
          </dl>
        )}
        <div className="flex flex-wrap gap-x-6">
          {total > 0 && <FootLink to={portal("/token")}>{copy("Key token", "Token keys")}</FootLink>}
          <FootLink to={portal("/token/buy")}>{total > 0 ? copy("Beli paket", "Buy package") : copy("Beli paket", "Buy a package")}</FootLink>
        </div>
      </div>
    </PanelCard>
  );
}

/** What is left in each product, side by side. */
function ProductBalances() {
  usePublicLanguage();
  return (
    <div className="tk-split lg:grid-cols-2">
      <PaygPanel />
      <TokenPanel />
    </div>
  );
}

export function PortalDashboardPage() {
  usePublicLanguage();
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
  if (!status) return <LoadError message={copy("Gagal memuat status portal", "Failed to load portal status")} />;

  const handleContinue = () => {
    setCreatedKey("");
    queryClient.invalidateQueries({ queryKey: ["portal-status"] });
    queryClient.invalidateQueries({ queryKey: ["portal-key"] });
    queryClient.invalidateQueries({ queryKey: ["portal-usage"] });
  };

  if (createdKey) return <RevealPanel value={createdKey} onDone={handleContinue} doneLabel={copy("Lanjutkan", "Continue")} />;

  const setup = (
    <div className="tk-page">
      <PageHeader title={copy("Selamat datang", "Welcome")} subtitle={status.email ? copy(`Masuk sebagai ${status.email}`, `Signed in as ${status.email}`) : undefined} />
      <SetupCard
        provisioning={!!status.provisioning_enabled}
        description={copy("Buat API key sesuai paketmu dan mulai pantau pemakaian.", "Generate an API key on your plan and start monitoring your usage.")}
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
    const msg = usage.error instanceof Error ? usage.error.message : copy("Gagal memuat pemakaian", "Failed to load usage");
    return (
      <div className="tk-page">
        <PageHeader title={copy("Dasbor", "Dashboard")} />
        <LoadError message={msg} />
      </div>
    );
  }

  const data = usage.data;
  if (!data) return <Spinner />;

  return (
    <div className="tk-page">
      <PageHeader
        title={copy("Dasbor", "Dashboard")}
        subtitle={status.email ? copy(`Masuk sebagai ${status.email}`, `Signed in as ${status.email}`) : copy("Pantau saldo kedua layanan dan pemakaian AI PAYG.", "Both products' balances, and your AI PAYG usage.")}
        action={<DateFilter days={days} onChange={setDays} />}
      />
      <ProductBalances />
      <OverviewSection d={data} days={days} />
    </div>
  );
}
