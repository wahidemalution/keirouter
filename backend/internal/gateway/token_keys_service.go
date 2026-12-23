package gateway

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

// The token key and order services below are shared by the management API
// (a management key acting for its owner) and the portal (a session acting
// for its user). Each takes the owner's google sub and answers a key that is
// not the owner's with 404 key_not_found.

// Page sizes of the token key and order lists.
const (
	tokenListDefaultLimit = 50
	tokenListMaxLimit     = 100
)

var (
	errPackageNotFound = newAPIErr(http.StatusNotFound, "package_not_found", "package not found")
	errKeyNotFound     = newAPIErr(http.StatusNotFound, "key_not_found", "token key not found")
	errDisabledByAdmin = newAPIErr(http.StatusForbidden, "disabled_by_admin", "an admin disabled this key; only an admin can enable it")
	errInvalidKeyName  = newAPIErr(http.StatusBadRequest, "invalid_name", "a key name has 1 to 80 characters, without control characters")
)

// tokenFamilyJSON is one family balance in a token key view.
type tokenFamilyJSON struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	TokensLeft  int64    `json:"tokens_left"`
	TokensTotal int64    `json:"tokens_total"`
	ExpiresAt   string   `json:"expires_at"`
	Active      bool     `json:"active"`
	Models      []string `json:"models"`
}

// tokenKeyView is a token key as the management API and the portal show
// it. It never carries the plaintext. ExpiresAt is the latest expiry over
// the families, empty without a balance; Active means at least one family
// balance is running.
type tokenKeyView struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Display          string            `json:"display"`
	Disabled         bool              `json:"disabled"`
	AdminDisabled    bool              `json:"admin_disabled"`
	CreatedAt        string            `json:"created_at"`
	ExpiresAt        string            `json:"expires_at"`
	Active           bool              `json:"active"`
	Families         []tokenFamilyJSON `json:"families"`
	RPMLimit         *int64            `json:"rpm_limit"`
	ConcurrencyLimit *int64            `json:"concurrency_limit"`
}

// tokenKeyPage is one page of a user's token keys.
type tokenKeyPage struct {
	Keys       []tokenKeyView `json:"keys"`
	NextCursor string         `json:"next_cursor"`
}

// tokenOrderView is a token package order as the management API and the
// portal show it. BalanceUSD is what a balance-paid order took, 0 for a
// gateway order.
type tokenOrderView struct {
	ID          string  `json:"id"`
	PackageID   string  `json:"package_id"`
	PackageName string  `json:"package_name"`
	Source      string  `json:"source"`
	PayMethod   string  `json:"pay_method"`
	NormalIDR   int64   `json:"normal_idr"`
	DiscountPct int     `json:"discount_pct"`
	AmountIDR   int64   `json:"amount_idr"`
	BalanceUSD  float64 `json:"balance_usd"`
	// CouponIDR is what CouponCode took off after the user discount.
	CouponCode string  `json:"coupon_code,omitempty"`
	CouponIDR  int64   `json:"coupon_idr,omitempty"`
	Status     string  `json:"status"`
	TokenKeyID string  `json:"token_key_id"`
	CreatedAt  string  `json:"created_at"`
	PaidAt     *string `json:"paid_at"`
}

// tokenOrderPage is one page of a user's token orders.
type tokenOrderPage struct {
	Orders     []tokenOrderView `json:"orders"`
	NextCursor string           `json:"next_cursor"`
}

// tokenQuoteJSON is a quote on the wire.
type tokenQuoteJSON struct {
	PackageID          string `json:"package_id"`
	NormalIDR          int64  `json:"normal_idr"`
	PayIDR             int64  `json:"pay_idr"`
	DiscountPct        int    `json:"discount_pct"`
	PayMicros          int64  `json:"pay_micros"`
	RateMicros         int64  `json:"rate_micros"`
	BalanceMicros      int64  `json:"balance_micros"`
	BalanceAfterMicros int64  `json:"balance_after_micros"`
	GatewayAllowed     bool   `json:"gateway_allowed"`
	CouponCode         string `json:"coupon_code,omitempty"`
	CouponIDR          int64  `json:"coupon_idr,omitempty"`
}

func (q tokenQuote) json() tokenQuoteJSON {
	return tokenQuoteJSON{
		PackageID: q.PackageID, NormalIDR: q.NormalIDR, PayIDR: q.PayIDR, DiscountPct: q.DiscountPct,
		PayMicros: q.PayMicros, RateMicros: q.RateMicros, BalanceMicros: q.BalanceMicros,
		BalanceAfterMicros: q.BalanceAfterMicros, GatewayAllowed: q.GatewayAllowed,
		CouponCode: q.CouponCode, CouponIDR: q.CouponIDR,
	}
}

