package gateway

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/mydisha/keirouter/backend/internal/budget"
	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

// tokenFamilyOut is one family balance as the usage and portal APIs show it.
type tokenFamilyOut struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Active          bool     `json:"active"`
	ExpiresAt       string   `json:"expires_at"`
	TokensRemaining int64    `json:"tokens_remaining"`
	TokensUsed      int64    `json:"tokens_used"`
	PeriodTokens    int64    `json:"period_tokens"`
	Models          []string `json:"models"`
}

// tokenFamilyView is a family balance with the raw figures the compatibility
// budget entry sums.
type tokenFamilyView struct {
	tokenFamilyOut
	balanceID string
	limit     int64
	alertPct  int
	// chainNames are all of the family's chains, listed or not.
	chainNames []string
}

// displayRemaining is the tokens left of a balance. A balance migrated with
// nothing left holds a limit of 1, because a limit of 0 means unlimited, so
// that single token is never shown as spendable.
func displayRemaining(limit, used int64) int64 {
	if limit == 1 {
		return 0
	}
	return max(limit-used, 0)
}

// tokenFamilyViews lists the balances the token key tk holds, ordered by
// family sort then name. Used tokens are the balance's whole history.
func (s *Server) tokenFamilyViews(ctx context.Context, tenantID string, tk store.TokenKey, now time.Time) ([]tokenFamilyView, error) {
	bals, err := s.db.TokenFamilyBalances().ListByKey(ctx, tk.KeyID)
	if err != nil || len(bals) == 0 {
		return nil, err
	}
	byFamily := make(map[string]store.TokenFamilyBalance, len(bals))
	for _, b := range bals {
		byFamily[b.FamilyID] = b
	}
	families, err := s.db.TokenFamilies().List(ctx)
	if err != nil {
		return nil, err
	}
	chains, err := s.chains.ListByTenant(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	chainByID := make(map[string]store.Chain, len(chains))
	for _, c := range chains {
		chainByID[c.ID] = c
	}
	orders, err := s.tokenKeyOrders(ctx, tk)
	if err != nil {
		return nil, err
	}
	adjustments, err := s.db.TokenAdjustments().ListByKey(ctx, tk.KeyID)
	if err != nil {
		return nil, err
	}
	settings, err := tokenpkg.Load(ctx, s.db.Settings())
	if err != nil {
		return nil, err
	}

	var out []tokenFamilyView
	for _, f := range families {
		bal, ok := byFamily[f.ID]
		if !ok {
			continue
		}
		_, used, err := s.usage.SpendAndTokens(ctx, store.ScopeTokenFamily, bal.ID, budget.PeriodStart("total", now))
		if err != nil {
			return nil, err
		}
		v := tokenFamilyView{balanceID: bal.ID}
		bud, err := s.budgets.Get(ctx, bal.BudgetID)
		switch {
		case err == nil:
			v.limit, v.alertPct = bud.LimitTokens, bud.AlertPct
		case !errors.Is(err, store.ErrNotFound):
			return nil, err
		}
		v.ID, v.Name = f.ID, f.Name
		v.Active = now.Before(bal.ExpiresAt)
		v.ExpiresAt = bal.ExpiresAt.UTC().Format(time.RFC3339)
		v.TokensUsed = used
		v.TokensRemaining = displayRemaining(v.limit, used)
		if v.Active {
			v.PeriodTokens = familyPeriodTokens(orders, adjustments, f.ID, settings.DefaultFamilyID, bal.ExpiresAt, v.limit, used)
		}
		v.Models = []string{}
		for _, fc := range f.Chains {
			c, ok := chainByID[fc.ChainID]
			if !ok {
				continue
			}
			v.chainNames = append(v.chainNames, c.Name)
			if c.Listed() {
				v.Models = append(v.Models, c.Name)
			}
		}
		sort.Strings(v.Models)
		sort.Strings(v.chainNames)
		out = append(out, v)
	}
	return out, nil
}

// tokenKeyOrders returns the token orders of tk's owner that went to tk. An
// order that names no key was settled before orders recorded their key, when
// a user had only one token key: it counts for the user's oldest key only,
// so a later key never shows those purchases as its own.
func (s *Server) tokenKeyOrders(ctx context.Context, tk store.TokenKey) ([]store.PaymentOrder, error) {
	orders, err := s.db.PaymentOrders().ListTokenOrdersBySub(ctx, tk.GoogleSub)
	if err != nil {
		return nil, err
	}
	oldest := ""
	out := orders[:0]
	for _, o := range orders {
		if o.TokenKeyID == "" && oldest == "" {
			first, err := s.oldestTokenKey(ctx, tk.GoogleSub)
			if err != nil {
				return nil, err
			}
			oldest = first.KeyID
		}
		if o.TokenKeyID == tk.KeyID || (o.TokenKeyID == "" && oldest == tk.KeyID) {
			out = append(out, o)
		}
	}
	return out, nil
}

// familyPeriodTokens is what the balance's current period granted. It replays
// the family's granted orders through tokenpkg.PeriodTokens; when they do not
// add up to the stored expiry and limit (an admin adjustment, say) it falls
// back to the latest granted token order of the family, which is the
// top-up that opened or last grew the period.
func familyPeriodTokens(orders []store.PaymentOrder, records []store.KeyTokenAdjustment, familyID, defaultFamilyID string, expires time.Time, limit, used int64) int64 {
	var purchases []tokenpkg.Purchase
	var latest int64
	var latestAt time.Time
	for _, o := range orders {
		fam := o.TokenFamilyID
		if fam == "" {
			fam = defaultFamilyID
		}
		granted := o.Status == store.PaymentCompleted || o.Status == store.PaymentManual
		if fam != familyID || !granted || strings.HasPrefix(o.Reason, "refund_required") {
			continue
		}
		at, err := time.Parse(time.RFC3339, o.PaidAt)
		if err != nil {
			continue
		}
		kind := store.TokenPackageKind(o.TokenKind)
		purchases = append(purchases, tokenpkg.Purchase{At: at, Kind: kind, Tokens: o.TokenAmount, Days: o.TokenDays})
		if kind == store.TokenPackageTokens && at.After(latestAt) {
			latest, latestAt = o.TokenAmount, at
		}
	}
	var adjustments []tokenpkg.Adjustment
	for _, a := range records {
		fam := a.FamilyID
		if fam == "" {
			fam = defaultFamilyID
		}
		if fam == familyID {
			adjustments = append(adjustments, tokenpkg.Adjustment{At: a.CreatedAt, Tokens: a.DeltaTokens})
		}
	}
	if n := tokenpkg.PeriodTokens(purchases, adjustments, expires, limit, used); n > 0 {
		return n
	}
	return latest
}

func familyOuts(views []tokenFamilyView) []tokenFamilyOut {
	out := make([]tokenFamilyOut, 0, len(views))
	for _, v := range views {
		out = append(out, v.tokenFamilyOut)
	}
	return out
}

// tokenCompatBudget is the single budgets entry token keys keep for older
// clients: the sums over the active families. Expired families only show in
// token_families.
func tokenCompatBudget(views []tokenFamilyView) budgetOut {
	var bo budgetOut
	bo.Period = "total"
	for _, v := range views {
		if !v.Active {
			continue
		}
		bo.LimitTokens += v.limit
		bo.TokensUsed += v.TokensUsed
		bo.TokensRemain += v.TokensRemaining
		if v.alertPct > 0 && v.limit > 0 && v.TokensUsed*100 >= v.limit*int64(v.alertPct) {
			bo.Alert = true
		}
	}
	if bo.LimitTokens > 0 {
		bo.TokensPctUsed = float64(bo.TokensUsed) / float64(bo.LimitTokens) * 100
	}
	return bo
}

// activeChainNames returns the chain names of the active families, sorted.
// activeFamilyModels is the sorted union of the listed models of the active
// families, the same names token_families[].models shows.
func activeFamilyModels(views []tokenFamilyView) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, v := range views {
		if !v.Active {
			continue
		}
		for _, m := range v.Models {
			if !seen[m] {
				seen[m] = true
				out = append(out, m)
			}
		}
	}
	sort.Strings(out)
	return out
}

