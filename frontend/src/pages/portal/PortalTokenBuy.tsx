import { useEffect, useId, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useSearchParams } from "react-router-dom";
import { AlertTriangle, CreditCard } from "lucide-react";
import {
  createPortalTokenOrder,
  getPortalTokenPackages,
  getPortalTokenStatus,
  listPortalTokenOrders,
  PortalAPIError,
  type PortalTokenFamily,
  type PortalTokenOrder,
  type TokenPackageOffer,
} from "../../lib/api";
import { Badge, Button } from "../../components/ui";
import { TurnstileWidget, useTurnstileSiteKey } from "../../components/TurnstileWidget";
import { useToast } from "../../components/Toast";
import { formatTokens } from "../../lib/format";
import { groupOffersByFamily } from "../../lib/publicApi";
import { safeHttpUrl } from "../../lib/safeUrl";
import {
  CTA, ChoiceCell, Empty, LoadError, ORDER, PageHeader, PanelCard, SUMMARY, TD, TEXT_LINK, TH, THEAD, formatDateTime, Spinner,
} from "./components";
import {
  ORDER_TONE, RequireCreditKey, TOKEN_ORDERS_QK, TOKEN_PACKAGES_QK, TOKEN_STATUS_QK, discountPct, formatDate, formatIDR, paidAtLabel,
} from "./tokenPackage";

const TITLE = "Buy Package";

const COUNT = new Intl.NumberFormat("en-US");

/** Validity and key limits of a tokens package, in one line. */
function packageTerms(p: TokenPackageOffer): string {
  const parts = [`${p.days} ${p.days === 1 ? "day" : "days"}`];
  if (p.rpm_limit != null) parts.push(`${COUNT.format(p.rpm_limit)} RPM`);
  if (p.concurrency_limit != null) parts.push(`${COUNT.format(p.concurrency_limit)} concurrent`);
  return parts.join(" · ");
}

function PackageRow({
  pkg, selected, discount, onSelect,
}: {
  pkg: TokenPackageOffer;
  selected: boolean;
  discount: number;
  onSelect: () => void;
}) {
  const isDays = pkg.kind === "days";
  return (
    <ChoiceCell selected={selected} onSelect={onSelect} className="border-b border-r border-line">
      <span className="flex min-w-0 flex-1 flex-col gap-1">
        <span className="flex flex-wrap items-center gap-2">
          <span className="text-[14px] leading-5 text-fg-muted">{pkg.name}</span>
          {pkg.featured && <Badge tone="accent">Recommended</Badge>}
          {discount > 0 && <Badge tone="success">Save {discount}%</Badge>}
        </span>
        <span className="tk-display text-[18px] leading-tight tabular-nums text-fg">
          {isDays ? `+${pkg.days} days` : `${formatTokens(pkg.tokens)} tokens`}
        </span>
        <span className="text-[12px] tabular-nums text-fg-muted">
          {isDays ? `Extends your ${pkg.family.name} expiry, no tokens` : packageTerms(pkg)}
        </span>
      </span>
      <span className="shrink-0 self-center text-[16px] font-semibold tabular-nums text-fg">{formatIDR(pkg.price_idr)}</span>
    </ChoiceCell>
  );
}

/** A titled list of packages to choose from. */
function PackageGroup({ legend, children }: { legend: string; children: ReactNode }) {
  const id = useId();
  return (
    <div role="group" aria-labelledby={id} className="overflow-hidden border-t border-line">
      <p id={id} className="border-b border-line px-4 py-2.5 text-[12px] font-medium text-fg-muted lg:px-6">{legend}</p>
      {/* Each cell draws its own right and bottom line; the outer ones are
          clipped, so an unfinished last row stays open. */}
      <div className="-mb-px -mr-px grid grid-cols-1 xl:grid-cols-2">{children}</div>
    </div>
  );
}

/** Where the buyer stands in a family, in a few words. */
function balanceNote(f: PortalTokenFamily | undefined): string {
  if (!f) return "No balance yet";
  if (!f.active) return `Expired ${formatDate(f.expires_at)}`;
  return `${formatTokens(f.tokens_remaining)} tokens left, until ${formatDate(f.expires_at)}`;
}