// maxClientIDLen caps a key or package id taken from a request; longer ids
// match nothing and are refused before any lookup or audit.
const maxClientIDLen = 64

// cleanClientText reports whether s, taken from a request, is valid UTF-8
// without control characters. Postgres refuses other bytes in a text
// parameter with an error, so they are turned away before any query.
func cleanClientText(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

// validClientID reports whether id can name a key or package: not empty,
// at most maxClientIDLen bytes and clean text.
func validClientID(id string) bool {
	return id != "" && len(id) <= maxClientIDLen && cleanClientText(id)
}

// listCursor is a list position on the wire: the stored created_at and the
// id of the last item of the previous page.
type listCursor struct {
	At string `json:"t"`
	ID string `json:"id"`
}

func encodeListCursor(c *store.PageCursor) string {
	if c == nil {
		return ""
	}
	raw, _ := json.Marshal(listCursor{At: c.CreatedAt, ID: c.ID})
	return base64.RawURLEncoding.EncodeToString(raw)
}

var errInvalidCursor = newAPIErr(http.StatusBadRequest, "invalid_cursor", "the cursor is not one this list returned")

// decodeListCursor reads a cursor; "" is the first page. The cursor only
// narrows a query that is always scoped to the caller, so a cursor from
// another user's list just pages through the caller's own rows.
func decodeListCursor(s string) (store.PageCursor, *apiErr) {
	if s == "" {
		return store.PageCursor{}, nil
	}
	if len(s) > 512 {
		return store.PageCursor{}, errInvalidCursor
	}
	var c listCursor
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || json.Unmarshal(raw, &c) != nil || !validClientID(c.ID) {
		return store.PageCursor{}, errInvalidCursor
	}
	if _, err := time.Parse(time.RFC3339, c.At); err != nil {
		return store.PageCursor{}, errInvalidCursor
	}
	return store.PageCursor{CreatedAt: c.At, ID: c.ID}, nil
}

// clampListLimit applies the default and the cap to a requested page size.
func clampListLimit(limit int) int {
	if limit <= 0 {
		return tokenListDefaultLimit
	}
	return min(limit, tokenListMaxLimit)
}

// listTokenKeys returns a page of sub's token keys, newest first. q, when
// set, keeps keys whose name or masked display contains it (any case) or
// whose id is exactly q.
func (s *Server) listTokenKeys(ctx context.Context, sub, q, cursor string, limit int) (tokenKeyPage, *apiErr) {
	after, aerr := decodeListCursor(cursor)
	if aerr != nil {
		return tokenKeyPage{}, aerr
	}
	q = strings.TrimSpace(q)
	if utf8.RuneCountInString(q) > maxTokenKeyNameLen || !cleanClientText(q) {
		return tokenKeyPage{Keys: []tokenKeyView{}}, nil
	}
	page, next, err := s.db.TokenKeys().PageBySub(ctx, sub, q, after, clampListLimit(limit))
	if err != nil {
		return tokenKeyPage{}, s.internalAPIErr(err)
	}
	out := tokenKeyPage{Keys: make([]tokenKeyView, 0, len(page)), NextCursor: encodeListCursor(next)}
	now := time.Now()
	for _, k := range page {
		v, err := s.tokenKeyViewOf(ctx, k.TokenKey, k.Display, k.Disabled, now)
		if err != nil {
			return tokenKeyPage{}, s.internalAPIErr(err)
		}
		out.Keys = append(out.Keys, v)
	}
	return out, nil
}

// ownedTokenKey returns sub's token key keyID with its api key, or 404
// key_not_found when keyID is not a token key of sub.
// It is the one place the ownership rule lives; ownTokenKey builds on it.
func (s *Server) ownedTokenKey(ctx context.Context, sub, keyID string) (store.TokenKey, store.APIKey, *apiErr) {
	if !validClientID(keyID) {
		return store.TokenKey{}, store.APIKey{}, errKeyNotFound
	}
	tk, err := s.db.TokenKeys().Get(ctx, keyID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && tk.GoogleSub != sub) {
		return store.TokenKey{}, store.APIKey{}, errKeyNotFound
	}
	if err != nil {
		return store.TokenKey{}, store.APIKey{}, s.internalAPIErr(err)
	}
	key, err := s.identity.Get(ctx, keyID)
	if errors.Is(err, store.ErrNotFound) {
		return store.TokenKey{}, store.APIKey{}, errKeyNotFound
	}
	if err != nil {
		return store.TokenKey{}, store.APIKey{}, s.internalAPIErr(err)
	}
	return tk, key, nil
}

// tokenKeyDetail returns sub's token key keyID.
func (s *Server) tokenKeyDetail(ctx context.Context, sub, keyID string) (tokenKeyView, *apiErr) {
	tk, key, aerr := s.ownedTokenKey(ctx, sub, keyID)
	if aerr != nil {
		return tokenKeyView{}, aerr
	}
	v, err := s.tokenKeyViewOf(ctx, tk, key.Display, key.Disabled, time.Now())
	if err != nil {
		return tokenKeyView{}, s.internalAPIErr(err)
	}
	return v, nil
}

// tokenKeyViewOf builds the view of tk.
func (s *Server) tokenKeyViewOf(ctx context.Context, tk store.TokenKey, display string, disabled bool, now time.Time) (tokenKeyView, error) {
	fams, err := s.tokenFamilyViews(ctx, adminTenant, tk, now)
	if err != nil {
		return tokenKeyView{}, err
	}
	v := tokenKeyView{
		ID: tk.KeyID, Name: tk.Name, Display: display, Disabled: disabled, AdminDisabled: tk.AdminDisabled,
		CreatedAt: tk.CreatedAt.UTC().Format(time.RFC3339),
		Families:  make([]tokenFamilyJSON, 0, len(fams)),
		RPMLimit:  tk.RPMLimit, ConcurrencyLimit: tk.ConcurrencyLimit,
	}
	var latest time.Time
	for _, f := range fams {
		if exp, err := time.Parse(time.RFC3339, f.ExpiresAt); err == nil && exp.After(latest) {
			latest = exp
		}
		v.Active = v.Active || f.Active
		v.Families = append(v.Families, tokenFamilyJSON{
			ID: f.ID, Name: f.Name, TokensLeft: f.TokensRemaining, TokensTotal: f.limit,
			ExpiresAt: f.ExpiresAt, Active: f.Active, Models: f.Models,
		})
	}
	if !latest.IsZero() {
		v.ExpiresAt = latest.UTC().Format(time.RFC3339)
	}
	return v, nil
}

// renameTokenKey sets the name of sub's token key keyID: 1 to 80
// characters after trimming, else 400 invalid_name.
func (s *Server) renameTokenKey(ctx context.Context, sub, keyID, name string) (tokenKeyView, *apiErr) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxTokenKeyNameLen || !cleanClientText(name) {
		return tokenKeyView{}, errInvalidKeyName
	}
	if _, _, aerr := s.ownedTokenKey(ctx, sub, keyID); aerr != nil {
		return tokenKeyView{}, aerr
	}
	if err := s.db.TokenKeys().SetName(ctx, keyID, name); errors.Is(err, store.ErrNotFound) {
		return tokenKeyView{}, errKeyNotFound
	} else if err != nil {
		return tokenKeyView{}, s.internalAPIErr(err)
	}
	return s.tokenKeyDetail(ctx, sub, keyID)
}

