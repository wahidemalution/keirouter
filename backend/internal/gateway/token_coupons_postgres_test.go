package gateway

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/payment"
	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

// couponReplicas is tokenPostgresInstances with a working payment gateway
// behind both servers.
func couponReplicas(t *testing.T) [2]*Server {
	t.Helper()
	a, b := tokenPostgresInstances(t)
	var n atomic.Int64
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		id := strconv.FormatInt(n.Add(1), 10)
		writeJSON(w, http.StatusOK, payment.CreateResponse{
			PaymentID: "pay-" + id, PaymentLinkURL: "https://pay.example/" + id, Status: "pending",
			ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		})
	}))
	t.Cleanup(gw.Close)
	for _, s := range []*Server{a, b} {
		s.cfg.Payment.Provider = "sumopod"
		s.paymentClient = payment.NewClient(gw.URL, "k")
	}
	return [2]*Server{a, b}
}

func gatewayCouponBuy(s *Server, u store.PortalUser, idem, pkgID, code string) (store.PaymentOrder, *apiErr) {
	r := httptest.NewRequest(http.MethodPost, "/portal/api/token/orders", nil)
	o, _, aerr := s.checkoutTokenOrder(r, u, createTokenOrderRequest{
		PackageID: pkgID, TermsVersion: tokenpkg.TermsVersion, CouponCode: code,
	}, idem)
	return o, aerr
}

// together runs n calls of f at the same moment.
func together(n int, f func(i int)) {
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			f(i)
		}()
	}
	close(start)
	wg.Wait()
}

// Many users on two replicas want the last uses, by balance and by payment
// link: exactly max_uses of them get one.
func TestPostgresTokenCoupon_QuotaAcrossReplicas(t *testing.T) {
	srv := couponReplicas(t)
	const buyers, quota = 12, 3
	for round := range 5 {
		code := fmt.Sprintf("KUOTA%d", round)
		id := createTokenCoupon(t, srv[0], `{"code":"`+code+`","kind":"discount","discount_type":"percent","discount_value":20,"max_uses":3}`)
		users := make([]store.PortalUser, buyers)
		for i := range users {
			sub := fmt.Sprintf("q-%d-%d", round, i)
			addBalanceUser(t, srv[0], sub, 10_000_000)
			users[i] = portalUser(t, srv[0], sub)
		}
		errs := make([]*apiErr, buyers)
		together(buyers, func(i int) {
			if i%4 < 2 {
				_, errs[i] = gatewayCouponBuy(srv[i%2], users[i], users[i].GoogleSub, "tp-20m", code)
				return
			}
			in := newBalanceInput("tp-20m")
			in.CouponCode = code
			_, errs[i] = srv[i%2].buyTokenPackageFromBalance(t.Context(), users[i], in)
		})
		won := 0
		for i, e := range errs {
			if e == nil {
				won++
				continue
			}
			require.Equal(t, "coupon_exhausted", e.Code, "round %d buyer %d", round, i)
			require.Empty(t, tokenOrdersOf(t, srv[0], users[i].GoogleSub), "a refused buyer must have no order")
		}
		used, held := couponCounts(t, srv[0], id)
		require.Equal(t, quota, won, "round %d", round)
		require.Equal(t, quota, used+held, "round %d", round)
	}
}

// One user sends the same coupon through both replicas and both payment
// methods at once: one discounted order at most.
func TestPostgresTokenCoupon_OneUsePerUserAcrossReplicas(t *testing.T) {
	srv := couponReplicas(t)
	id := createTokenCoupon(t, srv[0], `{"code":"SEKALI","kind":"discount","discount_type":"percent","discount_value":20}`)
	const rounds = 8
	for round := range rounds {
		sub := fmt.Sprintf("one-%d", round)
		addBalanceUser(t, srv[0], sub, 50_000_000)
		user := portalUser(t, srv[0], sub)
		errs := make([]*apiErr, 6)
		together(len(errs), func(i int) {
			pkg := []string{"tp-20m", "tp-100m"}[i/2%2]
			if i%3 == 0 {
				in := newBalanceInput(pkg)
				in.CouponCode = "SEKALI"
				_, errs[i] = srv[i%2].buyTokenPackageFromBalance(t.Context(), user, in)
				return
			}
			_, errs[i] = gatewayCouponBuy(srv[i%2], user, sub+strconv.Itoa(i), pkg, "SEKALI")
		})
		for i, e := range errs {
			if e != nil {
				// balance_changed: the other replica debited the balance first.
				require.Contains(t, []string{"coupon_already_used", "coupon_pending", "balance_changed"}, e.Code, "round %d call %d", round, i)
			}
		}
		discounted := 0
		for _, o := range tokenOrdersOf(t, srv[0], sub) {
			if o.CouponID != "" {
				discounted++
			}
		}
		require.Equal(t, 1, discounted, "round %d", round)
	}
	used, held := couponCounts(t, srv[0], id)
	require.Equal(t, rounds, used+held)
}

