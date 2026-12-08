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

const (
	famClaude   = "fam-claude"
	famDeepseek = "fam-deepseek"
)

// familyTokenServer is a token test server with Claude and DeepSeek families
// and one 10M tokens package and one days package in each.
func familyTokenServer(t *testing.T) (*Server, string) {
	t.Helper()
	s, paygKey := newTokenTestServer(t)
	for _, f := range []string{famClaude, famDeepseek} {
		seedTokenFamily(t, s, f)
		for _, p := range []store.TokenPackage{
			{ID: "pkg-10m-" + f, Name: "10M " + f, Kind: store.TokenPackageTokens, Tokens: 10_000_000, Days: 15, PriceIDR: 50000},
			{ID: "pkg-days-" + f, Name: "days " + f, Kind: store.TokenPackageDays, Days: 15, PriceIDR: 20000},
		} {
			p.TenantID, p.FamilyID, p.Enabled = store.DefaultTenantID, f, true
			p.CreatedAt, p.UpdatedAt = time.Now(), time.Now()
			require.NoError(t, s.db.TokenPackages().Create(t.Context(), p))
		}
	}
	return s, paygKey
}

// familyOrder creates a pending order with the checkout snapshot of pkgID.
func familyOrder(t *testing.T, s *Server, paygKey, id, pkgID string) store.PaymentOrder {
	t.Helper()
	pkg, err := s.db.TokenPackages().Get(t.Context(), pkgID)
	require.NoError(t, err)
	o := store.PaymentOrder{
		ID: id, TenantID: store.DefaultTenantID, KeyID: paygKey, GoogleSub: tokenTestSub,
		AmountIDR: pkg.PriceIDR, Status: store.PaymentPending, Provider: "sumopod", ProviderPaymentID: "pay-" + id,
		PaymentLinkURL: "https://pay/" + id, CreatedAt: time.Now(), UpdatedAt: time.Now(),
		Product: store.ProductToken, TokenPackageID: pkg.ID, TokenKind: string(pkg.Kind),
		TokenAmount: pkg.Tokens, TokenDays: pkg.Days, TokenFamilyID: pkg.FamilyID,
	}
	require.NoError(t, s.db.PaymentOrders().Create(t.Context(), o))
	return o
}

func payFamilyOrder(t *testing.T, s *Server, paygKey, id, pkgID string) bool {
	t.Helper()
	applied, err := s.markTokenOrderPaid(t.Context(), familyOrder(t, s, paygKey, id, pkgID), store.PaymentCompleted, "webhook", "")
	require.NoError(t, err)
	return applied
}

func TestFulfilLandsOnlyInItsFamily(t *testing.T) {
	s, paygKey := familyTokenServer(t)
	require.True(t, payFamilyOrder(t, s, paygKey, "o-ds", "pkg-10m-"+famDeepseek))
	require.True(t, payFamilyOrder(t, s, paygKey, "o-cl", "pkg-10m-"+famClaude))
	dsBefore, dsBudBefore := familyBalance(t, s, famDeepseek)
	_, clBudBefore := familyBalance(t, s, famClaude)

	require.True(t, payFamilyOrder(t, s, paygKey, "o-cl2", "pkg-10m-"+famClaude))

	_, clBud := familyBalance(t, s, famClaude)
	require.EqualValues(t, clBudBefore.LimitTokens+10_000_000, clBud.LimitTokens)
	require.EqualValues(t, 20_000_000, clBud.LimitTokens)
	ds, dsBud := familyBalance(t, s, famDeepseek)
	require.Equal(t, dsBudBefore, dsBud, "DeepSeek budget untouched")
	require.True(t, dsBefore.ExpiresAt.Equal(ds.ExpiresAt), "DeepSeek expiry untouched")
	require.EqualValues(t, 10_000_000, dsBud.LimitTokens)

	sub, err := tokenKeyBySub(t.Context(), s.db, tokenTestSub)
	require.NoError(t, err)
	own, err := s.budgets.ListByScope(t.Context(), store.ScopeAPIKey, sub.KeyID)
	require.NoError(t, err)
	require.Empty(t, own, "the token key carries no api_key budget")
}

