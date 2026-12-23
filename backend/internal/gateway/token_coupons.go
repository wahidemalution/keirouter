package gateway

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mydisha/keirouter/backend/internal/hosting"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// tokenCouponTriesPerMinute caps coupon lookups per portal user, previews
// and checkouts together. A preview runs again on every package change, so it
// is higher than the hosting limit.
const tokenCouponTriesPerMinute = 30

// maxCouponCodeLen is longer than any valid code; longer input matches
// nothing and is refused before any query.
const maxCouponCodeLen = 64

var errTokenCouponRate = newAPIErr(http.StatusTooManyRequests, "rate_limited", "too many coupon attempts; wait a minute")

// errTokenCoupon is the refusal for a rejection code of package hosting.
func errTokenCoupon(code string) *apiErr {
	return newAPIErr(http.StatusConflict, code, hosting.CouponMessage(code))
}

func (s *Server) allowTokenCoupon(sub string) bool {
	s.tokenCouponTriesOnce.Do(func() { s.tokenCouponTries = newIPLimiter(tokenCouponTriesPerMinute, time.Minute) })
	return s.tokenCouponTries.Allow(sub)
}

// tokenPriceIDR is what user pays for pkg: the user's own discount first,
// then the coupon (nil for none) on what is left. A coupon never brings the
// price below the payment gateway minimum, so no package becomes free.
// couponIDR is what the coupon took off.
func (s *Server) tokenPriceIDR(pkg store.TokenPackage, user store.PortalUser, coupon *store.HostingCoupon) (pay, couponIDR int64, err error) {
	pay, err = discountedIDR(pkg.PriceIDR, user.TokenDiscountPct)
	if err != nil || coupon == nil {
		return pay, 0, err
	}
	q := hosting.QuoteCoupon(pay, *coupon, max(s.cfg.Payment.MinTopupIDR, 1))
	return q.FinalIDR, q.DiscountIDR, nil
}

// tokenCouponFor finds a token coupon by its normalized code and checks that
// user may use it on pkg now. held reports that the user's own unpaid
// checkout already holds a use of it: that checkout may be opened again, but
// a new one must be refused with hosting.CouponPending. Lapsed holds are
// released first so they do not block anyone.
func (s *Server) tokenCouponFor(ctx context.Context, user store.PortalUser, pkg store.TokenPackage, code string, now time.Time) (c store.HostingCoupon, held bool, aerr *apiErr) {
	if len(code) > maxCouponCodeLen || !cleanClientText(code) {
		return c, false, errTokenCoupon(hosting.CouponNotFound)
	}
	repo := s.db.HostingCoupons()
	c, err := repo.GetByCode(ctx, store.ProductToken, code)
	if errors.Is(err, store.ErrNotFound) {
		return c, false, errTokenCoupon(hosting.CouponNotFound)
	}
	if err != nil {
		return c, false, s.internalAPIErr(err)
	}
	if n, err := repo.ReleaseExpired(ctx, c.ID, now); err != nil {
		return c, false, s.internalAPIErr(err)
	} else if n > 0 {
		if c, err = repo.Get(ctx, c.ID); err != nil {
			return c, false, s.internalAPIErr(err)
		}
	}
	live, err := repo.LiveRedemption(ctx, c.ID, user.GoogleSub)
	if err != nil {
		return c, false, s.internalAPIErr(err)
	}
	if live == store.RedemptionUsed {
		return c, false, errTokenCoupon(hosting.CouponAlreadyUsed)
	}
	held = live == store.RedemptionReserved
	quota := c
	if held {
		// The user's own hold must not read as "used up" to them.
		quota.HeldCount--
	}
	if reject := hosting.CouponUsable(quota, now); reject != "" {
		return c, false, errTokenCoupon(reject)
	}
	if len(c.PackageIDs) > 0 && !slices.Contains(c.PackageIDs, pkg.ID) {
		return c, false, errTokenCoupon(hosting.CouponWrongPackage)
	}
	_, off, err := s.tokenPriceIDR(pkg, user, &c)
	if err != nil {
		return c, false, s.internalAPIErr(err)
	}
	if off == 0 {
		return c, false, errTokenCoupon(hosting.CouponNoDiscount)
	}
	return c, held, nil
}

