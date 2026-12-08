package finance

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mydisha/keirouter/backend/internal/market"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// ErrBadRange is returned (wrapped) for an unknown range name.
var ErrBadRange = errors.New("finance: unknown range")

// Loader reads the data the finance math needs from the store. Admin finance
// is single-tenant and always reads store.DefaultTenantID.
type Loader struct {
	DB       *store.DB
	Settings func(ctx context.Context, key string) (string, error)
	InFlight func() map[string]int64 // may be nil
	Now      func() time.Time        // nil = time.Now
}

// Report is the finance dashboard payload for one range.
type Report struct {
	Range    string
	From, To string // custom range days, YYYY-MM-DD; empty for named ranges
	Overview Overview
	Series   Series
}

func (l *Loader) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

func (l *Loader) inflight() map[string]int64 {
	if l.InFlight == nil {
		return map[string]int64{}
	}
	if m := l.InFlight(); m != nil {
		return m
	}
	return map[string]int64{}
}

// Markups returns the global market markup and each chain's effective markup.
func (l *Loader) Markups(ctx context.Context) (Markups, error) {
	var global float64
	if l.Settings != nil {
		global = market.LoadSettings(ctx, l.Settings).MarkupPercent
	} else {
		global = market.DefaultSettings().MarkupPercent
	}
	chains, err := l.DB.Chains().ListByTenant(ctx, store.DefaultTenantID)
	if err != nil {
		return Markups{}, fmt.Errorf("finance: list chains: %w", err)
	}
	m := Markups{Global: global, ByChain: make(map[string]float64, len(chains))}
	for _, c := range chains {
		m.ByChain[c.ID] = market.EffectiveMarkup(c.MarkupPercent, global)
	}
	return m, nil
}

// Report builds the overview and chart series for a named range.
func (l *Loader) Report(ctx context.Context, rangeName string) (Report, error) {
	now := l.now()
	start, err := RangeStart(rangeName, now)
	if err != nil {
		return Report{}, fmt.Errorf("%w: %q", ErrBadRange, rangeName)
	}
	plan, err := planSeries(rangeName, now)
	if err != nil {
		return Report{}, fmt.Errorf("%w: %q", ErrBadRange, rangeName)
	}
	return l.build(ctx, rangeName, start, time.Time{}, plan, now)
}

// ReportCustom builds the report for the days from..to, both inclusive, as
// YYYY-MM-DD in hosting.Zone.
func (l *Loader) ReportCustom(ctx context.Context, from, to string) (Report, error) {
	f, err := ParseDay(from)
	if err != nil {
		return Report{}, fmt.Errorf("%w: from %q", ErrBadRange, from)
	}
	t, err := ParseDay(to)
	if err != nil {
		return Report{}, fmt.Errorf("%w: to %q", ErrBadRange, to)
	}
	now := l.now()
	plan, err := planCustom(f, t, now)
	if err != nil {
		return Report{}, fmt.Errorf("%w: %s to %s", ErrBadRange, from, to)
	}
	rep, err := l.build(ctx, "custom", f, plan.until, plan, now)
	if err != nil {
		return Report{}, err
	}
	rep.From, rep.To = from, to
	return rep, nil
}

func (l *Loader) build(ctx context.Context, rangeName string, start, until time.Time, plan seriesPlan, now time.Time) (Report, error) {
	m, err := l.Markups(ctx)
	if err != nil {
		return Report{}, err
	}
	rangeRows, err := l.DB.Usage().CostBasisBetween(ctx, store.DefaultTenantID, start, until)
	if err != nil {
		return Report{}, err
	}
	paid, err := l.DB.PaymentOrders().PaidTotalsBetween(ctx, start, until)
	if err != nil {
		return Report{}, err
	}
	tokenPaid, err := l.DB.PaymentOrders().PaidTokenTotalsBetween(ctx, start, until)
	if err != nil {
		return Report{}, err
	}
	tokenBalance, err := l.DB.PaymentOrders().BalanceTokenTotalsBetween(ctx, start, until)
	if err != nil {
		return Report{}, err
	}
	outstanding, err := l.DB.Usage().OutstandingPortalCredit(ctx, store.DefaultTenantID)
	if err != nil {
		return Report{}, err
	}
	pts, err := l.DB.Usage().CostBasisSeriesBetween(ctx, store.DefaultTenantID, plan.querySince(), plan.until, plan.slot, plan.offset)
	if err != nil {
		return Report{}, err
	}
	o := BuildOverview(rangeRows, m, paid, tokenPaid, outstanding, l.inflight())
	o.TokenFromBalanceIDR, o.TokenFromBalanceOrders = tokenBalance.AmountIDR, tokenBalance.Count
	return Report{
		Range:    rangeName,
		Overview: o,
		Series:   BuildSeries(plan, pts, m, now),
	}, nil
}
