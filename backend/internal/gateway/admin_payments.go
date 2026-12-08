package gateway

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// adminListPaymentOrders returns every payment order for the Payments page.
func (s *Server) adminListPaymentOrders(w http.ResponseWriter, r *http.Request) {
	orders, err := s.db.PaymentOrders().ListAll(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	out := make([]map[string]any, 0, len(orders))
	for _, o := range orders {
		view := s.orderView(o)
		view["google_sub"] = o.GoogleSub
		view["key_id"] = o.KeyID
		view["provider"] = o.Provider
		view["provider_payment_id"] = o.ProviderPaymentID
		view["actor"] = o.Actor
		view["hosting_instance_id"] = o.HostingInstanceID
		view["terms_version"] = o.TermsVersion
		view["terms_accepted_at"] = o.TermsAcceptedAt
		if key, kerr := s.identity.Get(r.Context(), o.KeyID); kerr == nil {
			view["key_display"] = key.Display
		}
		if u, uerr := s.db.PortalUsers().GetBySub(r.Context(), o.GoogleSub); uerr == nil {
			view["user_email"] = u.Email
		}
		out = append(out, view)
	}
	writeJSON(w, http.StatusOK, map[string]any{"orders": out})
}

// adminPaymentSummary aggregates revenue and credit totals, plus operator
// economics derived from usage: the pre-markup upstream cost (what the operator
// pays providers) and the resulting profit on what users were charged.
func (s *Server) adminPaymentSummary(w http.ResponseWriter, r *http.Request) {
	orders, err := s.db.PaymentOrders().ListAll(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	var totalIDR, totalCredit, tokenIDR, fromBalanceIDR, fromBalanceOrders int64
	counts := map[string]int{}
	tokenCounts := map[string]int{}
	for _, o := range orders {
		paid := o.Status == store.PaymentCompleted || o.Status == store.PaymentManual
		switch productOrCredit(o.Product) {
		case store.ProductCredit:
			counts[string(o.Status)]++
			if paid {
				totalIDR += o.AmountIDR
				totalCredit += o.CreditMicros
			}
		case store.ProductToken:
			// Kept apart so token sales never read as PAYG credit sold.
			// A package paid from the PAYG balance spends credit already
			// counted when it was sold, so it is not revenue.
			if o.PayMethod == store.PayMethodBalance {
				if paid {
					fromBalanceIDR += o.AmountIDR
					fromBalanceOrders++
				}
				continue
			}
			tokenCounts[string(o.Status)]++
			if paid {
				tokenIDR += o.AmountIDR
			}
		}
		// hosting revenue is reported on the Hosting finance page
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"total_idr":             totalIDR,
		"total_credit_usd":      float64(totalCredit) / 1_000_000,
		"count_by_status":       counts,
		"token_total_idr":       tokenIDR,
		"token_count_by_status": tokenCounts,
		// Packages bought with PAYG balance: not revenue, shown apart.
		"token_from_balance_idr":    fromBalanceIDR,
		"token_from_balance_orders": fromBalanceOrders,
	})
}

// adminUsageEconomics returns lifetime operator economics computed from usage:
// charged revenue, pre-markup upstream cost, and profit. Only requests with a
// known upstream cost contribute to the margin so missing prices cannot inflate
// profit.
func (s *Server) adminUsageEconomics(w http.ResponseWriter, r *http.Request) {
	profit, err := s.usage.ProfitSince(r.Context(), store.DefaultTenantID, time.Time{})
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	billed := float64(profit.BilledNanos) / 1_000_000_000
	upstream := float64(profit.UpstreamNanos) / 1_000_000_000
	covered := float64(profit.CoveredNanos) / 1_000_000_000
	marginPct := 0.0
	if covered > 0 {
		marginPct = (covered - upstream) / covered * 100
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"billed_usd":      billed,
		"upstream_usd":    upstream,
		"profit_usd":      covered - upstream,
		"margin_pct":      marginPct,
		"requests":        profit.Requests,
		"priced_requests": profit.PricedRequests,
		"unpriced_usd":    billed - covered,
	})
}