func activeChainNames(views []tokenFamilyView) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, v := range views {
		if !v.Active {
			continue
		}
		for _, n := range v.chainNames {
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	sort.Strings(out)
	return out
}

// budgetOut is one entry of the budgets list of the usage payloads.
type budgetOut struct {
	Period        string  `json:"period"`
	LimitTokens   int64   `json:"limit_tokens"`
	TokensUsed    int64   `json:"tokens_used"`
	TokensRemain  int64   `json:"tokens_remaining"`
	TokensPctUsed float64 `json:"tokens_pct_used"`
	LimitUSD      float64 `json:"limit_usd"`
	SpentUSD      float64 `json:"spent_usd"`
	USDRemaining  float64 `json:"usd_remaining"`
	USDUsed       float64 `json:"usd_pct_used"`
	Alert         bool    `json:"alert"`
}

// keyUsageTokenState returns the family views of a token key and whether the
// key is one. Other keys get nil.
func (s *Server) keyUsageTokenState(ctx context.Context, key store.APIKey, now time.Time) ([]tokenFamilyView, bool, error) {
	tk, err := s.db.TokenKeys().Get(ctx, key.ID)
	if errors.Is(err, store.ErrNotFound) {
		st, err := s.tokenKeyState(ctx, key)
		return nil, st.isToken, err
	}
	if err != nil {
		return nil, false, err
	}
	views, err := s.tokenFamilyViews(ctx, tenantOf(key), tk, now)
	return views, true, err
}
