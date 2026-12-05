import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useSearchParams } from "react-router-dom";
import { CheckCircle2, CreditCard, Eye, EyeOff, XCircle } from "lucide-react";
import { getPortalTokenStatus, revealPortalTokenKey, type PortalTokenFamily } from "../../lib/api";
import { Badge } from "../../components/ui";
import { fmtInt, formatTokens } from "../../lib/format";
import { portal } from "../../lib/portalRoutes";
import { Empty, IdField, LeftBar, LoadError, Notice, PageHeader, PanelCard, TEXT_LINK, Spinner } from "./components";
import { LINK_BUTTON, RequireCreditKey, TOKEN_ORDERS_QK, TOKEN_STATUS_QK, formatDate } from "./tokenPackage";

const CONFIRM_POLL_MS = 60_000;
const TITLE = "Token Package";

export function PortalTokensPage() {
  return (
    <RequireCreditKey title={TITLE}>
      <TokenOverview />
    </RequireCreditKey>
  );
}

function TokenOverview() {
  const qc = useQueryClient();
  const [params] = useSearchParams();
  const returnStatus = params.get("status");

  // The webhook can land a few seconds after the return, so poll briefly.
  const [pollExpired, setPollExpired] = useState(false);
  useEffect(() => {
    if (returnStatus !== "success") return;
    const t = setTimeout(() => setPollExpired(true), CONFIRM_POLL_MS);
    return () => clearTimeout(t);
  }, [returnStatus]);
  const polling = returnStatus === "success" && !pollExpired ? 4000 : false;

  const tokenStatus = useQuery({
    queryKey: TOKEN_STATUS_QK,
    queryFn: getPortalTokenStatus,
    retry: false,
    refetchInterval: polling,
  });
  useEffect(() => {
    if (returnStatus === "success" || returnStatus === "cancel") {
      qc.invalidateQueries({ queryKey: TOKEN_STATUS_QK });
      qc.invalidateQueries({ queryKey: TOKEN_ORDERS_QK });
    }
  }, [returnStatus, qc]);

  const [shown, setShown] = useState(false);
  const reveal = useMutation({ mutationFn: revealPortalTokenKey, onSuccess: () => setShown(true) });

  if (tokenStatus.isLoading) return <Spinner />;
  if (tokenStatus.isError || !tokenStatus.data) {
    return <LoadError message={tokenStatus.error instanceof Error ? tokenStatus.error.message : "Failed to load token package"} />;
  }

  const st = tokenStatus.data;
  const families = st.families ?? [];

  const toggleKey = () => {
    if (shown) {
      setShown(false);
      reveal.reset();
      return;
    }
    reveal.mutate();
  };
  const revealedKey = shown ? reveal.data : undefined;
  const keyToggle = (
    <button
      type="button"
      onClick={toggleKey}
      disabled={reveal.isPending}
      className="flex h-8 w-8 shrink-0 items-center justify-center rounded-md text-fg-muted transition-colors hover:bg-hover hover:text-fg disabled:opacity-50 focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500"
      title={shown ? "Hide" : "Show"}
      aria-label={shown ? "Hide token key" : "Show token key"}
    >
      {shown ? <EyeOff className="h-4 w-4" aria-hidden="true" /> : <Eye className="h-4 w-4" aria-hidden="true" />}
    </button>
  );

  return (
    <div className="tk-page">
      <PageHeader
        title={TITLE}
        subtitle="A separate key, apart from your AI PAYG credit, with one token balance and expiry per model family."
        action={
          st.exists && !st.disabled ? (
            <Link to={portal("/token/buy")} className={LINK_BUTTON}>
              <CreditCard aria-hidden="true" />
              Buy package
            </Link>
          ) : undefined
        }
      />

      {returnStatus === "success" && (
        <Notice tone="ok" icon={CheckCircle2}>Payment received. Your package updates here as soon as it is confirmed.</Notice>
      )}
      {returnStatus === "cancel" && (
        <Notice tone="neutral" icon={XCircle}>Payment cancelled. No charge was made.</Notice>
      )}

      {!st.exists ? (
        <>
          <Empty
            title="No token package yet"
            hint="Packages are sold per model family, such as GPT or Claude. Buy one and your token key appears here, with the family's balance and expiry."
            action={
              <Link to={portal("/token/buy")} className={LINK_BUTTON}>
                <CreditCard aria-hidden="true" />
                Buy a package
              </Link>
            }
          />
        </>
      ) : (
        <PanelCard
          title="Your token key"
          action={
            st.disabled ? (
              <Badge tone="danger">Disabled</Badge>
            ) : st.active ? (
              <Badge tone="success">Active</Badge>
            ) : (
              <Badge tone="danger">Expired</Badge>
            )
          }
        >
          {st.disabled && (
            <p role="status" className="border-t border-line bg-bad/10 px-4 py-3 text-[13px] text-fg lg:px-6">
              An admin disabled this key. Requests with it are refused and you cannot buy packages for it. Ask the admin to
              enable it again.
            </p>
          )}
          <div className="grid gap-x-12 gap-y-4 border-t border-line px-4 py-6 lg:px-6 xl:grid-cols-2">
            <div className="min-w-0 space-y-2">
              <p className="text-[12.5px] text-fg-muted">Base URL</p>
              <IdField value={`${window.location.origin}/v1`} />
            </div>
            <div className="min-w-0 space-y-2">
              <p className="text-[12.5px] text-fg-muted">API key</p>
              {revealedKey ? (
                <IdField value={revealedKey}>{keyToggle}</IdField>
              ) : (
                <div className="flex items-center gap-1 rounded-lg border border-line bg-subtle py-1 pl-3 pr-1">
                  <code className="min-w-0 flex-1 break-all py-1 font-mono text-[13px] text-fg">{st.key_display}</code>
                  {keyToggle}
                </div>
              )}
              {reveal.isError && <p role="alert" className="text-[12.5px] text-bad">{(reveal.error as Error).message}</p>}
            </div>
          </div>
        </PanelCard>
      )}

      {st.exists && (
        <PanelCard
          title="Balances"
          count={families.length}
          subtitle="Each family has its own tokens and expiry. Tokens never move between families."
        >
          {families.length === 0 ? (
            <p className="border-t border-line px-4 py-5 text-[13px] text-fg-muted lg:px-6">No family balance yet.</p>
          ) : (
            <ul className="divide-y divide-line border-t border-line">
              {families.map((f) => (
                <FamilyBalance key={f.id} family={f} canBuy={!st.disabled} />
              ))}
            </ul>
          )}
        </PanelCard>
      )}
    </div>
  );
}