// setTokenKeyDisabled disables or enables sub's token key keyID. A disabled
// key is refused on every route from the next request on this instance.
// A key an admin disabled cannot be enabled by its owner (403
// disabled_by_admin).
func (s *Server) setTokenKeyDisabled(ctx context.Context, sub, keyID string, disabled bool) (tokenKeyView, *apiErr) {
	tk, _, aerr := s.ownedTokenKey(ctx, sub, keyID)
	if aerr != nil {
		return tokenKeyView{}, aerr
	}
	if !disabled && tk.AdminDisabled {
		return tokenKeyView{}, errDisabledByAdmin
	}
	if !disabled && s.ownerEnableHook != nil {
		s.ownerEnableHook(keyID)
	}
	// The store re-checks admin_disabled in the write itself, so an admin
	// disable landing after the check above is never undone.
	err := s.db.TokenKeys().SetOwnerDisabled(ctx, keyID, disabled)
	switch {
	case errors.Is(err, store.ErrAdminDisabled):
		return tokenKeyView{}, errDisabledByAdmin
	case errors.Is(err, store.ErrNotFound):
		return tokenKeyView{}, errKeyNotFound
	case err != nil:
		return tokenKeyView{}, s.internalAPIErr(err)
	}
	s.identity.InvalidateAuthCacheForKey(keyID)
	s.invalidateTokenSub(keyID)
	return s.tokenKeyDetail(ctx, sub, keyID)
}