/** One family's packages, with its models and the buyer's balance in it. */
function FamilyBlock({ name, models, balance, children }: {
  name: string;
  models: string[];
  balance: PortalTokenFamily | undefined;
  children: ReactNode;
}) {
  const id = useId();
  return (
    <section aria-labelledby={id} className="border-b border-line last:border-b-0">
      <div className="space-y-1 px-4 py-4 lg:px-6">
        <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
          <h3 id={id} className="tk-display text-[16px] text-fg">{name}</h3>
          <p className="text-[12.5px] tabular-nums text-fg-muted">{balanceNote(balance)}</p>
        </div>
        <p className="font-mono text-[12.5px] text-fg-muted [overflow-wrap:anywhere]">
          {models.length > 0 ? models.join(", ") : "No model listed right now"}
        </p>
      </div>
      {children}
    </section>
  );
}

export function PortalTokenBuyPage() {
  return (
    <RequireCreditKey title={TITLE}>
      <TokenBuy />
    </RequireCreditKey>
  );
}

function TokenBuy() {
  const qc = useQueryClient();
  const toast = useToast();

  const tokenStatus = useQuery({ queryKey: TOKEN_STATUS_QK, queryFn: getPortalTokenStatus, retry: false });
  const offers = useQuery({ queryKey: TOKEN_PACKAGES_QK, queryFn: getPortalTokenPackages, retry: false });
  const orders = useQuery({ queryKey: TOKEN_ORDERS_QK, queryFn: listPortalTokenOrders, retry: false });

  // /token-pack links here with the chosen package. An ID that is not for
  // sale selects nothing.
  const [params] = useSearchParams();
  const [pickedId, setPickedId] = useState<string | null>(() => params.get("package"));
  const wantFamily = params.get("family");
  const [refusal, setRefusal] = useState<string | null>(null);
  const siteKey = useTurnstileSiteKey();
  const [turnstileToken, setTurnstileToken] = useState("");
  const [resetSignal, setResetSignal] = useState(0);
  const termsId = useId();
  const [accepted, setAccepted] = useState(false);
  const [termsNotice, setTermsNotice] = useState<string | null>(null);

  const buy = useMutation({
    mutationFn: (packageId: string) =>
      createPortalTokenOrder({
        package_id: packageId,
        terms_version: offers.data?.terms_version ?? "",
        idempotency_key: crypto.randomUUID(),
        turnstile_token: turnstileToken || undefined,
      }),
    onSuccess: (o) => {
      setTurnstileToken("");
      setResetSignal((n) => n + 1);
      const link = safeHttpUrl(o.payment_link_url);
      if (link) {
        window.location.href = link;
      } else {
        toast.error("Invalid payment link");
        buy.reset();
      }
    },
    onError: (e: Error) => {
      setTurnstileToken("");
      setResetSignal((n) => n + 1);
      const code = e instanceof PortalAPIError ? e.code : undefined;
      if (code === "no_active_package") {
        setRefusal("Extra days need an active balance in their family. Buy a tokens package of that family first.");
        setPickedId(null);
        qc.invalidateQueries({ queryKey: TOKEN_STATUS_QK });
        return;
      }
      if (code === "family_not_on_sale") {
        setRefusal("That family is not on sale any more. Pick a package from another family.");
        setPickedId(null);
        qc.invalidateQueries({ queryKey: TOKEN_PACKAGES_QK });
        return;
      }
      if (code === "terms_not_accepted") {
        setAccepted(false);
        setTermsNotice("The token package terms were updated. Read them again, then tick the box to continue.");
        qc.invalidateQueries({ queryKey: TOKEN_PACKAGES_QK });
        return;
      }
      if (code === "token_key_disabled") {
        setPickedId(null);
        qc.invalidateQueries({ queryKey: TOKEN_STATUS_QK });
        return;
      }
      toast.error("Payment failed", e.message);
    },
  });

  // Back from the payment page restores this page from the bfcache with the
  // buy mutation still in its success state.
  const { reset: resetBuy } = buy;
  useEffect(() => {
    const onShow = (e: PageTransitionEvent) => {
      if (!e.persisted) return;
      resetBuy();
      setResetSignal((n) => n + 1);
    };
    window.addEventListener("pageshow", onShow);
    return () => window.removeEventListener("pageshow", onShow);
  }, [resetBuy]);

  if (tokenStatus.isLoading || offers.isLoading) return <Spinner />;
  if (tokenStatus.isError || !tokenStatus.data) {
    return <LoadError message={tokenStatus.error instanceof Error ? tokenStatus.error.message : "Failed to load token package"} />;
  }
  if (offers.isError || !offers.data) {
    return <LoadError message={offers.error instanceof Error ? offers.error.message : "Failed to load packages"} />;
  }

  const st = tokenStatus.data;
  const onSale = offers.data.on_sale;
  const balances = new Map((st.families ?? []).map((f) => [f.id, f]));
  const groups = groupOffersByFamily(offers.data.packages ?? [])
    .map((g) => {
      const tokens = g.packages.filter((p) => p.kind === "tokens");
      // Extra days only extend a balance that is still running.
      const days = balances.get(g.id)?.active ? g.packages.filter((p) => p.kind === "days") : [];
      const base = tokens.reduce<TokenPackageOffer | undefined>((a, p) => (!a || p.tokens < a.tokens ? p : a), undefined);
      return { ...g, tokens, days, base, hiddenDays: g.packages.some((p) => p.kind === "days") && days.length === 0 };
    })
    .filter((g) => g.tokens.length > 0 || g.days.length > 0)
    .sort((a, b) => Number(b.id === wantFamily) - Number(a.id === wantFamily));
  const picked = groups.flatMap((g) => [...g.tokens, ...g.days]).find((p) => p.id === pickedId) ?? null;

  return (
    <div className="tk-page">
      <PageHeader
        title={TITLE}
        subtitle="Tokens go to your token key, separate from your AI PAYG credit."
      />

      <PanelCard
        title="Buy tokens"
        subtitle="Each model family has its own balance and expiry. Tokens never move between families, and the models in a family can change."
      >
        {st.disabled ? (
          <Empty title="Buying is paused while your key is disabled" hint="Once the admin enables the key, you can buy here again." />
        ) : groups.length === 0 ? (
          onSale ? (
            <Empty title="No packages for sale" />
          ) : (
            <Empty title="Token packages are not available right now" hint="Check back later." />
          )
        ) : (
          <div className={ORDER}>
            <div className="min-w-0">
              {refusal && (
                <p role="alert" className="border-b border-line bg-warn/10 px-4 py-3 text-[13px] text-fg lg:px-6">
                  {refusal}
                </p>
              )}
              {groups.map((g) => (
                <FamilyBlock key={g.id} name={g.name} models={g.models} balance={balances.get(g.id)}>
                  {g.tokens.length > 0 && (
                    <PackageGroup legend={`${g.name} tokens`}>
                      {g.tokens.map((p) => (
                        <PackageRow
                          key={p.id}
                          pkg={p}
                          selected={pickedId === p.id}
                          discount={discountPct(p, g.base)}
                          onSelect={() => setPickedId(p.id)}
                        />
                      ))}
                    </PackageGroup>
                  )}
                  {g.days.length > 0 && (
                    <PackageGroup legend={`${g.name} extra days`}>
                      {g.days.map((p) => (
                        <PackageRow key={p.id} pkg={p} selected={pickedId === p.id} discount={0} onSelect={() => setPickedId(p.id)} />
                      ))}
                    </PackageGroup>
                  )}
                  {g.hiddenDays && (
                    <p className="border-t border-line px-4 py-2.5 text-[12.5px] text-fg-muted lg:px-6">
                      Extra days for {g.name} open once you hold an active {g.name} balance.
                    </p>
                  )}
                </FamilyBlock>
              ))}
            </div>

            <div className={SUMMARY}>
              {!onSale && (
                <p role="status" className="mb-4 rounded-lg border border-line bg-surface px-3 py-2.5 text-[12.5px] text-fg">
                  Payment is not available yet, so packages cannot be bought right now.
                </p>
              )}
              <dl className="space-y-3">
                <div className="flex items-baseline justify-between gap-3">
                  <dt className="text-[13px] text-fg-muted">Family</dt>
                  <dd className="min-w-0 truncate text-[13px] font-medium text-fg">{picked ? picked.family.name : "-"}</dd>
                </div>
                <div className="flex items-baseline justify-between gap-3">
                  <dt className="text-[13px] text-fg-muted">Package</dt>
                  <dd className="min-w-0 truncate text-[13px] font-medium text-fg">{picked ? picked.name : "-"}</dd>
                </div>
                <div className="flex items-baseline justify-between gap-3">
                  <dt className="text-[13px] text-fg-muted">You pay</dt>
                  <dd className="text-[18px] font-semibold tabular-nums text-fg">{picked ? formatIDR(picked.price_idr) : "-"}</dd>
                </div>
              </dl>
              <div className="mt-5 border-t border-line pt-5">
                <label htmlFor={termsId} className="flex cursor-pointer items-start gap-2.5 text-[13px] text-fg">
                  <input
                    id={termsId}
                    type="checkbox"
                    className="mt-0.5 h-4 w-4 shrink-0 rounded border-input accent-accent-500"
                    checked={accepted}
                    disabled={!onSale}
                    onChange={(e) => {
                      setAccepted(e.target.checked);
                      if (e.target.checked) setTermsNotice(null);
                    }}
                  />
                  <span>
                    I have read and agree to the{" "}
                    <a href="/ketentuan#paket-token" target="_blank" rel="noopener noreferrer" className={TEXT_LINK}>
                      Paket Token terms
                    </a>
                    .
                  </span>
                </label>
                <p className="mt-1.5 pl-[26px] text-[12px] text-fg-muted">
                  Tokens left when a family expires are forfeited.{offers.data.terms_version ? ` Version ${offers.data.terms_version}.` : ""}
                </p>
              </div>
              {termsNotice && (
                <div role="alert" className="mt-3 flex items-start gap-2.5 rounded-lg border border-warn/30 bg-warn/10 px-3 py-2.5">
                  <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-warn" strokeWidth={1.75} aria-hidden="true" />
                  <p className="text-[12.5px] text-fg">{termsNotice}</p>
                </div>
              )}
              {onSale && (
                <TurnstileWidget
                  siteKey={siteKey}
                  onToken={setTurnstileToken}
                  resetSignal={resetSignal}
                  className="mt-4 flex justify-center"
                />
              )}
              <Button
                className={`mt-5 w-full ${CTA}`}
                onClick={() => picked && buy.mutate(picked.id)}
                disabled={!onSale || !picked || !accepted || buy.isPending || buy.isSuccess || (!!siteKey && !turnstileToken)}
              >
                <CreditCard aria-hidden="true" />
                {buy.isPending ? "Starting payment…" : "Buy package"}
              </Button>
            </div>
          </div>
        )}
      </PanelCard>

      <TokenOrdersCard isError={orders.isError} orders={orders.data ?? []} />
    </div>
  );
}