func TestDaysOrderForInactiveFamilyGoesManual(t *testing.T) {
	s, paygKey := familyTokenServer(t)
	require.True(t, payFamilyOrder(t, s, paygKey, "o-ds", "pkg-10m-"+famDeepseek))
	require.True(t, payFamilyOrder(t, s, paygKey, "o-cl", "pkg-10m-"+famClaude))
	ds, _ := familyBalance(t, s, famDeepseek)
	tx, err := s.db.SQL().BeginTx(t.Context(), nil)
	require.NoError(t, err)
	require.NoError(t, s.db.TokenFamilyBalances().SetExpiresOnTx(t.Context(), tx, ds.ID, time.Now().Add(-time.Hour)))
	require.NoError(t, tx.Commit())
	clBefore, clBudBefore := familyBalance(t, s, famClaude)

	require.False(t, payFamilyOrder(t, s, paygKey, "o-days", "pkg-days-"+famDeepseek))

	o, err := s.db.PaymentOrders().Get(t.Context(), "o-days")
	require.NoError(t, err)
	require.Equal(t, store.PaymentManual, o.Status)
	require.True(t, strings.HasPrefix(o.Reason, "refund_required"), o.Reason)
	cl, clBud := familyBalance(t, s, famClaude)
	require.Equal(t, clBudBefore, clBud)
	require.True(t, clBefore.ExpiresAt.Equal(cl.ExpiresAt))
}

func TestOrderUsesSnapshotFamily(t *testing.T) {
	s, paygKey := familyTokenServer(t)
	o := familyOrder(t, s, paygKey, "o-snap", "pkg-10m-"+famClaude)

	pkg, err := s.db.TokenPackages().Get(t.Context(), "pkg-10m-"+famClaude)
	require.NoError(t, err)
	pkg.FamilyID = famDeepseek
	require.NoError(t, s.db.TokenPackages().Update(t.Context(), pkg))

	applied, err := s.markTokenOrderPaid(t.Context(), o, store.PaymentCompleted, "webhook", "")
	require.NoError(t, err)
	require.True(t, applied)
	_, bud := familyBalance(t, s, famClaude)
	require.EqualValues(t, 10_000_000, bud.LimitTokens)
	bals, err := s.db.TokenFamilyBalances().ListBySub(t.Context(), tokenTestSub)
	require.NoError(t, err)
	require.Len(t, bals, 1, "nothing landed in DeepSeek")
}

func TestLegacyOrderWithoutFamilySettlesIntoDefault(t *testing.T) {
	s, paygKey := familyTokenServer(t)
	require.True(t, payTokenOrder(t, s, paygKey, "legacy", "tp-100m"))
	_, bud := familyBalance(t, s, tokenTestFamily)
	require.EqualValues(t, 100_000_000, bud.LimitTokens)

	t.Run("no default family", func(t *testing.T) {
		require.NoError(t, tokenpkg.Save(t.Context(), s.db.Settings(), tokenpkg.Settings{Enabled: true, PlanID: tokenpkg.DefaultPlanID}))
		require.False(t, payTokenOrder(t, s, paygKey, "legacy-2", "tp-100m"))
		o, err := s.db.PaymentOrders().Get(t.Context(), "legacy-2")
		require.NoError(t, err)
		require.Equal(t, store.PaymentManual, o.Status)
		require.True(t, strings.HasPrefix(o.Reason, "refund_required"), o.Reason)
	})
	t.Run("default family is gone", func(t *testing.T) {
		require.NoError(t, tokenpkg.Save(t.Context(), s.db.Settings(), tokenpkg.Settings{
			Enabled: true, PlanID: tokenpkg.DefaultPlanID, DefaultFamilyID: "fam-missing",
		}))
		require.False(t, payTokenOrder(t, s, paygKey, "legacy-3", "tp-100m"))
		o, err := s.db.PaymentOrders().Get(t.Context(), "legacy-3")
		require.NoError(t, err)
		require.Equal(t, store.PaymentManual, o.Status)
		require.True(t, strings.HasPrefix(o.Reason, "refund_required"), o.Reason)
	})
	_, after := familyBalance(t, s, tokenTestFamily)
	require.EqualValues(t, 100_000_000, after.LimitTokens, "refunded orders grant nothing")
}