// adminApprovePaymentOrder manually settles an order that is pending, or
// that the gateway marked expired or failed before the money arrived.
func (s *Server) adminApprovePaymentOrder(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var body struct {
		Reason string `json:"reason"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	reason := strings.TrimSpace(body.Reason)
	if len(reason) > 500 {
		writeError(w, http.StatusBadRequest, "reason must be 500 characters or fewer")
		return
	}
	order, err := s.db.PaymentOrders().Get(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "order not found")
			return
		}
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	if order.PayMethod == store.PayMethodBalance {
		writeError(w, http.StatusConflict, "order was paid from the balance")
		return
	}
	if !order.Status.Settleable() {
		writeError(w, http.StatusConflict, "order is already "+string(order.Status))
		return
	}
	if order.Product == store.ProductHosting {
		applied, herr := s.markHostingOrderPaid(r.Context(), order, store.PaymentManual, "dashboard", reason)
		if herr != nil {
			writeError(w, http.StatusInternalServerError, sanitizeError(s.log, herr, "internal server error"))
			return
		}
		if !applied {
			writeError(w, http.StatusConflict, "order was already handled")
			return
		}
		updated, gerr := s.db.PaymentOrders().Get(r.Context(), order.ID)
		if gerr != nil {
			writeError(w, http.StatusInternalServerError, sanitizeError(s.log, gerr, "internal server error"))
			return
		}
		writeJSON(w, http.StatusOK, s.orderView(updated))
		return
	}
	if order.Product == store.ProductToken {
		applied, terr := s.markTokenOrderPaid(r.Context(), order, store.PaymentManual, "dashboard", reason)
		if terr != nil {
			writeError(w, http.StatusInternalServerError, sanitizeError(s.log, terr, "internal server error"))
			return
		}
		updated, gerr := s.db.PaymentOrders().Get(r.Context(), order.ID)
		if gerr != nil {
			writeError(w, http.StatusInternalServerError, sanitizeError(s.log, gerr, "internal server error"))
			return
		}
		if !applied {
			if strings.HasPrefix(updated.Reason, "refund_required: ") {
				writeError(w, http.StatusConflict, "package could not be applied; refund the payment ("+updated.Reason+")")
				return
			}
			writeError(w, http.StatusConflict, "order was already handled")
			return
		}
		writeJSON(w, http.StatusOK, s.orderView(updated))
		return
	}
	updated, budget, applied, err := s.creditPaymentOrder(r.Context(), order, store.PaymentManual, "dashboard", reason)
	if err != nil {
		if errors.Is(err, ErrKeyDisabled) {
			writeError(w, http.StatusConflict, "order key is disabled")
			return
		}
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	if !applied {
		writeError(w, http.StatusConflict, "order was already handled")
		return
	}
	view := s.orderView(updated)
	view["budget_limit_usd"] = float64(budget.LimitMicros) / 1_000_000
	writeJSON(w, http.StatusOK, view)
}

// adminCancelPaymentOrder cancels an unpaid credit or token order so the user
// can start a new payment before the old link expires. SumoPod has no cancel
// call: if the user still pays the old link, the webhook settles the order as
// usual.
func (s *Server) adminCancelPaymentOrder(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	var body struct {
		Reason string `json:"reason"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	reason := strings.TrimSpace(body.Reason)
	if len(reason) > 500 {
		writeError(w, http.StatusBadRequest, "reason must be 500 characters or fewer")
		return
	}
	order, err := s.db.PaymentOrders().Get(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "order not found")
			return
		}
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	if p := productOrCredit(order.Product); p != store.ProductCredit && p != store.ProductToken {
		writeError(w, http.StatusConflict, "only credit top-up and token package orders can be cancelled")
		return
	}
	if order.PayMethod == store.PayMethodBalance {
		writeError(w, http.StatusConflict, "order was paid from the balance")
		return
	}
	if order.Status != store.PaymentPending {
		writeError(w, http.StatusConflict, "order is already "+string(order.Status))
		return
	}
	tx, err := s.db.SQL().BeginTx(r.Context(), nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	applied, err := s.db.PaymentOrders().TransitionOnTx(r.Context(), tx, order.ID, store.PaymentPending, store.PaymentCancelled, "dashboard", reason, "")
	if err != nil {
		_ = tx.Rollback()
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	if !applied {
		_ = tx.Rollback()
		writeError(w, http.StatusConflict, "order was already handled")
		return
	}
	if err := tx.Commit(); err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	updated, err := s.db.PaymentOrders().Get(r.Context(), order.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, sanitizeError(s.log, err, "internal server error"))
		return
	}
	writeJSON(w, http.StatusOK, s.orderView(updated))
}