/** One family: what is left, until when, and the models it calls. */
function FamilyBalance({ family: f, canBuy }: { family: PortalTokenFamily; canBuy: boolean }) {
  const buy = portal(`/token/buy?family=${encodeURIComponent(f.id)}`);
  return (
    <li className="grid gap-x-12 gap-y-4 px-4 py-5 lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)] lg:px-6">
      <div className="min-w-0">
        <p className="flex flex-wrap items-center gap-2">
          <span className="tk-display text-[16px] text-fg">{f.name}</span>
          {f.active ? <Badge tone="success">Active</Badge> : <Badge tone="danger">Expired</Badge>}
        </p>
        {f.active ? (
          <>
            <dl className="mt-3 grid grid-cols-2 gap-4">
              <div className="min-w-0">
                <dt className="text-[12.5px] text-fg-muted">Tokens remaining</dt>
                <dd className="mt-0.5 tk-display text-[24px] tabular-nums text-fg">{fmtInt.format(f.tokens_remaining)}</dd>
              </div>
              <div className="min-w-0">
                <dt className="text-[12.5px] text-fg-muted">Expires</dt>
                <dd className="mt-0.5 tk-display text-[24px] tabular-nums text-fg">{formatDate(f.expires_at)}</dd>
              </div>
            </dl>
            {f.period_tokens > 0 && (
              <LeftBar label={`${f.name} tokens remaining`} left={f.tokens_remaining} total={f.period_tokens} format={formatTokens} />
            )}
            <p className="mt-2 text-[12.5px] tabular-nums text-fg-muted">{fmtInt.format(f.tokens_used)} used since this balance started</p>
          </>
        ) : (
          <p className="mt-2 text-[13px] text-fg">
            Expired on <span className="tabular-nums">{formatDate(f.expires_at)}</span>. Requests to {f.name} models are refused
            and tokens left at expiry are forfeited.{" "}
            {canBuy && (
              <>
                <Link to={buy} className={TEXT_LINK}>
                  Buy a {f.name} package
                </Link>{" "}
                to use it again.
              </>
            )}
          </p>
        )}
      </div>
      <div className="min-w-0">
        <p className="text-[12.5px] text-fg-muted">Models</p>
        {f.models.length === 0 ? (
          <p className="mt-1 text-[13px] text-fg-muted">No model in this family right now.</p>
        ) : (
          <ul className="mt-1 space-y-0.5">
            {f.models.map((m) => (
              <li key={m} className={`font-mono text-[13px] [overflow-wrap:anywhere] ${f.active ? "text-fg" : "text-fg-muted"}`}>
                {m}
              </li>
            ))}
          </ul>
        )}
      </div>
    </li>
  );
}