// The payment, its duplicate and the expiry of the hold arrive together on
// both replicas: the use is counted once and the package granted once.
func TestPostgresTokenCoupon_SettlementRacesExpiry(t *testing.T) {
	srv := couponReplicas(t)
	id := createTokenCoupon(t, srv[0], `{"code":"LUNAS","kind":"discount","discount_type":"percent","discount_value":20}`)
	const rounds = 10
	for round := range rounds {
		sub := fmt.Sprintf("pay-%d", round)
		addBalanceUser(t, srv[0], sub, 0)
		o, aerr := gatewayCouponBuy(srv[0], portalUser(t, srv[0], sub), sub, "tp-20m", "LUNAS")
		require.Nil(t, aerr, "%+v", aerr)
		errs := make([]error, 6)
		var applied atomic.Int32
		together(len(errs), func(i int) {
			s := srv[i%2]
			if i < 4 {
				ok, err := s.markTokenOrderPaid(t.Context(), o, store.PaymentCompleted, "webhook", "")
				if errs[i] = err; ok {
					applied.Add(1)
				}
				return
			}
			_, errs[i] = s.db.HostingCoupons().ReleaseExpired(t.Context(), id, time.Now().Add(3*time.Hour))
		})
		require.NoError(t, errors.Join(errs...), "round %d", round)
		require.EqualValues(t, 1, applied.Load(), "round %d", round)
		require.Len(t, tokenKeysOf(t, srv[0], sub), 1, "round %d", round)
		requireCounts(t, srv[0], id, round+1, 0)
	}
}

// A payment lands after its hold lapsed while the user checks out again with
// the same coupon. Neither side may fail with a server error, and the
// counters must match the redemptions.
func TestPostgresTokenCoupon_LatePaymentRacesNewCheckout(t *testing.T) {
	srv := couponReplicas(t)
	id := createTokenCoupon(t, srv[0], `{"code":"TELAT","kind":"discount","discount_type":"percent","discount_value":20}`)
	for round := range 25 {
		sub := fmt.Sprintf("late-%d", round)
		addBalanceUser(t, srv[0], sub, 0)
		user := portalUser(t, srv[0], sub)
		o, aerr := gatewayCouponBuy(srv[0], user, sub, "tp-20m", "TELAT")
		require.Nil(t, aerr, "%+v", aerr)
		_, err := srv[0].db.HostingCoupons().ReleaseExpired(t.Context(), id, time.Now().Add(3*time.Hour))
		require.NoError(t, err)
		var payErr error
		var buyErr *apiErr
		together(2, func(i int) {
			if i == 0 {
				_, payErr = srv[0].markTokenOrderPaid(t.Context(), o, store.PaymentCompleted, "webhook", "")
				return
			}
			_, buyErr = gatewayCouponBuy(srv[1], user, sub+"-new", "tp-100m", "TELAT")
		})
		require.NoError(t, payErr, "round %d", round)
		if buyErr != nil {
			require.Less(t, buyErr.Status, 500, "round %d: %+v", round, buyErr)
		}
	}
	var usedRows, heldRows int
	require.NoError(t, srv[0].db.SQL().QueryRowContext(t.Context(), `SELECT
		COUNT(*) FILTER (WHERE status = 'used'), COUNT(*) FILTER (WHERE status = 'reserved')
		FROM hosting_coupon_redemptions WHERE coupon_id = $1`, id).Scan(&usedRows, &heldRows))
	requireCounts(t, srv[0], id, usedRows, heldRows)
}

// An admin deletes a coupon while a checkout is taking a use of it, not yet
// committed: the coupon must stay.
func TestPostgresTokenCoupon_DeleteWaitsForCheckout(t *testing.T) {
	srv := couponReplicas(t)
	ctx := t.Context()
	id := createTokenCoupon(t, srv[0], `{"code":"HAPUS","kind":"discount","discount_type":"percent","discount_value":20}`)
	tx, err := srv[0].db.SQL().BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	now := time.Now()
	require.NoError(t, srv[0].db.HostingCoupons().ReserveOnTx(ctx, tx, id, "sub", "order", now.Add(time.Hour), now))
	done := make(chan error, 1)
	go func() { done <- srv[1].db.HostingCoupons().Delete(ctx, id) }()
	select {
	case err := <-done:
		t.Fatalf("delete did not wait for the checkout: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	require.NoError(t, tx.Commit())
	require.ErrorIs(t, <-done, store.ErrCouponInUse)
	requireCounts(t, srv[0], id, 0, 1)
}

// The hold is being released while its payment settles. The paid use must
// still count, or the user could take the coupon a second time.
func TestPostgresTokenCoupon_PaymentDuringReleaseStillCounts(t *testing.T) {
	srv := couponReplicas(t)
	ctx := t.Context()
	id := createTokenCoupon(t, srv[0], `{"code":"LEPAS","kind":"discount","discount_type":"percent","discount_value":20,"max_uses":1}`)
	addBalanceUser(t, srv[0], "rel", 0)
	user := portalUser(t, srv[0], "rel")
	o, aerr := gatewayCouponBuy(srv[0], user, "rel", "tp-20m", "LEPAS")
	require.Nil(t, aerr, "%+v", aerr)

	tx, err := srv[0].db.SQL().BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	ok, err := srv[0].db.HostingCoupons().ReleaseOnTx(ctx, tx, o.ID, time.Now())
	require.NoError(t, err)
	require.True(t, ok)
	done := make(chan error, 1)
	go func() {
		_, err := srv[1].markTokenOrderPaid(ctx, o, store.PaymentCompleted, "webhook", "")
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("settlement did not wait for the release: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	require.NoError(t, tx.Commit())
	require.NoError(t, <-done)
	requireCounts(t, srv[0], id, 1, 0)
	_, aerr = gatewayCouponBuy(srv[1], user, "rel-2", "tp-20m", "LEPAS")
	require.NotNil(t, aerr)
	require.Equal(t, "coupon_already_used", aerr.Code)
}
