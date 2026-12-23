import { useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Ban, Check, CreditCard, Loader2, Search, ShoppingCart } from "lucide-react";
import { cn } from "@/lib/utils";
import { api, type PaymentOrderAdmin } from "../../lib/api";
import { useToast } from "../../components/Toast";
import { Badge, Button, EmptyState, ErrorBanner, Input, LoadingRegion, Modal, ModalFooter, Skeleton, TablePagination, Textarea, useClientPagination } from "../../components/ui";
import { Panel, REFETCH_MS, TH, THEAD, dateID, errorText, idr, usd } from "./shared";

export const ORDER_STATUS_TONE: Record<string, "success" | "warning" | "danger" | "neutral"> = {
  completed: "success",
  manual: "success",
  pending: "warning",
  failed: "danger",
  expired: "neutral",
  cancelled: "neutral",
};

export const ORDER_STATUS_LABEL: Record<string, string> = {
  completed: "Paid",
  manual: "Approved manually",
  pending: "Pending",
  failed: "Failed",
  expired: "Expired",
  cancelled: "Cancelled",
};

// Statuses an admin can still approve: the gateway may mark an order expired
// or failed even though the customer's payment went through. A cancelled
// order's SumoPod link stays payable, so it can be approved too.
const SETTLEABLE = new Set(["pending", "expired", "failed", "cancelled"]);

const STATUS_TONE = ORDER_STATUS_TONE;
const STATUS_LABEL = ORDER_STATUS_LABEL;

/** Whether an order matches a lowercase search across who paid and which payment it is. */
function orderMatches(o: PaymentOrderAdmin, q: string): boolean {
  return [o.user_email, o.google_sub, o.key_display, o.key_id, o.order_id, o.provider_payment_id, o.coupon_code, STATUS_LABEL[o.status] ?? o.status, String(o.amount_idr)].some((v) =>
    v?.toLowerCase().includes(q),
  );
}

/**
 * `product` limits the list to one product's orders; the backend returns all
 * of them. `searchable` adds a search box above the table.
 */
