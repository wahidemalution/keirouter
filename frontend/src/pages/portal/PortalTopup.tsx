import { copy, usePublicLanguage } from "../../lib/portalCopy";
import { useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useSearchParams } from "react-router-dom";
import { CheckCircle2, Clock, CreditCard, ExternalLink, XCircle } from "lucide-react";
import {
  createTopupOrder,
  fetchPortalPaymentConfig,
  fetchPortalStatus,
  fetchPortalTopupOrders,
  fetchPortalTopups,
  type PaymentOrder,
} from "../../lib/api";
import { Badge, Button, Input, Kpi, KpiGrid } from "../../components/ui";
import { TurnstileWidget, useTurnstileSiteKey } from "../../components/TurnstileWidget";
import { useToast } from "../../components/Toast";
import { formatSpendUSD, formatUSD } from "../../lib/format";
import { portal } from "../../lib/portalRoutes";
import {
  BODY, CTA, ChoiceCell, Empty, FIGURE, LoadError, Notice, ORDER, PageHeader, PanelCard, SUMMARY, TD, TH, THEAD,
  formatDateTime, Spinner,
} from "./components";
import { LINK_BUTTON, paymentStatus, formatIDR } from "./tokenPackage";

const ORDER_STATUS_TONE: Record<PaymentOrder["status"], "success" | "warning" | "danger" | "neutral"> = {
  completed: "success",
  manual: "success",
  pending: "warning",
  failed: "danger",
  expired: "neutral",
  cancelled: "neutral",
};

/** The payment link if it is an http(s) URL, otherwise null. */
function safeLink(link?: string): string | null {
  if (!link) return null;
  try {
    const proto = new URL(link).protocol;
    return proto === "http:" || proto === "https:" ? link : null;
  } catch {
    return null;
  }
}

/** A pending order whose link has passed its expiry reads as expired. */
function orderStatusLabel(o: PaymentOrder): PaymentOrder["status"] {
  return o.status === "pending" && !o.payable ? "expired" : o.status;
}

