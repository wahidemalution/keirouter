package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

func createTokenCoupon(t *testing.T, s *Server, body string) string {
	t.Helper()
	rec := adminHostingCall(s, http.MethodPost, "/token-packages/coupons", "", body, s.adminCreateTokenCoupon)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	var out struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	return out.ID
}

func couponOrderBody(pkgID, idem, coupon, extra string) string {
	return `{"terms_version":"` + tokenpkg.TermsVersion + `","package_id":"` + pkgID + `","idempotency_key":"` + idem +
		`","coupon_code":"` + coupon + `"` + extra + `}`
}

func refusalCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var out struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out), rec.Body.String())
	return out.Error.Code
}

func tokenOrderOf(t *testing.T, s *Server, rec *httptest.ResponseRecorder) store.PaymentOrder {
	t.Helper()
	var out struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out), rec.Body.String())
	o, err := s.db.PaymentOrders().Get(t.Context(), out.ID)
	require.NoError(t, err)
	return o
}

func requireCounts(t *testing.T, s *Server, id string, used, held int) {
	t.Helper()
	u, h := couponCounts(t, s, id)
	require.Equal(t, [2]int{used, held}, [2]int{u, h}, "used, held")
}

func TestTokenCoupon_GatewayHoldPayAndOneUsePerUser(t *testing.T) {
	s, tok, calls := tokenPortalServer(t)
	s.cfg.Payment.Provider, s.cfg.Payment.WebhookToken = "sumopod", "whtok"
	id := createTokenCoupon(t, s, `{"code":"hemat20","kind":"discount","discount_type":"percent","discount_value":20,"max_uses":1}`)

	rec := createTokenOrder(t, s, tok, couponOrderBody("tp-100m", "a", " hemat20 ", ""))
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	o := tokenOrderOf(t, s, rec)
	require.EqualValues(t, 207200, o.AmountIDR, "259000 less 20%%")
	require.EqualValues(t, 259000, o.BaseAmountIDR)
	require.Equal(t, "HEMAT20", o.CouponCode)
	requireCounts(t, s, id, 0, 1)

	// The same choice opens the same link, although its own hold fills the quota.
	rec = createTokenOrder(t, s, tok, couponOrderBody("tp-100m", "b", "HEMAT20", ""))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, o.ID, tokenOrderOf(t, s, rec).ID)
	// Another package cannot open a second link on the same coupon use.
	rec = createTokenOrder(t, s, tok, couponOrderBody("tp-20m", "c", "HEMAT20", ""))
	require.Equal(t, http.StatusConflict, rec.Code)
	require.Equal(t, "coupon_pending", refusalCode(t, rec))
	// The same idempotency key without the coupon is another request.
	rec = createTokenOrder(t, s, tok, couponOrderBody("tp-100m", "a", "", ""))
	require.Equal(t, "idempotency_conflict", refusalCode(t, rec))
	// Without the coupon a full-price link opens; it does not reuse the discounted one.
	rec = createTokenOrder(t, s, tok, couponOrderBody("tp-100m", "d", "", ""))
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	require.EqualValues(t, 259000, tokenOrderOf(t, s, rec).AmountIDR)
	require.EqualValues(t, 2, calls.Load())

	// The quota is one, so nobody else can take it.
	other := addPortalUser(t, s, "other")
	rec = createTokenOrder(t, s, other, couponOrderBody("tp-100m", "o", "HEMAT20", ""))
	require.Equal(t, "coupon_exhausted", refusalCode(t, rec))

	sendWebhook(t, s, "payment.completed", o.ProviderPaymentID, "")
	sendWebhook(t, s, "payment.completed", o.ProviderPaymentID, "")
	requireCounts(t, s, id, 1, 0)
	rec = createTokenOrder(t, s, tok, couponOrderBody("tp-100m", "e", "HEMAT20", ""))
	require.Equal(t, "coupon_already_used", refusalCode(t, rec))

	page, aerr := s.listTokenOrders(t.Context(), "gsub", "", 10)
	require.Nil(t, aerr)
	for _, v := range page.Orders {
		if v.ID == o.ID {
			require.Equal(t, "HEMAT20", v.CouponCode)
			require.EqualValues(t, 51800, v.CouponIDR)
		}
	}
}