// rotateTokenKey replaces the key material of sub's token key keyID and
// returns the new plaintext once. The old key stops at once and the sealed
// copy is resealed, so a reveal opens the new key.
func (s *Server) rotateTokenKey(ctx context.Context, sub, keyID string) (string, *apiErr) {
	_, key, aerr := s.ownedTokenKey(ctx, sub, keyID)
	if aerr != nil {
		return "", aerr
	}
	issued, err := s.rotateKeyMaterial(ctx, key)
	if errors.Is(err, store.ErrNotFound) {
		return "", errKeyNotFound
	}
	if err != nil {
		return "", s.internalAPIErr(err)
	}
	s.invalidateTokenSub(keyID)
	return issued.Plaintext, nil
}

// deleteTokenKey deletes sub's token key keyID with its family balances and
// their budgets. The tokens left are forfeited. It runs under the lock
// purchases take, so a purchase cannot land on a key being deleted.
func (s *Server) deleteTokenKey(ctx context.Context, sub, keyID string) *apiErr {
	unlock := s.lockTokenOrders(sub)
	defer unlock()
	if _, _, aerr := s.ownedTokenKey(ctx, sub, keyID); aerr != nil {
		return aerr
	}
	if err := s.deleteTokenKeys(ctx, sub, []string{keyID}, false); err != nil {
		return s.internalAPIErr(err)
	}
	return nil
}

// quoteTokenOrder prices packageID for the portal user sub right now.
func (s *Server) quoteTokenOrder(ctx context.Context, sub, packageID, couponCode string) (tokenQuote, *apiErr) {
	settings, err := tokenpkg.Load(ctx, s.db.Settings())
	if err != nil {
		return tokenQuote{}, s.internalAPIErr(err)
	}
	if !tokenBalanceOnSale(settings) {
		return tokenQuote{}, newAPIErr(http.StatusServiceUnavailable, "not_on_sale", "token packages are not available")
	}
	user, err := s.db.PortalUsers().GetBySub(ctx, sub)
	if err != nil {
		return tokenQuote{}, s.internalAPIErr(err)
	}
	packageID = strings.TrimSpace(packageID)
	if !validClientID(packageID) {
		return tokenQuote{}, errPackageNotFound
	}
	pkg, err := s.db.TokenPackages().Get(ctx, packageID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !pkg.Enabled) {
		return tokenQuote{}, newAPIErr(http.StatusNotFound, "package_not_found", "package not found")
	}
	if err != nil {
		return tokenQuote{}, s.internalAPIErr(err)
	}
	var coupon *store.HostingCoupon
	if couponCode != "" {
		c, _, aerr := s.tokenCouponFor(ctx, user, pkg, couponCode, time.Now())
		if aerr != nil {
			return tokenQuote{}, aerr
		}
		coupon = &c
	}
	q, err := s.quoteTokenPackage(ctx, user, pkg, coupon)
	var aerr *apiErr
	if errors.As(err, &aerr) {
		return tokenQuote{}, aerr
	}
	if err != nil {
		return tokenQuote{}, s.internalAPIErr(err)
	}
	return q, nil
}

// listTokenOrders returns a page of sub's token package orders, newest
// first.
func (s *Server) listTokenOrders(ctx context.Context, sub, cursor string, limit int) (tokenOrderPage, *apiErr) {
	after, aerr := decodeListCursor(cursor)
	if aerr != nil {
		return tokenOrderPage{}, aerr
	}
	page, next, err := s.db.PaymentOrders().PageTokenOrdersBySub(ctx, sub, after, clampListLimit(limit))
	if err != nil {
		return tokenOrderPage{}, s.internalAPIErr(err)
	}
	names, err := s.tokenPackageNames(ctx)
	if err != nil {
		return tokenOrderPage{}, s.internalAPIErr(err)
	}
	out := tokenOrderPage{Orders: make([]tokenOrderView, 0, len(page)), NextCursor: encodeListCursor(next)}
	for _, o := range page {
		out.Orders = append(out.Orders, tokenOrderViewOf(o, names))
	}
	return out, nil
}

// tokenPackageNames maps package ids to their names.
func (s *Server) tokenPackageNames(ctx context.Context) (map[string]string, error) {
	pkgs, err := s.db.TokenPackages().List(ctx)
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(pkgs))
	for _, p := range pkgs {
		names[p.ID] = p.Name
	}
	return names, nil
}