// createTokenOrder stores a gateway token order and, for a coupon order,
// holds one use of the coupon until the payment link expires, in one
// transaction.
func (s *Server) createTokenOrder(ctx context.Context, o store.PaymentOrder, now time.Time) error {
	if o.CouponID == "" {
		return s.db.PaymentOrders().Create(ctx, o)
	}
	expires, err := time.Parse(time.RFC3339, o.ExpiresAt)
	if err != nil {
		return err
	}
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.db.PaymentOrders().CreateOnTx(ctx, tx, o); err != nil {
		return err
	}
	if err := s.db.HostingCoupons().ReserveOnTx(ctx, tx, o.CouponID, o.GoogleSub, o.ID, couponHoldUntil(expires), now); err != nil {
		return err
	}
	return tx.Commit()
}

// takeTokenCouponOnTx uses up one use of the coupon of a balance order,
// which is paid as it is created. A coupon that ran out since it was priced
// comes back as an *apiErr.
func (s *Server) takeTokenCouponOnTx(ctx context.Context, tx *sql.Tx, o store.PaymentOrder, now time.Time) error {
	repo := s.db.HostingCoupons()
	if err := repo.ReserveOnTx(ctx, tx, o.CouponID, o.GoogleSub, o.ID, now, now); err != nil {
		if reject := couponReserveRejection(err); reject != "" {
			return errTokenCoupon(reject)
		}
		return err
	}
	_, err := repo.ConsumeOnTx(ctx, tx, o.ID, now)
	return err
}

// handlePortalCheckTokenCoupon answers with the quote of a package after a
// coupon, or refuses with a coupon_* code. It never takes a use; checkout
// does.
func (s *Server) handlePortalCheckTokenCoupon(w http.ResponseWriter, r *http.Request) {
	u, ok := s.portalSessionUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Code      string `json:"code"`
		PackageID string `json:"package_id"`
	}
	if !decodeMgmtJSON(w, r, &body) {
		return
	}
	code := hosting.NormalizeCouponCode(body.Code)
	if code == "" {
		writeAPIErr(w, errTokenCoupon(hosting.CouponNotFound))
		return
	}
	if !s.allowTokenCoupon(u.GoogleSub) {
		w.Header().Set("Retry-After", "60")
		writeAPIErr(w, errTokenCouponRate)
		return
	}
	q, aerr := s.quoteTokenOrder(r.Context(), u.GoogleSub, body.PackageID, code)
	if aerr != nil {
		writeAPIErr(w, aerr)
		return
	}
	writeJSON(w, http.StatusOK, q.json())
}

// ── Admin ───────────────────────────────────────────────────────────────────

func (s *Server) mountTokenCoupons(r chi.Router) {
	r.Get("/token-packages/coupons", s.adminListTokenCoupons)
	r.Post("/token-packages/coupons", s.adminCreateTokenCoupon)
	r.Put("/token-packages/coupons/{id}", s.adminUpdateTokenCoupon)
	r.Delete("/token-packages/coupons/{id}", s.adminDeleteTokenCoupon)
}

func (s *Server) adminListTokenCoupons(w http.ResponseWriter, r *http.Request) {
	s.adminListCoupons(w, r, store.ProductToken)
}

func (s *Server) adminCreateTokenCoupon(w http.ResponseWriter, r *http.Request) {
	s.adminCreateCoupon(w, r, store.ProductToken)
}

func (s *Server) adminUpdateTokenCoupon(w http.ResponseWriter, r *http.Request) {
	s.adminUpdateCoupon(w, r, store.ProductToken)
}

func (s *Server) adminDeleteTokenCoupon(w http.ResponseWriter, r *http.Request) {
	s.adminDeleteCoupon(w, r, store.ProductToken)
}

// checkCouponPackages returns why the coupon's package list is invalid, or
// "". Packages in had, the list before an edit, are accepted even if they
// were deleted since: they match nothing, and dropping the last one would
// widen the coupon to every package.
func (s *Server) checkCouponPackages(ctx context.Context, c store.HostingCoupon, had []string) (string, error) {
	if len(c.PackageIDs) == 0 {
		return "", nil
	}
	names, err := s.tokenPackageNames(ctx)
	if err != nil {
		return "", err
	}
	for _, id := range c.PackageIDs {
		if _, ok := names[id]; !ok && !slices.Contains(had, id) {
			return "unknown package: " + strings.ToValidUTF8(id, ""), nil
		}
	}
	return "", nil
}