export function PortalOrders({ product, searchable = false }: { product?: "token"; searchable?: boolean } = {}) {
  const qc = useQueryClient();
  const toast = useToast();
  const [search, setSearch] = useState("");
  const [approving, setApproving] = useState<PaymentOrderAdmin | null>(null);
  const [reason, setReason] = useState("");
  const [cancelling, setCancelling] = useState<PaymentOrderAdmin | null>(null);

  const ordersQuery = useQuery({ queryKey: ["payment-orders"], queryFn: api.paymentOrders, refetchInterval: REFETCH_MS });

  const approve = useMutation({
    mutationFn: ({ id, reason }: { id: string; reason: string }) => api.approvePaymentOrder(id, reason),
    onSuccess: (order) => {
      const hosting = (order?.product ?? approving?.product) === "hosting";
      const token = (order?.product ?? approving?.product) === "token";
      toast.success(
        "Payment approved",
        hosting ? "The instance can now be created on the Hosting page." : token ? "The token package was applied to the user's key." : "Credit added to the user's key.",
      );
      if (token) {
        qc.invalidateQueries({ queryKey: ["token-users"] });
        qc.invalidateQueries({ queryKey: ["token-user"] });
        qc.invalidateQueries({ queryKey: ["token-overview"] });
      }
      if (hosting) qc.invalidateQueries({ queryKey: ["hosting-instances"] });
      qc.invalidateQueries({ queryKey: ["payment-orders"] });
      qc.invalidateQueries({ queryKey: ["payment-summary"] });
      qc.invalidateQueries({ queryKey: ["finance"] });
      setApproving(null);
      setReason("");
    },
  });

  const cancel = useMutation({
    mutationFn: (id: string) => api.cancelPaymentOrder(id, ""),
    onSuccess: () => {
      toast.success("Order cancelled", "The user can now start a new payment.");
      qc.invalidateQueries({ queryKey: ["payment-orders"] });
      qc.invalidateQueries({ queryKey: ["payment-summary"] });
      setCancelling(null);
    },
  });

  const closeCancel = () => {
    setCancelling(null);
    cancel.reset();
  };

  const allOrders = ordersQuery.data?.orders;
  const productOrders = useMemo(() => (product ? (allOrders ?? []).filter((o) => o.product === product) : (allOrders ?? [])), [allOrders, product]);
  const query = searchable ? search.trim().toLowerCase() : "";
  const orders = useMemo(() => (query ? productOrders.filter((o) => orderMatches(o, query)) : productOrders), [productOrders, query]);
  const pending = productOrders.filter((o) => o.status === "pending").length;
  const { paged, page, pages, setPage, total } = useClientPagination(orders, 10);

  const close = () => {
    setApproving(null);
    approve.reset();
  };

  return (
    <Panel
      icon={ShoppingCart}
      title={product === "token" ? "Token package orders" : "Portal orders"}
      subtitle={
        product === "token"
          ? "Token package purchases through the payment gateway, with manual approval."
          : "User credit top-ups through the payment gateway, with manual approval."
      }
      action={pending > 0 ? <Badge tone="warning">{pending} pending</Badge> : undefined}
    >
      {ordersQuery.isLoading ? (
        <LoadingRegion label="Loading portal orders" className="space-y-2 p-4">
          {[0, 1, 2].map((i) => (
            <Skeleton key={i} className="h-10 w-full" />
          ))}
        </LoadingRegion>
      ) : ordersQuery.isError && !ordersQuery.data ? (
        <div className="p-4">
          <ErrorBanner message={`Couldn't load portal orders. ${errorText(ordersQuery.error)}`} />
        </div>
      ) : productOrders.length === 0 ? (
        <EmptyState
          icon={ShoppingCart}
          size="sm"
          title={product === "token" ? "No token package orders yet" : "No payments yet"}
          hint={product === "token" ? "Orders show up here as soon as a customer starts a token package payment." : "Portal top-ups show up here as soon as a user starts a payment."}
        />
      ) : (
        <>
          {searchable && (
            <div className="border-b border-line px-4 py-3" role="search" aria-label="Filter orders">
              <label className="relative block min-w-0 sm:w-80">
                <span className="sr-only">Search orders</span>
                <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-fg-faint" strokeWidth={1.75} aria-hidden="true" />
                <Input
                  type="search"
                  value={search}
                  onChange={(e) => {
                    setSearch(e.target.value);
                    setPage(1);
                  }}
                  placeholder="Search email, key, payment ID or status"
                  className="pl-8"
                />
              </label>
            </div>
          )}
          {orders.length === 0 ? (
            <EmptyState icon={Search} size="sm" title="No order matches" hint={`Nothing matches "${search.trim()}". Search by email, key, payment ID, status or amount, or clear the search.`} />
          ) : (
        <>
          <div className="overflow-x-auto" role="region" aria-label="Portal orders table" tabIndex={0}>
            <table className="w-full min-w-[960px] text-[13px]">
              <thead>
                <tr className={THEAD}>
                  <th scope="col" className={TH}>User</th>
                  <th scope="col" className={TH}>Key</th>
                  <th scope="col" className={cn(TH, "text-right")}>Amount</th>
                  <th scope="col" className={cn(TH, "text-right")}>Credit</th>
                  <th scope="col" className={TH}>Status</th>
                  <th scope="col" className={TH}>Invoice created</th>
                  <th scope="col" className={TH}>Paid</th>
                  <th scope="col" className={cn(TH, "text-right")}>
                    <span className="sr-only">Actions</span>
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {paged.map((o) => (
                  <tr key={o.order_id} className="transition-colors hover:bg-hover">
                    <td className="px-4 py-2.5">
                      <p className="flex flex-wrap items-center gap-1.5 text-fg">
                        {o.user_email || o.google_sub || "-"}
                        {o.product === "hosting" && <Badge tone="accent">Hosting</Badge>}
                        {o.product === "token" && <Badge tone="accent">Token</Badge>}
                      </p>
                      <p className="font-mono text-[11px] text-fg-muted">{o.provider_payment_id}</p>
                    </td>
                    <td className="px-4 py-2.5 font-mono text-[12px] text-fg-muted">{o.key_display || o.key_id}</td>
                    <td className="whitespace-nowrap px-4 py-2.5 text-right tabular-nums">
                      {idr(o.amount_idr)}
                      {o.coupon_code && <p className="text-[11px] text-fg-muted">Coupon <span className="font-mono">{o.coupon_code}</span></p>}
                    </td>
                    <td className="whitespace-nowrap px-4 py-2.5 text-right font-semibold tabular-nums">
                      {o.product === "hosting" || o.product === "token" ? <span className="font-normal text-fg-muted">-</span> : usd(o.credit_usd)}
                    </td>
                    <td className="px-4 py-2.5">
                      <Badge tone={STATUS_TONE[o.status] ?? "neutral"}>{STATUS_LABEL[o.status] ?? o.status}</Badge>
                    </td>
                    <td className="whitespace-nowrap px-4 py-2.5 tabular-nums text-fg-muted">{dateID(o.created_at, true)}</td>
                    <td className="whitespace-nowrap px-4 py-2.5 tabular-nums">{o.paid_at ? dateID(o.paid_at, true) : "-"}</td>
                    <td className="px-4 py-2.5 text-right">
                      <div className="flex justify-end gap-2">
                        {o.status === "pending" && o.product !== "hosting" && (
                          <Button variant="danger" onClick={() => setCancelling(o)} title="Cancel this payment link">
                            <Ban aria-hidden="true" /> Cancel
                          </Button>
                        )}
                        {SETTLEABLE.has(o.status) && (
                          <Button variant="ghost" onClick={() => setApproving(o)} title="Approve manually">
                            <Check aria-hidden="true" /> Approve
                          </Button>
                        )}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <TablePagination page={page} pages={pages} total={total} onPage={setPage} label="Portal order pages" />
        </>
          )}
        </>
      )}

      {approving && (
        <Modal open onClose={close} title="Approve payment">
          <div className="space-y-3 px-5 py-4">
            <p className="text-[13px] text-fg-muted">
              {approving.product === "hosting"
                ? `Mark the ${idr(approving.amount_idr)} hosting order from ${approving.user_email || approving.key_id} as paid. The instance can then be created on the Hosting page.`
                : approving.product === "token"
                  ? `Mark the ${idr(approving.amount_idr)} token package order from ${approving.user_email || approving.key_id} as paid. The package is applied to their key right away.`
                  : `Add ${usd(approving.credit_usd)} credit to ${approving.user_email || approving.key_id}.`}{" "}
              This can't be reversed automatically.
            </p>
            {approving.status !== "pending" && (
              <p className="text-[13px] text-fg">
                The gateway marked this order {STATUS_LABEL[approving.status]?.toLowerCase() ?? approving.status}. Approve it only after you find the payment in SumoPod.
              </p>
            )}
            <Textarea
              value={reason}
              onChange={(e) => setReason(e.target.value)}
              placeholder="Reason, for example: bank transfer checked"
              aria-label="Approval reason"
              rows={3}
            />
            {approve.isError && <ErrorBanner message={`Approval failed. ${errorText(approve.error)}`} />}
          </div>
          <ModalFooter>
            <Button variant="ghost" onClick={close}>
              Cancel
            </Button>
            <Button onClick={() => approve.mutate({ id: approving.order_id, reason })} disabled={approve.isPending}>
              {approve.isPending ? <Loader2 className="animate-spin" aria-hidden="true" /> : <CreditCard aria-hidden="true" />}
              {approving.product === "hosting" || approving.product === "token" ? "Approve payment" : "Approve and add credit"}
            </Button>
          </ModalFooter>
        </Modal>
      )}

      {cancelling && (
        <Modal open onClose={closeCancel} title="Cancel payment">
          <div className="space-y-3 px-5 py-4">
            <p className="text-[13px] text-fg-muted">
              Cancel the unpaid {idr(cancelling.amount_idr)} order from {cancelling.user_email || cancelling.key_id}, so they can start a new payment
              without waiting for this link to expire.
            </p>
            <p className="text-[13px] text-fg">
              SumoPod keeps the old link open until it expires. If the user still pays it, the credit is added as usual.
            </p>
            {cancel.isError && <ErrorBanner message={`Cancel failed. ${errorText(cancel.error)}`} />}
          </div>
          <ModalFooter>
            <Button variant="ghost" onClick={closeCancel}>
              Keep order
            </Button>
            <Button variant="danger" onClick={() => cancel.mutate(cancelling.order_id)} disabled={cancel.isPending}>
              {cancel.isPending ? <Loader2 className="animate-spin" aria-hidden="true" /> : <Ban aria-hidden="true" />}
              Cancel order
            </Button>
          </ModalFooter>
        </Modal>
      )}
    </Panel>
  );
}