export function PortalTopupPage() {
  usePublicLanguage();
  const qc = useQueryClient();
  const toast = useToast();
  const [params] = useSearchParams();
  const returnStatus = params.get("status");

  const { data: status, isLoading: statusLoading } = useQuery({
    queryKey: ["portal-status"],
    queryFn: fetchPortalStatus,
    retry: false,
  });

  const topup = useQuery({
    queryKey: ["portal-topups"],
    queryFn: fetchPortalTopups,
    retry: false,
    enabled: !!status?.has_key,
  });

  const cfg = useQuery({
    queryKey: ["portal-payment-config"],
    queryFn: fetchPortalPaymentConfig,
    retry: false,
  });

  const orders = useQuery({
    queryKey: ["portal-topup-orders"],
    queryFn: fetchPortalTopupOrders,
    retry: false,
    enabled: !!status?.has_key && cfg.data?.enabled === true,
  });

  const [packageId, setPackageId] = useState<string | null>(null);
  const [amount, setAmount] = useState("");
  const siteKey = useTurnstileSiteKey();
  const [turnstileToken, setTurnstileToken] = useState("");
  const [resetSignal, setResetSignal] = useState(0);

  // On return from the gateway, refresh the ledger/balance and orders so the
  // just-completed payment is reflected without a manual reload.
  useEffect(() => {
    if (returnStatus === "success" || returnStatus === "cancel") {
      qc.invalidateQueries({ queryKey: ["portal-topups"] });
      qc.invalidateQueries({ queryKey: ["portal-topup-orders"] });
    }
  }, [returnStatus, qc]);

  const buyMutation = useMutation({
    mutationFn: (input: { amount_idr?: number; package_id?: string }) =>
      createTopupOrder({
        ...input,
        idempotency_key: crypto.randomUUID(),
        turnstile_token: turnstileToken || undefined,
      }),
    onSuccess: (order) => {
      const link = safeLink(order.payment_link_url);
      if (!link) {
        toast.error(copy("Tautan pembayaran tidak valid", "Invalid payment link"));
        return;
      }
      if (order.reused) {
        toast.info(copy("Kamu masih punya tagihan yang belum dibayar", "You already have an unpaid order"), copy(`Membuka tautan pembayaran ${formatIDR(order.amount_idr)}.`, `Opening the payment link for ${formatIDR(order.amount_idr)}.`));
      }
      window.location.href = link;
    },
    onError: (e: Error) => {
      toast.error(copy("Pembayaran gagal", "Payment failed"), e.message);
      setTurnstileToken("");
      setResetSignal((n) => n + 1);
    },
  });

  if (statusLoading) return <Spinner />;
  if (!status) return <LoadError message={copy("Gagal memuat status portal", "Failed to load portal status")} />;

  if (status.has_key === false) {
    return (
      <div className="tk-page">
        <PageHeader title={copy("Isi saldo", "Topup")} />
        <Empty
          title={copy("Belum punya API key", "No API key yet")}
          hint={copy("Buat API key untuk melihat riwayat isi saldo.", "Create an API key to see your top-up history.")}
          action={<Link to={portal("/key")} className={LINK_BUTTON}>{copy("Buat API key", "Create an API key")}</Link>}
        />
      </div>
    );
  }

  if (topup.isLoading) return <Spinner />;
  if (topup.isError) {
    const msg = topup.error instanceof Error ? topup.error.message : copy("Gagal memuat riwayat isi saldo", "Failed to load top-ups");
    return <LoadError message={msg} />;
  }

  const data = topup.data;
  if (!data) return <Spinner />;

  const topups = data.topups ?? [];
  const balance = data.balance;
  const config = cfg.data;
  const showBuy = !!config?.enabled;

  const packages = config?.packages ?? [];
  const minIdr = config?.min_topup_idr ?? 0;
  const maxIdr = config?.max_topup_idr ?? 0;
  const fxRate = config?.fx_rate ?? 0;

  const amountIdr = packageId
    ? packages.find((p) => p.id === packageId)?.amount_idr ?? 0
    : Number(amount) || 0;
  const creditUsd = fxRate > 0 ? amountIdr / fxRate : 0;
  const amountValid = amountIdr >= minIdr && amountIdr > 0 && (maxIdr <= 0 || amountIdr <= maxIdr);

  const submit = () => {
    if (!amountValid || !fxRate) return;
    buyMutation.mutate(packageId ? { package_id: packageId } : { amount_idr: amountIdr });
  };

  const orderList = orders.data?.orders ?? [];
  const openOrder = orderList.find((o) => o.payable && safeLink(o.payment_link_url));
  const openLink = safeLink(openOrder?.payment_link_url);

  return (
    <div className="tk-page">
      <PageHeader title={copy("Isi saldo", "Topup")} subtitle={copy("Pantau saldo, lakukan top up, dan lihat riwayat pembayaran.", "Your balance, credit purchases and top-up history.")} />

      {returnStatus === "success" && (
        <Notice tone="ok" icon={CheckCircle2}>{copy("Pembayaran diterima. Saldo akan bertambah setelah pembayaran terkonfirmasi.", "Payment received. Your credit will appear here as soon as it is confirmed.")}</Notice>
      )}
      {returnStatus === "cancel" && (
        <Notice tone="neutral" icon={XCircle}>{copy("Pembayaran dibatalkan. Tidak ada biaya dipotong.", "Payment cancelled. No charge was made.")}</Notice>
      )}

      {balance ? (
        <KpiGrid cols={3} label={copy("Saldo", "Balance")}>
          <Kpi label={copy("Batas anggaran", "Budget limit")} value={formatSpendUSD(balance.limit_usd)} valueClassName={FIGURE} />
          <Kpi label={copy("Terpakai", "Spent")} value={formatSpendUSD(balance.spent_usd)} valueClassName={FIGURE} />
          <Kpi label={copy("Tersisa", "Remaining")} value={formatSpendUSD(balance.usd_remaining)} valueClassName={FIGURE} />
        </KpiGrid>
      ) : (
        <PanelCard title={copy("Saldo", "Balance")}>
          <p className={`text-[14px] text-fg-muted ${BODY}`}>{copy("Belum ada batas anggaran.", "No budget limit configured.")}</p>
        </PanelCard>
      )}

      {showBuy && (
        <PanelCard title={copy("Isi saldo", "Buy credit")}>
          <div className={ORDER}>
            <div className="min-w-0">
              {packages.length > 0 && (
                <fieldset className="min-w-0 overflow-hidden">
                  <legend className="sr-only">{copy("Pilihan nominal", "Packages")}</legend>
                  {/* Each cell draws its own right and bottom line, so an
                      unfinished last row stays open. */}
                  <div className="-mr-px grid grid-cols-2 sm:grid-cols-3">
                    {packages.map((p) => (
                      <ChoiceCell
                        key={p.id}
                        selected={packageId === p.id}
                        onSelect={() => {
                          setPackageId(p.id);
                          setAmount("");
                        }}
                        className="border-b border-r border-line lg:px-4 lg:nth-[3n+1]:pl-6"
                      >
                        <span className="min-w-0">
                          <span className="block text-[14px] font-semibold text-fg">{p.label}</span>
                          <span className="block text-[12px] tabular-nums text-fg-muted">{formatIDR(p.amount_idr)}</span>
                        </span>
                      </ChoiceCell>
                    ))}
                  </div>
                </fieldset>
              )}

              <label className="block max-w-xl space-y-1.5 px-4 py-6 lg:px-6">
                <span className="block text-[12.5px] font-medium text-fg">{copy("Nominal lain (IDR)", "Custom amount (IDR)")}</span>
                <Input
                  type="number"
                  inputMode="numeric"
                  min={minIdr || undefined}
                  max={maxIdr || undefined}
                  placeholder={minIdr ? `Min ${minIdr.toLocaleString("id-ID")}` : copy("Nominal dalam rupiah", "Amount in IDR")}
                  value={amount}
                  onChange={(e) => {
                    setPackageId(null);
                    setAmount(e.target.value);
                  }}
                  className="tabular-nums"
                />
                {(minIdr > 0 || maxIdr > 0) && (
                  <span className="block text-[12px] text-fg-muted">
                    {minIdr > 0 && `Min ${formatIDR(minIdr)}`}
                    {minIdr > 0 && maxIdr > 0 && " · "}
                    {maxIdr > 0 && `Max ${formatIDR(maxIdr)}`}
                  </span>
                )}
              </label>
            </div>

            <div className={SUMMARY}>
              <dl className="space-y-3">
                <div className="flex items-baseline justify-between gap-3">
                  <dt className="text-[13px] text-fg-muted">{copy("Total bayar", "You pay")}</dt>
                  <dd className="text-[18px] font-semibold tabular-nums text-fg">{amountIdr > 0 ? formatIDR(amountIdr) : "-"}</dd>
                </div>
                <div className="flex items-baseline justify-between gap-3">
                  <dt className="text-[13px] text-fg-muted">{copy("Estimasi saldo masuk", "Estimated credit")}</dt>
                  <dd className="text-[18px] font-semibold tabular-nums text-link">{fxRate > 0 && amountIdr > 0 ? formatUSD(creditUsd) : "-"}</dd>
                </div>
                {config?.currency_source && (
                  <p className="text-[12px] text-fg-faint">{copy("Sumber kurs: ", "Rate source: ")}{config.currency_source}</p>
                )}
              </dl>
              {openOrder && openLink ? (
                <div className="mt-4 space-y-3">
                  <p role="status" className="flex items-start gap-2 rounded-lg border border-warn/30 bg-warn/10 px-3 py-2.5 text-[12.5px] text-fg">
                    <Clock className="mt-0.5 h-4 w-4 shrink-0 text-warn" strokeWidth={1.75} aria-hidden="true" />
                    <span>
                      {copy("Kamu masih punya tagihan sebesar ", "You have an unpaid order of ")}{formatIDR(openOrder.amount_idr)}{copy(". Selesaikan pembayaran sebelum mengisi saldo lagi", ". Pay it before buying more")}{openOrder.expires_at ? copy(`, atau tunggu hingga tagihan kedaluwarsa pada ${formatDateTime(openOrder.expires_at)}`, `, or wait until it expires at ${formatDateTime(openOrder.expires_at)}`) : ""}.
                    </span>
                  </p>
                  <Button className={`w-full ${CTA}`} onClick={() => (window.location.href = openLink)}>
                    <ExternalLink aria-hidden="true" />
                    {copy("Lanjutkan pembayaran", "Continue payment")}</Button>
                </div>
              ) : (
                <>
                  <TurnstileWidget
                    siteKey={siteKey}
                    onToken={setTurnstileToken}
                    resetSignal={resetSignal}
                    className="mt-4 flex justify-center"
                  />
                  <Button
                    className={`mt-4 w-full ${CTA}`}
                    onClick={submit}
                    disabled={!amountValid || !fxRate || buyMutation.isPending || (!!siteKey && !turnstileToken)}
                  >
                    <CreditCard aria-hidden="true" />
                    {buyMutation.isPending ? copy("Menyiapkan pembayaran…", "Starting payment…") : copy("Isi saldo", "Buy credit")}
                  </Button>
                </>
              )}
            </div>
          </div>
        </PanelCard>
      )}

      {showBuy && (
        <PanelCard title={copy("Tagihan pembayaran", "Payment orders")} count={orderList.length}>
          {orders.isError ? (
            <LoadError message={copy("Gagal memuat tagihan pembayaran", "Could not load payment orders")} />
          ) : orderList.length === 0 ? (
            <Empty title={copy("Belum ada tagihan pembayaran", "No payment orders yet")} />
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full min-w-[620px] text-[13px]">
                <thead className={THEAD}>
                  <tr>
                    <th scope="col" className={`${TH} text-left`}>{copy("Tanggal", "Date")}</th>
                    <th scope="col" className={`${TH} text-right`}>{copy("Nominal", "Amount")}</th>
                    <th scope="col" className={`${TH} text-right`}>{copy("Saldo", "Credit")}</th>
                    <th scope="col" className={`${TH} text-left`}>Status</th>
                    <th scope="col" className={`${TH} text-right`}>
                      <span className="sr-only">{copy("Tautan pembayaran", "Payment link")}</span>
                    </th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-line">
                  {orderList.map((o) => {
                    const label = orderStatusLabel(o);
                    const link = o.payable ? safeLink(o.payment_link_url) : null;
                    return (
                    <tr key={o.order_id} className="transition-colors hover:bg-hover">
                      <td className={`${TD} whitespace-nowrap tabular-nums text-fg-muted`}>{formatDateTime(o.created_at)}</td>
                      <td className={`${TD} text-right tabular-nums text-fg`}>{formatIDR(o.amount_idr)}</td>
                      <td className={`${TD} text-right font-semibold tabular-nums text-fg`}>{formatUSD(o.credit_usd)}</td>
                      <td className={TD}>
                        <Badge tone={ORDER_STATUS_TONE[label] ?? "neutral"}>{paymentStatus(label)}</Badge>
                        {link && o.expires_at && (
                          <span className="mt-0.5 block whitespace-nowrap text-[11.5px] tabular-nums text-fg-muted">
                            {copy("Kedaluwarsa ", "Expires ")}{formatDateTime(o.expires_at)}
                          </span>
                        )}
                      </td>
                      <td className={`${TD} text-right`}>
                        {link && (
                          <a
                            href={link}
                            rel="noopener noreferrer"
                            className="inline-flex min-h-9 items-center gap-1.5 whitespace-nowrap rounded-lg border border-line bg-surface px-3 py-1.5 text-[13px] font-medium text-fg hover:border-line-strong hover:bg-hover focus:outline-none focus-visible:ring-2 focus-visible:ring-accent-500"
                          >
                            <ExternalLink className="h-4 w-4" aria-hidden="true" />
                            {copy("Bayar sekarang", "Pay now")}</a>
                        )}
                      </td>
                    </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </PanelCard>
      )}

      <PanelCard
        title={copy("Riwayat isi saldo", "Top-up history")}
        count={topups.length}
        footer={
          <p className="border-t border-line px-4 py-3 text-[12px] text-fg-muted lg:px-6">
            {copy("Saldo ditambahkan oleh admin atau otomatis setelah pembayaran terkonfirmasi.", "Top-ups are applied by an administrator or automatically upon confirmed payment.")}</p>
        }
      >
        {topups.length === 0 ? (
          <Empty title={copy("Belum ada riwayat isi saldo", "No top-ups yet")} />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[520px] text-[13px]">
              <thead className={THEAD}>
                <tr>
                  <th scope="col" className={`${TH} text-left`}>{copy("Tanggal", "Date")}</th>
                  <th scope="col" className={`${TH} text-left`}>{copy("Keterangan", "Reason")}</th>
                  <th scope="col" className={`${TH} text-left`}>Status</th>
                  <th scope="col" className={`${TH} text-right`}>{copy("Nominal", "Amount")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {topups.map((t) => (
                  <tr key={t.id} className="transition-colors hover:bg-hover">
                    <td className={`${TD} whitespace-nowrap tabular-nums text-fg-muted`}>{formatDateTime(t.created_at)}</td>
                    <td className={`${TD} text-fg`}>{t.reason || "-"}</td>
                    <td className={TD}>
                      <Badge tone="success">{copy("masuk", "credited")}</Badge>
                    </td>
                    <td className={`${TD} text-right font-semibold tabular-nums text-fg`}>{formatUSD(t.amount_usd)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </PanelCard>
    </div>
  );
}