func TestTokenCoupon_ExpiredLinkGivesTheUseBack(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	s.cfg.Payment.Provider, s.cfg.Payment.WebhookToken = "sumopod", "whtok"
	id := createTokenCoupon(t, s, `{"code":"BALIK","kind":"discount","discount_type":"fixed","discount_value":9000,"max_uses":1}`)
	o := tokenOrderOf(t, s, createTokenOrder(t, s, tok, couponOrderBody("tp-20m", "a", "BALIK", "")))
	require.EqualValues(t, 50000, o.AmountIDR)
	sendWebhook(t, s, "payment.expired", o.ProviderPaymentID, "")
	requireCounts(t, s, id, 0, 0)

	// A link that lapses without any webhook frees its hold at the next lookup.
	rec := createTokenOrder(t, s, tok, couponOrderBody("tp-20m", "b", "BALIK", ""))
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	requireCounts(t, s, id, 0, 1)
	_, err := s.db.SQL().ExecContext(t.Context(), `UPDATE hosting_coupon_redemptions SET reserved_until = '2020-01-01T00:00:00Z' WHERE status = 'reserved'`)
	require.NoError(t, err)
	other := addPortalUser(t, s, "other")
	rec = createTokenOrder(t, s, other, couponOrderBody("tp-20m", "o", "BALIK", ""))
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	requireCounts(t, s, id, 0, 1)
}

func TestTokenCoupon_CancelledOrderKeepsTheHold(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	id := createTokenCoupon(t, s, `{"code":"BATAL","kind":"discount","discount_type":"percent","discount_value":10}`)
	o := tokenOrderOf(t, s, createTokenOrder(t, s, tok, couponOrderBody("tp-20m", "a", "BATAL", "")))
	rec := adminHostingCall(s, http.MethodPost, "/payments/orders/x/cancel", o.ID, `{}`, s.adminCancelPaymentOrder)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	// The cancelled link can still be paid, so a second discounted link must wait.
	requireCounts(t, s, id, 0, 1)
	rec = createTokenOrder(t, s, tok, couponOrderBody("tp-20m", "b", "BATAL", ""))
	require.Equal(t, "coupon_pending", refusalCode(t, rec))
}

func TestTokenCoupon_RefundedPaymentGivesTheUseBack(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	s.cfg.Payment.Provider, s.cfg.Payment.WebhookToken = "sumopod", "whtok"
	id := createTokenCoupon(t, s, `{"code":"REFUND","kind":"discount","discount_type":"percent","discount_value":10}`)
	o := tokenOrderOf(t, s, createTokenOrder(t, s, tok, couponOrderBody("tp-20m", "a", "REFUND", "")))
	_, err := s.db.SQL().ExecContext(t.Context(), `UPDATE payment_orders SET token_family_id = 'gone' WHERE id = ?`, o.ID)
	require.NoError(t, err)
	sendWebhook(t, s, "payment.completed", o.ProviderPaymentID, "")
	got, err := s.db.PaymentOrders().Get(t.Context(), o.ID)
	require.NoError(t, err)
	require.Contains(t, got.Reason, "refund_required")
	requireCounts(t, s, id, 0, 0)
}

func TestTokenCoupon_BalancePurchase(t *testing.T) {
	s, payg := balanceOrderServer(t)
	id := createTokenCoupon(t, s, `{"code":"SALDO","kind":"discount","discount_type":"fixed","discount_value":9000,"max_uses":1}`)
	before := paygLimit(t, s, payg)

	in := newBalanceInput("tp-20m")
	in.CouponCode = "SALDO"
	wrong := int64(1)
	in.ExpectedPayMicros = &wrong
	buyErr(t, s, tokenTestSub, in, http.StatusConflict, "price_changed")
	requireCounts(t, s, id, 0, 0)

	in.ExpectedPayMicros = nil
	res := buyOK(t, s, tokenTestSub, in)
	require.EqualValues(t, 50000, res.Order.AmountIDR)
	require.EqualValues(t, 3_125_000, res.Order.BalanceMicros)
	require.EqualValues(t, before-3_125_000, paygLimit(t, s, payg))
	requireCounts(t, s, id, 1, 0)

	// A retry replays; the same key for another coupon is refused.
	require.True(t, buyOK(t, s, tokenTestSub, in).Replayed)
	in.CouponCode = ""
	buyErr(t, s, tokenTestSub, in, http.StatusConflict, "idempotency_conflict")
	again := newBalanceInput("tp-20m")
	again.CouponCode = "SALDO"
	buyErr(t, s, tokenTestSub, again, http.StatusConflict, "coupon_already_used")

	addBalanceUser(t, s, "sub-b", 10_000_000)
	again.IdempotencyKey = uuid.NewString()
	buyErr(t, s, "sub-b", again, http.StatusConflict, "coupon_exhausted")
	require.Empty(t, tokenOrdersOf(t, s, "sub-b"))
}