func TestSubscriptionExpiryIsLatestBalance(t *testing.T) {
	s, paygKey := familyTokenServer(t)
	require.True(t, payFamilyOrder(t, s, paygKey, "o-cl", "pkg-10m-"+famClaude))
	require.True(t, payFamilyOrder(t, s, paygKey, "o-days", "pkg-days-"+famClaude))
	cl, _ := familyBalance(t, s, famClaude)

	require.True(t, payFamilyOrder(t, s, paygKey, "o-ds", "pkg-10m-"+famDeepseek))
	ds, _ := familyBalance(t, s, famDeepseek)
	sub, err := tokenKeyBySub(t.Context(), s.db, tokenTestSub)
	require.NoError(t, err)
	require.True(t, cl.ExpiresAt.After(ds.ExpiresAt))
	require.True(t, sub.ExpiresAt.Equal(cl.ExpiresAt), "key expiry is the latest balance")
}

// assertTwoFamiliesPaid pays a Claude and a DeepSeek order, together when
// concurrent is set. In-memory SQLite shares one cache whose table locks fail
// concurrent writers, so only Postgres runs them truly in parallel.
func assertTwoFamiliesPaid(t *testing.T, s *Server, paygKey string, concurrent bool) {
	t.Helper()
	orders := []store.PaymentOrder{
		familyOrder(t, s, paygKey, "o-"+uuid.NewString(), "pkg-10m-"+famClaude),
		familyOrder(t, s, paygKey, "o-"+uuid.NewString(), "pkg-10m-"+famDeepseek),
	}
	var wg sync.WaitGroup
	errs := make([]error, len(orders))
	applied := make([]bool, len(orders))
	for i := range orders {
		pay := func() {
			applied[i], errs[i] = s.markTokenOrderPaid(t.Context(), orders[i], store.PaymentCompleted, "webhook", "")
		}
		if !concurrent {
			pay()
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			pay()
		}()
	}
	wg.Wait()
	for i := range orders {
		require.NoError(t, errs[i])
		require.True(t, applied[i])
	}
	cl, clBud := familyBalance(t, s, famClaude)
	ds, dsBud := familyBalance(t, s, famDeepseek)
	require.EqualValues(t, 10_000_000, clBud.LimitTokens)
	require.EqualValues(t, 10_000_000, dsBud.LimitTokens)
	sub, err := tokenKeyBySub(t.Context(), s.db, tokenTestSub)
	require.NoError(t, err)
	latest := cl.ExpiresAt
	if ds.ExpiresAt.After(latest) {
		latest = ds.ExpiresAt
	}
	require.True(t, sub.ExpiresAt.Equal(latest), "expires_at is the max of both balances")
}

func TestConcurrentOrdersTwoFamilies(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		s, paygKey := familyTokenServer(t)
		assertTwoFamiliesPaid(t, s, paygKey, false)
	})
	t.Run("postgres", func(t *testing.T) {
		s := newPaymentPostgresServer(t)
		ctx := t.Context()
		suffix := uuid.NewString()[:8]
		sub := "sub-fam-" + suffix
		payg, err := s.identity.Create(ctx, store.DefaultTenantID, "", "portal:"+suffix)
		require.NoError(t, err)
		now := time.Now()
		require.NoError(t, s.db.PortalUsers().Upsert(ctx, store.PortalUser{
			GoogleSub: sub, Email: suffix + "@example.com", KeyID: payg.Record.ID, CreatedAt: now, UpdatedAt: now,
		}))
		fams := []string{"fam-cl-" + suffix, "fam-ds-" + suffix}
		var orders []store.PaymentOrder
		for i, f := range fams {
			require.NoError(t, s.db.TokenFamilies().Create(ctx, store.TokenFamily{
				ID: f, TenantID: store.DefaultTenantID, Name: f, Enabled: true, CreatedAt: now, UpdatedAt: now,
			}))
			o := store.PaymentOrder{
				ID: "o-" + suffix + "-" + f, TenantID: store.DefaultTenantID, KeyID: payg.Record.ID, GoogleSub: sub,
				AmountIDR: 50000, Status: store.PaymentPending, Provider: "sumopod", ProviderPaymentID: "pay-" + suffix + f,
				CreatedAt: now, UpdatedAt: now, Product: store.ProductToken, TokenPackageID: "pkg-" + f,
				TokenKind: string(store.TokenPackageTokens), TokenAmount: int64(10_000_000 * (i + 1)), TokenDays: 15,
				TokenFamilyID: f,
			}
			require.NoError(t, s.db.PaymentOrders().Create(ctx, o))
			orders = append(orders, o)
		}
		var wg sync.WaitGroup
		errs := make([]error, len(orders))
		for i := range orders {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, errs[i] = s.markTokenOrderPaid(ctx, orders[i], store.PaymentCompleted, "webhook", "")
			}()
		}
		wg.Wait()
		for _, e := range errs {
			require.NoError(t, e)
		}
		bals, err := s.db.TokenFamilyBalances().ListBySub(ctx, sub)
		require.NoError(t, err)
		require.Len(t, bals, 2)
		latest := time.Time{}
		for _, b := range bals {
			bud, err := s.budgets.Get(ctx, b.BudgetID)
			require.NoError(t, err)
			want := int64(10_000_000)
			if b.FamilyID == fams[1] {
				want = 20_000_000
			}
			require.Equal(t, want, bud.LimitTokens)
			if b.ExpiresAt.After(latest) {
				latest = b.ExpiresAt
			}
		}
		ts, err := tokenKeyBySub(ctx, s.db, sub)
		require.NoError(t, err)
		require.WithinDuration(t, latest, ts.ExpiresAt, time.Millisecond)
	})
}