function TokenOrdersCard({ isError, orders }: { isError: boolean; orders: PortalTokenOrder[] }) {
  return (
    <PanelCard title="Token orders" count={orders.length}>
      {isError ? (
        <LoadError message="Could not load token orders" />
      ) : orders.length === 0 ? (
        <Empty title="No token orders yet" />
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full min-w-[560px] text-[13px]">
            <thead className={THEAD}>
              <tr>
                <th scope="col" className={`${TH} text-left`}>Date</th>
                <th scope="col" className={`${TH} text-left`}>Package</th>
                <th scope="col" className={`${TH} text-right`}>Amount</th>
                <th scope="col" className={`${TH} text-left`}>Status</th>
                <th scope="col" className={`${TH} text-left`}>Paid</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-line">
              {orders.map((o) => (
                <tr key={o.id} className="transition-colors hover:bg-hover">
                  <td className={`${TD} whitespace-nowrap tabular-nums text-fg-muted`}>{formatDateTime(o.created_at)}</td>
                  <td className={`${TD} text-fg`}>{o.package_name || "-"}</td>
                  <td className={`${TD} text-right tabular-nums text-fg`}>{formatIDR(o.amount_idr)}</td>
                  <td className={TD}><Badge tone={ORDER_TONE[o.status] ?? "neutral"}>{o.status}</Badge></td>
                  <td className={`${TD} whitespace-nowrap tabular-nums text-fg-muted`}>{paidAtLabel(o.paid_at)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </PanelCard>
  );
}
