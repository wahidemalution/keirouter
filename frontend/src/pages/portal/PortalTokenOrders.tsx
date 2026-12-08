import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { CreditCard } from "lucide-react";
import { listPortalTokenOrders } from "../../lib/api";
import { Badge } from "../../components/ui";
import { payMethodLabel, sourceLabel } from "../../lib/tokenKeys";
import { portal } from "../../lib/portalRoutes";
import { CursorPagination, Empty, LoadError, PageHeader, PanelCard, Spinner, TD, TH, THEAD, formatDateTime } from "./components";
import { LINK_BUTTON, ORDER_TONE, RequireCreditKey, TOKEN_ORDERS_QK, errorInfo, formatIDR, paidAtLabel, useCursorStack } from "./tokenPackage";

const TITLE = "Token orders";
const PAGE_SIZE = 25;

export function PortalTokenOrdersPage() {
  return (
    <RequireCreditKey title={TITLE}>
      <TokenOrders />
    </RequireCreditKey>
  );
}

function TokenOrders() {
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
        title={TITLE}
        subtitle="Every Token Package you bought, in the portal or through the API, newest first."
      />
      <PanelCard
        title="Orders"
        footer={
          <CursorPagination
            page={pager.page}
            hasNext={!!orders.data?.next}
            onPrev={pager.prev}
            onNext={() => orders.data?.next && pager.next(orders.data.next)}
            label="Order pages"
          />
        }
      >
        {orders.isLoading ? (
          <Spinner label="Loading orders" />
        ) : orders.isError ? (
          <LoadError message={errorInfo(orders.error).message} />
        ) : items.length === 0 ? (
          <Empty
            title="No token orders yet"
            hint="Orders show up here once you buy a package."
            action={
              <Link to={portal("/token/buy")} className={LINK_BUTTON}>
                <CreditCard aria-hidden="true" />
                Buy a package
              </Link>
            }
          />
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[880px] text-[13px]">
              <thead className={THEAD}>
                <tr>
                  <th scope="col" className={`${TH} text-left`}>Date</th>
                  <th scope="col" className={`${TH} text-left`}>Package</th>
                  <th scope="col" className={`${TH} text-left`}>Source</th>
                  <th scope="col" className={`${TH} text-left`}>Payment</th>
                  <th scope="col" className={`${TH} text-right`}>Normal price</th>
                  <th scope="col" className={`${TH} text-right`}>Discount</th>
                  <th scope="col" className={`${TH} text-right`}>Paid</th>
                  <th scope="col" className={`${TH} text-left`}>Status</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {items.map((o) => (
                  <tr key={o.id} className="transition-colors hover:bg-hover">
                    <td className={`${TD} whitespace-nowrap tabular-nums text-fg-muted`}>{formatDateTime(o.created_at)}</td>
                    <td className={`${TD} text-fg`}>{o.package_name || "Deleted package"}</td>
                    <td className={`${TD} text-fg`}>{sourceLabel(o.source)}</td>
                    <td className={`${TD} whitespace-nowrap text-fg`}>{payMethodLabel(o.pay_method)}</td>
                    <td className={`${TD} text-right tabular-nums text-fg-muted`}>{formatIDR(o.normal_idr)}</td>
                    <td className={`${TD} text-right tabular-nums`}>
                      {o.discount_pct > 0 ? <span className="font-medium text-ok">{o.discount_pct}%</span> : <span className="text-fg-muted">None</span>}
                    </td>
                    <td className={`${TD} text-right`}>
                      <span className="block font-semibold tabular-nums text-fg">{formatIDR(o.amount_idr)}</span>
                      {o.pay_method === "balance" && o.balance_usd > 0 && (
                        <span className="block text-[12px] tabular-nums text-fg-muted">
                          {o.balance_usd.toLocaleString("en-US", { style: "currency", currency: "USD", minimumFractionDigits: 2, maximumFractionDigits: 4 })} from balance
                        </span>
                      )}
                    </td>
                    <td className={TD}>
                      <Badge tone={ORDER_TONE[o.status] ?? "neutral"}>{o.status}</Badge>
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