// tokenOrderViewOf builds the view of o. An order made before discounts
// stored no normal price; its normal price is what it cost.
func tokenOrderViewOf(o store.PaymentOrder, packageNames map[string]string) tokenOrderView {
	normal := o.BaseAmountIDR
	if normal <= 0 {
		normal = o.AmountIDR
	}
	v := tokenOrderView{
		ID: o.ID, PackageID: o.TokenPackageID, PackageName: packageNames[o.TokenPackageID],
		Source: o.Source, PayMethod: o.PayMethod, NormalIDR: normal, DiscountPct: o.DiscountPct,
		AmountIDR: o.AmountIDR, Status: string(o.Status), TokenKeyID: o.TokenKeyID,
		CreatedAt: o.CreatedAt.UTC().Format(time.RFC3339),
	}
	if o.CouponCode != "" {
		v.CouponCode = o.CouponCode
		if before, err := discountedIDR(normal, o.DiscountPct); err == nil {
			v.CouponIDR = max(before-o.AmountIDR, 0)
		}
	}
	if v.Source == "" {
		v.Source = store.OrderSourcePortal
	}
	if v.PayMethod == "" {
		v.PayMethod = store.PayMethodGateway
	}
	if o.PayMethod == store.PayMethodBalance {
		v.BalanceUSD = float64(o.BalanceMicros) / 1e6
	}
	if o.PaidAt != "" {
		paid := o.PaidAt
		v.PaidAt = &paid
	}
	return v
}

// tokenBalanceJSON is a portal user's PAYG balance, in USD and in rupiah at
// today's rate (null when there is no rate).
type tokenBalanceJSON struct {
	BalanceMicros int64    `json:"balance_micros"`
	BalanceUSD    float64  `json:"balance_usd"`
	BalanceIDR    *int64   `json:"balance_idr"`
	RateIDR       *float64 `json:"rate_idr"`
	DiscountPct   int      `json:"discount_pct"`
	TokenKeys     int      `json:"token_keys"`
	TokenKeyLimit int      `json:"token_key_limit"`
}

// paygBalanceOf returns sub's PAYG balance, counting in-flight requests.
func (s *Server) paygBalanceOf(ctx context.Context, sub string) (tokenBalanceJSON, *apiErr) {
	user, err := s.db.PortalUsers().GetBySub(ctx, sub)
	if err != nil {
		return tokenBalanceJSON{}, s.internalAPIErr(err)
	}
	var balance int64
	if user.KeyID != "" && s.budgetEngine != nil {
		balance, err = s.budgetEngine.BalanceMicros(ctx, store.ScopeAPIKey, user.KeyID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return tokenBalanceJSON{}, s.internalAPIErr(err)
		}
	}
	keys, err := s.db.TokenKeys().ListBySub(ctx, sub)
	if err != nil {
		return tokenBalanceJSON{}, s.internalAPIErr(err)
	}
	out := tokenBalanceJSON{
		BalanceMicros: balance, BalanceUSD: float64(balance) / 1e6,
		DiscountPct: user.TokenDiscountPct, TokenKeys: len(keys), TokenKeyLimit: user.EffectiveTokenKeyLimit(),
	}
	if s.currencySvc != nil {
		if rate, _, ok := s.currencySvc.Current(ctx); ok && rate > 0 {
			idr := int64(float64(balance) / 1e6 * rate)
			out.BalanceIDR, out.RateIDR = &idr, &rate
		}
	}
	return out, nil
}

// setTokenKeyAdminDisabled is an admin's disable or enable of a token key.
// It also sets the api key's disabled flag, so the key stops (or works) from
// the next request; the owner cannot lift an admin disable.
func (s *Server) setTokenKeyAdminDisabled(ctx context.Context, keyID string, disabled bool) error {
	if err := s.db.TokenKeys().SetAdminDisabled(ctx, keyID, disabled); err != nil {
		return err
	}
	s.identity.InvalidateAuthCacheForKey(keyID)
	s.invalidateTokenSub(keyID)
	return nil
}

// setManagementKeyAdminDisabled is an admin's disable or enable of a
// management key; managementAuth refuses an admin-disabled key.
func (s *Server) setManagementKeyAdminDisabled(ctx context.Context, keyID string, disabled bool) error {
	if err := s.db.ManagementKeys().SetAdminDisabled(ctx, keyID, disabled); err != nil {
		return err
	}
	s.identity.InvalidateAuthCacheForKey(keyID)
	return nil
}