// A purchase that fails after the coupon was taken must give back both the
// money and the use.
func TestTokenCoupon_BalanceRollback(t *testing.T) {
	s, payg := balanceOrderServer(t)
	id := createTokenCoupon(t, s, `{"code":"GAGAL","kind":"discount","discount_type":"percent","discount_value":10}`)
	before := paygLimit(t, s, payg)
	s.balanceOrderBeforeCommit = func() error { return http.ErrAbortHandler }
	in := newBalanceInput("tp-20m")
	in.CouponCode = "GAGAL"
	buyErr(t, s, tokenTestSub, in, http.StatusInternalServerError, "internal_error")
	require.Equal(t, before, paygLimit(t, s, payg))
	requireCounts(t, s, id, 0, 0)
}

func TestTokenCoupon_ParallelBuyersNeverPassTheQuota(t *testing.T) {
	s, _ := balanceOrderServer(t)
	id := createTokenCoupon(t, s, `{"code":"REBUTAN","kind":"discount","discount_type":"percent","discount_value":10,"max_uses":2}`)
	const buyers = 6
	users := make([]store.PortalUser, buyers)
	for i := range users {
		sub := "race-" + strconv.Itoa(i)
		addBalanceUser(t, s, sub, 10_000_000)
		users[i] = portalUser(t, s, sub)
	}
	var wg sync.WaitGroup
	errs := make([]*apiErr, buyers)
	for i := range users {
		wg.Add(1)
		go func() {
			defer wg.Done()
			in := newBalanceInput("tp-20m")
			in.CouponCode = "REBUTAN"
			_, errs[i] = s.buyTokenPackageFromBalance(t.Context(), users[i], in)
		}()
	}
	wg.Wait()
	won := 0
	for _, e := range errs {
		if e == nil {
			won++
		}
	}
	used, held := couponCounts(t, s, id)
	require.LessOrEqual(t, won, 2, "%v", errs)
	require.Positive(t, won)
	require.Equal(t, won, used)
	require.Zero(t, held)
}

func TestTokenCoupon_StacksAfterUserDiscountAndStopsAtMinimum(t *testing.T) {
	s, _ := balanceOrderServer(t) // gateway minimum 10000
	pkg, err := s.db.TokenPackages().Get(t.Context(), "tp-20m")
	require.NoError(t, err)
	user := store.PortalUser{TokenDiscountPct: 10}
	c := store.HostingCoupon{Kind: store.CouponKindDiscount, DiscountType: store.CouponDiscountPercent, DiscountValue: 50}
	pay, off, err := s.tokenPriceIDR(pkg, user, &c)
	require.NoError(t, err)
	require.Equal(t, [2]int64{26550, 26550}, [2]int64{pay, off}, "59000 less 10%%, then half")
	c.DiscountValue = 100
	pay, off, err = s.tokenPriceIDR(pkg, user, &c)
	require.NoError(t, err)
	require.Equal(t, [2]int64{10000, 43100}, [2]int64{pay, off})
	// A price already under the minimum is left alone.
	pkg.PriceIDR = 8000
	pay, off, err = s.tokenPriceIDR(pkg, store.PortalUser{}, &c)
	require.NoError(t, err)
	require.Equal(t, [2]int64{8000, 0}, [2]int64{pay, off})
}

func TestTokenCoupon_CheckAndRefusals(t *testing.T) {
	s, _ := balanceOrderServer(t)
	past, future := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	disc := `"kind":"discount","discount_type":"percent","discount_value":10`
	createTokenCoupon(t, s, `{"code":"ONLY100",`+disc+`,"package_ids":["tp-100m"]}`)
	createTokenCoupon(t, s, `{"code":"LAMA",`+disc+`,"expires_at":"`+past+`"}`)
	createTokenCoupon(t, s, `{"code":"NANTI",`+disc+`,"starts_at":"`+future+`"}`)
	createTokenCoupon(t, s, `{"code":"MATI",`+disc+`,"active":false}`)
	createCoupon(t, s, `{"code":"HOSTING1",`+disc+`}`)
	for code, want := range map[string]string{
		"ONLY100": "coupon_wrong_package", "LAMA": "coupon_expired", "NANTI": "coupon_not_started",
		"MATI": "coupon_inactive", "HOSTING1": "coupon_not_found", "x\x00": "coupon_not_found",
		strings.Repeat("A", 65): "coupon_not_found",
	} {
		_, aerr := s.quoteTokenOrder(t.Context(), tokenTestSub, "tp-20m", code)
		require.NotNil(t, aerr, code)
		require.Equal(t, want, aerr.Code, code)
	}
	q, aerr := s.quoteTokenOrder(t.Context(), tokenTestSub, "tp-100m", "ONLY100")
	require.Nil(t, aerr)
	require.EqualValues(t, 233100, q.PayIDR)
	require.EqualValues(t, 25900, q.CouponIDR)
}

