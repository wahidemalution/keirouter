package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

func priceBody(t *testing.T, fields map[string]any) string {
	t.Helper()
	if _, ok := fields["terms_version"]; !ok {
		fields["terms_version"] = tokenpkg.TermsVersion
	}
	b, err := json.Marshal(fields)
	require.NoError(t, err)
	return string(b)
}

// priceChangedQuote checks a price_changed refusal and returns its quote.
func priceChangedQuote(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
		Quote map[string]any `json:"quote"`
	}
	body := rec.Body.String()
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out), body)
	require.Equal(t, http.StatusConflict, rec.Code, body)
	require.Equal(t, "price_changed", out.Error.Code)
	require.NotNil(t, out.Quote, body)
	return out.Quote
}

func TestBalanceOrderExpectedPrice(t *testing.T) {
	s, payg := balanceOrderServer(t)
	in := newBalanceInput("tp-20m")
	in.NewKeyName = "ci"

	wrong := int64(tp20mMicros - 1)
	in.ExpectedPayMicros = &wrong
	_, aerr := s.buyTokenPackageFromBalance(t.Context(), portalUser(t, s, tokenTestSub), in)
	require.NotNil(t, aerr)
	require.Equal(t, http.StatusConflict, aerr.Status)
	require.Equal(t, "price_changed", aerr.Code)
	q, ok := aerr.Extra["quote"].(tokenQuoteJSON)
	require.True(t, ok)
	require.EqualValues(t, tp20mMicros, q.PayMicros)
	require.EqualValues(t, 59000, q.PayIDR)
	// Nothing was written or debited.
	require.Empty(t, tokenOrdersOf(t, s, tokenTestSub))
	require.Empty(t, limitAdjustmentsOf(t, s, payg))
	require.Empty(t, tokenKeysOf(t, s, tokenTestSub))
	require.Equal(t, int64(5_000_000), paygLimit(t, s, payg))

	// The shown price buys, with the same idempotency key.
	right := int64(tp20mMicros)
	in.ExpectedPayMicros = &right
	first := buyOK(t, s, tokenTestSub, in)
	require.False(t, first.Replayed)
	require.Equal(t, int64(5_000_000-tp20mMicros), paygLimit(t, s, payg))

	// A replay ignores the field and returns the stored order.
	in.ExpectedPayMicros = &wrong
	again := buyOK(t, s, tokenTestSub, in)
	require.True(t, again.Replayed)
	require.Equal(t, first.Order.ID, again.Order.ID)
	require.Len(t, limitAdjustmentsOf(t, s, payg), 1)

	// Without the field the purchase goes ahead as before.
	setPaygLimit(t, s, payg, 10_000_000)
	plain := newBalanceInput("tp-20m")
	buyOK(t, s, tokenTestSub, plain)
}

func TestPortalOrderExpectedPrice(t *testing.T) {
	f := newPortalTokFix(t)
	ctx := t.Context()

	// Balance: a stale price is refused with the fresh quote and nothing is
	// written.
	rec := f.portal(t, http.MethodPost, "/portal/api/token/orders", priceBody(t, map[string]any{
		"package_id": "tp-20m", "pay_method": "balance", "key_name": "x", "idempotency_key": "p1",
		"expected_pay_micros": tp20mMicros + 5,
	}), f.tok)
	q := priceChangedQuote(t, rec)
	require.EqualValues(t, tp20mMicros, q["pay_micros"])
	for _, k := range []string{"package_id", "normal_idr", "pay_idr", "discount_pct", "rate_micros", "balance_micros", "balance_after_micros", "gateway_allowed"} {
		require.Contains(t, q, k)
	}
	orders, err := f.h.db.PaymentOrders().ListByKey(ctx, f.paygID)
	require.NoError(t, err)
	require.Empty(t, orders)

	// The quoted price buys, with the same idempotency key.
	rec = f.portal(t, http.MethodPost, "/portal/api/token/orders", priceBody(t, map[string]any{
		"package_id": "tp-20m", "pay_method": "balance", "key_name": "x", "idempotency_key": "p1",
		"expected_pay_micros": q["pay_micros"],
	}), f.tok)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())

	// Gateway: a stale rupiah price makes no link and no order.
	rec = f.portal(t, http.MethodPost, "/portal/api/token/orders", priceBody(t, map[string]any{
		"package_id": "tp-20m", "pay_method": "gateway", "key_id": f.keyID, "idempotency_key": "g1",
		"expected_pay_idr": 60000,
	}), f.tok)
	gq := priceChangedQuote(t, rec)
	require.EqualValues(t, 59000, gq["pay_idr"])
	require.Zero(t, f.links.Load())
	orders, err = f.h.db.PaymentOrders().ListByKey(ctx, f.paygID)
	require.NoError(t, err)
	require.Len(t, orders, 1, "only the balance order")

	// The shown rupiah price opens the link; a replay with another price
	// returns the same order.
	rec = f.portal(t, http.MethodPost, "/portal/api/token/orders", priceBody(t, map[string]any{
		"package_id": "tp-20m", "pay_method": "gateway", "key_id": f.keyID, "idempotency_key": "g1",
		"expected_pay_idr": 59000,
	}), f.tok)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	first := decodeInto[map[string]any](t, rec)
	rec = f.portal(t, http.MethodPost, "/portal/api/token/orders", priceBody(t, map[string]any{
		"package_id": "tp-20m", "pay_method": "gateway", "key_id": f.keyID, "idempotency_key": "g1",
		"expected_pay_idr": 1,
	}), f.tok)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, first["id"], decodeInto[map[string]any](t, rec)["id"])
	require.EqualValues(t, 1, f.links.Load())
}

func TestManagementAPIExpectedPrice(t *testing.T) {
	m := newMgmtFix(t)
	before := decodeInto[map[string]any](t, m.call(t, http.MethodGet, "/v1/balance", "", m.mgmtKey))
	rec := m.call(t, http.MethodPost, "/v1/token-orders", priceBody(t, map[string]any{
		"package_id": "tp-20m", "name": "a", "expected_pay_micros": 1,
	}), m.mgmtKey, "Idempotency-Key", "e1")
	q := priceChangedQuote(t, rec)
	require.EqualValues(t, tp20mMicros, q["pay_micros"])
	bal := decodeInto[map[string]any](t, m.call(t, http.MethodGet, "/v1/balance", "", m.mgmtKey))
	require.Equal(t, before["balance_micros"], bal["balance_micros"])
	require.Equal(t, before["token_keys"], bal["token_keys"])

	rec = m.call(t, http.MethodPost, "/v1/token-orders", priceBody(t, map[string]any{
		"package_id": "tp-20m", "name": "a", "expected_pay_micros": tp20mMicros,
	}), m.mgmtKey, "Idempotency-Key", "e1")
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
}
