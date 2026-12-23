import { copy, usePublicLanguage } from "../../lib/portalCopy";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { CreditCard } from "lucide-react";
import { listPortalTokenOrders } from "../../lib/api";
import { Badge } from "../../components/ui";
import { payMethodLabel, sourceLabel } from "../../lib/tokenKeys";
import { portal } from "../../lib/portalRoutes";
import { CursorPagination, Empty, LoadError, PageHeader, PanelCard, Spinner, TD, TH, THEAD, formatDateTime } from "./components";
import { LINK_BUTTON, ORDER_TONE, paymentStatus, RequireCreditKey, TOKEN_ORDERS_QK, errorInfo, formatIDR, paidAtLabel, useCursorStack } from "./tokenPackage";

const TITLE = "Token orders";
const PAGE_SIZE = 25;

export function PortalTokenOrdersPage() {
  usePublicLanguage();
  return (
    <RequireCreditKey title={moduleCopy(TITLE)}>
      <TokenOrders />
    </RequireCreditKey>
  );
}

function TokenOrders() {
  usePublicLanguage();
  const pager = useCursorStack("");
  const orders = useQuery({
    queryKey: [...TOKEN_ORDERS_QK, pager.cursor],
    queryFn: () => listPortalTokenOrders({ cursor: pager.cursor, limit: PAGE_SIZE }),
    retry: false,
    placeholderData: keepPreviousData,
  });
  const items = orders.data?.items ?? [];

  return (
    <div className="tk-page">
      <PageHeader
        title={moduleCopy(TITLE)}
        subtitle={copy("Semua Paket Token yang kamu beli melalui portal atau API, dari yang terbaru.", "Every Token Package you bought, in the portal or through the API, newest first.")}
      />
      <PanelCard
        title={copy("Pesanan", "Orders")}
        footer={
          <CursorPagination
            page={pager.page}
            hasNext={!!orders.data?.next}
            onPrev={pager.prev}
            onNext={() => orders.data?.next && pager.next(orders.data.next)}
            label={copy("Halaman pesanan", "Order pages")}
          />
        }
      >
        {orders.isLoading ? (
          <Spinner label={copy("Memuat pesanan", "Loading orders")} />
        ) : orders.isError ? (
          <LoadError message={errorInfo(orders.error).message} />
        ) : items.length === 0 ? (
          <Empty
            title={copy("Belum ada pesanan token", "No token orders yet")}
            hint={copy("Pesanan akan muncul setelah kamu membeli paket.", "Orders show up here once you buy a package.")}
            action={
              <Link to={portal("/token/buy")} className={LINK_BUTTON}>
                <CreditCard aria-hidden="true" />
                {copy("Beli paket", "Buy a package")}</Link>
            }
          />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[880px] text-[13px]">
              <thead className={THEAD}>
                <tr>
                  <th scope="col" className={`${TH} text-left`}>{copy("Tanggal", "Date")}</th>
                  <th scope="col" className={`${TH} text-left`}>{copy("Paket", "Package")}</th>
                  <th scope="col" className={`${TH} text-left`}>{copy("Sumber", "Source")}</th>
                  <th scope="col" className={`${TH} text-left`}>{copy("Pembayaran", "Payment")}</th>
                  <th scope="col" className={`${TH} text-right`}>{copy("Harga normal", "Normal price")}</th>
                  <th scope="col" className={`${TH} text-right`}>{copy("Diskon", "Discount")}</th>
                  <th scope="col" className={`${TH} text-right`}>{copy("Dibayar", "Paid")}</th>
                  <th scope="col" className={`${TH} text-left`}>Status</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {items.map((o) => (
                  <tr key={o.id} className="transition-colors hover:bg-hover">
                    <td className={`${TD} whitespace-nowrap tabular-nums text-fg-muted`}>{formatDateTime(o.created_at)}</td>
                    <td className={`${TD} text-fg`}>{o.package_name || copy("Paket dihapus", "Deleted package")}</td>
                    <td className={`${TD} text-fg`}>{sourceLabel(o.source)}</td>
                    <td className={`${TD} whitespace-nowrap text-fg`}>{o.pay_method === "balance" ? copy("Saldo", "Balance") : o.pay_method === "gateway" ? copy("Gerbang pembayaran", "Payment gateway") : payMethodLabel(o.pay_method)}</td>
                    <td className={`${TD} text-right tabular-nums text-fg-muted`}>{formatIDR(o.normal_idr)}</td>
                    <td className={`${TD} text-right tabular-nums`}>
                      {o.discount_pct > 0 ? <span className="font-medium text-ok">{o.discount_pct}%</span> : !o.coupon_code && <span className="text-fg-muted">{copy("Tidak ada", "None")}</span>}
                      {o.coupon_code && (
                        <span className="block text-[12px]">
                          <span className="text-fg-muted">{copy("Kupon ", "Coupon ")}</span><span className="font-mono">{o.coupon_code}</span>{" "}
                          <span className="whitespace-nowrap font-medium text-ok">-{formatIDR(o.coupon_idr ?? 0)}</span>
                        </span>
                      )}
                    </td>
                    <td className={`${TD} text-right`}>
                      <span className="block font-semibold tabular-nums text-fg">{formatIDR(o.amount_idr)}</span>
                      {o.pay_method === "balance" && o.balance_usd > 0 && (
                        <span className="block text-[12px] tabular-nums text-fg-muted">
                          {o.balance_usd.toLocaleString("en-US", { style: "currency", currency: "USD", minimumFractionDigits: 2, maximumFractionDigits: 4 })} {copy("dari saldo", "from balance")}</span>
                      )}
                    </td>
                    <td className={TD}>
                      <Badge tone={ORDER_TONE[o.status] ?? "neutral"}>{paymentStatus(o.status)}</Badge>
                      <span className="mt-1 block whitespace-nowrap text-[12px] tabular-nums text-fg-muted">{paidAtLabel(o.paid_at)}</span>
                    </td>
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

const moduleTranslations: Record<string, readonly [string, string]> = {
  "Token orders": [
    "Pesanan token",
    "Token orders"
  ]
};
const moduleCopy = (value: string) => { const pair = moduleTranslations[value]; return pair ? copy(...pair) : value; };