func TestTokenCoupon_AttemptsAreLimited(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	check := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.handlePortalCheckTokenCoupon(rec, portalReq(http.MethodPost, "/portal/api/token/coupons/check", `{"code":"TEBAK","package_id":"tp-20m"}`, tok))
		return rec
	}
	for range tokenCouponTriesPerMinute {
		require.Equal(t, "coupon_not_found", refusalCode(t, check()))
	}
	require.Equal(t, http.StatusTooManyRequests, check().Code)
	// Checkout shares the limit, so it cannot be used to guess codes.
	rec := createTokenOrder(t, s, tok, couponOrderBody("tp-20m", "a", "TEBAK", ""))
	require.Equal(t, http.StatusTooManyRequests, rec.Code)
	rec = createTokenOrder(t, s, tok, couponOrderBody("tp-20m", "b", "", ""))
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
}

func TestTokenCoupon_AdminKeepsProductsApart(t *testing.T) {
	s, _ := balanceOrderServer(t)
	disc := `"kind":"discount","discount_type":"percent","discount_value":10`
	for _, body := range []string{
		`{"code":"HARI","kind":"bonus_days","bonus_days":3}`, `{"code":"GRATIS","kind":"free"}`,
		`{"code":"SALAH",` + disc + `,"package_ids":["nope"]}`,
	} {
		rec := adminHostingCall(s, http.MethodPost, "/token-packages/coupons", "", body, s.adminCreateTokenCoupon)
		require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	}
	id := createTokenCoupon(t, s, `{"code":"SAMA",`+disc+`,"package_ids":["tp-20m"]}`)
	createCoupon(t, s, `{"code":"SAMA",`+disc+`}`) // the same code for the other product

	list := func(h http.HandlerFunc) string {
		return adminHostingCall(s, http.MethodGet, "/x", "", "", h).Body.String()
	}
	require.Contains(t, list(s.adminListTokenCoupons), id)
	require.NotContains(t, list(s.adminListHostingCoupons), id)
	rec := adminHostingCall(s, http.MethodPut, "/x", id, `{"code":"SAMA",`+disc+`}`, s.adminUpdateHostingCoupon)
	require.Equal(t, http.StatusNotFound, rec.Code)
	rec = adminHostingCall(s, http.MethodDelete, "/x", id, "", s.adminDeleteHostingCoupon)
	require.Equal(t, http.StatusNotFound, rec.Code)

	// A coupon stays editable after its package is deleted, and stays limited to it.
	require.NoError(t, s.db.TokenPackages().Delete(t.Context(), "tp-20m"))
	rec = adminHostingCall(s, http.MethodPut, "/x", id, `{"code":"SAMA",`+disc+`,"note":"n","package_ids":["tp-20m"]}`, s.adminUpdateTokenCoupon)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	c, err := s.db.HostingCoupons().Get(t.Context(), id)
	require.NoError(t, err)
	require.Equal(t, []string{"tp-20m"}, c.PackageIDs)
	rec = adminHostingCall(s, http.MethodDelete, "/x", id, "", s.adminDeleteTokenCoupon)
	require.Equal(t, http.StatusOK, rec.Code)
}

// A payment may succeed after a failed try, so a failed order keeps its hold:
// otherwise the user could pay two discounted links with one coupon use.
func TestTokenCoupon_FailedPaymentKeepsTheHold(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	s.cfg.Payment.Provider, s.cfg.Payment.WebhookToken = "sumopod", "whtok"
	id := createTokenCoupon(t, s, `{"code":"ULANG","kind":"discount","discount_type":"percent","discount_value":10}`)
	o := tokenOrderOf(t, s, createTokenOrder(t, s, tok, couponOrderBody("tp-20m", "a", "ULANG", "")))
	sendWebhook(t, s, "payment.failed", o.ProviderPaymentID, "")
	requireCounts(t, s, id, 0, 1)
	rec := createTokenOrder(t, s, tok, couponOrderBody("tp-20m", "b", "ULANG", ""))
	require.Equal(t, "coupon_pending", refusalCode(t, rec))
	sendWebhook(t, s, "payment.completed", o.ProviderPaymentID, "")
	requireCounts(t, s, id, 1, 0)
}