func TestCheckoutDisabledFamily(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	ctx := t.Context()
	seedTokenFamily(t, s, famClaude)
	pkg, err := s.db.TokenPackages().Get(ctx, "tp-100m")
	require.NoError(t, err)
	pkg.FamilyID = famClaude
	require.NoError(t, s.db.TokenPackages().Update(ctx, pkg))
	fam, err := s.db.TokenFamilies().Get(ctx, famClaude)
	require.NoError(t, err)
	fam.Enabled = false
	require.NoError(t, s.db.TokenFamilies().Update(ctx, fam))

	n := 0
	post := func() *httptest.ResponseRecorder {
		n++
		body := `{"package_id":"tp-100m","terms_version":"` + tokenpkg.TermsVersion + `","idempotency_key":"dis-` + strconv.Itoa(n) + `"}`
		w := httptest.NewRecorder()
		s.handlePortalCreateTokenOrder(w, portalReq(http.MethodPost, "/portal/api/token/orders", body, tok))
		return w
	}
	errCode := func(w *httptest.ResponseRecorder) string {
		var out struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		return out.Error.Code
	}

	w := post()
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	require.Equal(t, "family_not_on_sale", errCode(w))

	// A holder of an active balance keeps buying the disabled family.
	now := time.Now()
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, s.db.TokenFamilyBalances().CreateOnTx(ctx, tx, store.TokenFamilyBalance{
		ID: "bal-held", GoogleSub: "gsub", FamilyID: famClaude, BudgetID: "bud-held",
		ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, tx.Commit())
	w = post()
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "payment_link_url")
}

func TestCheckoutPackageWithoutFamily(t *testing.T) {
	s, tok, _ := tokenPortalServer(t)
	_, err := s.db.SQL().ExecContext(t.Context(), `UPDATE token_packages SET family_id = NULL WHERE id = 'tp-100m'`)
	require.NoError(t, err)
	w := httptest.NewRecorder()
	s.handlePortalCreateTokenOrder(w, portalReq(http.MethodPost, "/portal/api/token/orders",
		`{"package_id":"tp-100m","terms_version":"`+tokenpkg.TermsVersion+`","idempotency_key":"nofam"}`, tok))
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "family_not_on_sale")
}

func TestOpenTokenOrderRequiresSameFamily(t *testing.T) {
	s, _ := familyTokenServer(t)
	pkg, err := s.db.TokenPackages().Get(t.Context(), "pkg-10m-"+famClaude)
	require.NoError(t, err)
	o := store.PaymentOrder{
		ID: "o-open", PaymentLinkURL: "https://pay/open", Product: store.ProductToken, TokenPackageID: pkg.ID, Status: store.PaymentPending,
		AmountIDR: pkg.PriceIDR, BaseAmountIDR: pkg.PriceIDR, TokenKind: string(pkg.Kind), TokenAmount: pkg.Tokens, TokenDays: pkg.Days,
		TokenFamilyID: famClaude, TokenNewKey: true, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
	}
	_, found := s.openTokenOrder([]store.PaymentOrder{o}, tokenCheckout{pkg: pkg, payIDR: pkg.PriceIDR}, time.Now())
	require.True(t, found)
	pkg.FamilyID = famDeepseek
	_, found = s.openTokenOrder([]store.PaymentOrder{o}, tokenCheckout{pkg: pkg, payIDR: pkg.PriceIDR}, time.Now())
	require.False(t, found, "an order of another family is not reused")
}
