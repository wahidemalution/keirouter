package store

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func sampleOrder(id string) PaymentOrder {
	return PaymentOrder{
		ID: id, TenantID: DefaultTenantID, KeyID: "key1", GoogleSub: "sub1",
		AmountIDR: 50000, CreditMicros: 3_100_000, FxRateMicros: 16_100_000_000,
		Status: PaymentPending, Provider: "sumopod", ProviderPaymentID: "pay-" + id,
		PaymentLinkURL: "https://pay/pay-" + id, IdempotencyKey: "idem-" + id,
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
}

func TestPaymentOrderRepo_CRUD(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	o := sampleOrder("p1")
	require.NoError(t, db.PaymentOrders().Create(ctx, o))

	got, err := db.PaymentOrders().Get(ctx, "p1")
	require.NoError(t, err)
	require.Equal(t, int64(50000), got.AmountIDR)
	require.Equal(t, int64(3_100_000), got.CreditMicros)
	require.Equal(t, PaymentPending, got.Status)

	byProvider, err := db.PaymentOrders().GetByProviderPaymentID(ctx, "sumopod", "pay-p1")
	require.NoError(t, err)
	require.Equal(t, "p1", byProvider.ID)

	byIdem, err := db.PaymentOrders().GetByIdempotencyKey(ctx, "idem-p1")
	require.NoError(t, err)
	require.Equal(t, "p1", byIdem.ID)

	_, err = db.PaymentOrders().Get(ctx, "missing")
	require.ErrorIs(t, err, ErrNotFound)

	// duplicate provider payment id rejected
	dup := sampleOrder("p2")
	dup.IdempotencyKey = "other"
	dup.ProviderPaymentID = "pay-p1"
	require.Error(t, db.PaymentOrders().Create(ctx, dup))
}

func TestPaymentOrderRepo_TransitionOnTx(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	require.NoError(t, db.PaymentOrders().Create(ctx, sampleOrder("p1")))

	tx, err := db.SQL().BeginTx(ctx, nil)
	require.NoError(t, err)
	ok, err := db.PaymentOrders().TransitionOnTx(ctx, tx, "p1", PaymentPending, PaymentCompleted, "webhook", "", "2026-01-01T00:00:00Z")
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, tx.Commit())

	// second transition from pending must not apply
	tx2, err := db.SQL().BeginTx(ctx, nil)
	require.NoError(t, err)
	defer tx2.Rollback()
	ok2, err := db.PaymentOrders().TransitionOnTx(ctx, tx2, "p1", PaymentPending, PaymentManual, "dashboard", "r", "")
	require.NoError(t, err)
	require.False(t, ok2)
}

func TestPaymentOrderRepo_ListAndSum(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	require.NoError(t, db.PaymentOrders().Create(ctx, sampleOrder("p1")))

	c, err := db.PaymentOrders().Get(ctx, "p1")
	require.NoError(t, err)
	require.Equal(t, PaymentPending, c.Status)

	sum, err := db.PaymentOrders().SumCompletedCreditByKey(ctx, "key1")
	require.NoError(t, err)
	require.EqualValues(t, 0, sum)

	// complete p1
	tx, err := db.SQL().BeginTx(ctx, nil)
	require.NoError(t, err)
	ok, err := db.PaymentOrders().TransitionOnTx(ctx, tx, "p1", PaymentPending, PaymentCompleted, "webhook", "", "")
	require.NoError(t, err)
	require.True(t, ok)
	require.NoError(t, tx.Commit())

	sum, err = db.PaymentOrders().SumCompletedCreditByKey(ctx, "key1")
	require.NoError(t, err)
	require.EqualValues(t, 3_100_000, sum)
}

func TestPaymentOrderRejectsUnknownSourceAndPayMethod(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	bad := sampleOrder("bad-src")
	bad.Source = "mobile"
	require.Error(t, db.PaymentOrders().Create(ctx, bad))
	bad = sampleOrder("bad-pay")
	bad.PayMethod = "card"
	require.Error(t, db.PaymentOrders().Create(ctx, bad))
	_, err := db.PaymentOrders().Get(ctx, "bad-src")
	require.ErrorIs(t, err, ErrNotFound)
	_, err = db.PaymentOrders().Get(ctx, "bad-pay")
	require.ErrorIs(t, err, ErrNotFound)

	for i, c := range []struct{ src, pay string }{
		{OrderSourcePortal, PayMethodGateway}, {OrderSourceAPI, PayMethodBalance}, {"", ""},
	} {
		o := sampleOrder("ok-" + string(rune('a'+i)))
		o.Source, o.PayMethod = c.src, c.pay
		require.NoError(t, db.PaymentOrders().Create(ctx, o))
	}
}

func TestBalanceTokenTotalsBetween(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	mk := func(id, pay string, status PaymentOrderStatus, amount int64) {
		o := sampleOrder(id)
		o.Product, o.PayMethod, o.Status, o.AmountIDR, o.CreditMicros = ProductToken, pay, status, amount, 0
		o.PaidAt = time.Now().UTC().Format(time.RFC3339)
		require.NoError(t, db.PaymentOrders().Create(ctx, o))
	}
	mk("g1", PayMethodGateway, PaymentCompleted, 59000)
	mk("b1", PayMethodBalance, PaymentCompleted, 53100)
	mk("b2", PayMethodBalance, PaymentCompleted, 15000)
	mk("b3", PayMethodBalance, PaymentPending, 99999)

	since := time.Now().Add(-time.Hour)
	cash, err := db.PaymentOrders().PaidTokenTotalsBetween(ctx, since, time.Time{})
	require.NoError(t, err)
	require.Equal(t, PaidOrderTotals{Count: 1, AmountIDR: 59000}, cash)
	bal, err := db.PaymentOrders().BalanceTokenTotalsBetween(ctx, since, time.Time{})
	require.NoError(t, err)
	require.Equal(t, PaidOrderTotals{Count: 2, AmountIDR: 68100}, bal)
}

func TestPaymentOrderTokenNewKeyRoundTrip(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	o := sampleOrder("nk1")
	o.TokenNewKey = true
	require.NoError(t, db.PaymentOrders().Create(ctx, o))
	require.NoError(t, db.PaymentOrders().Create(ctx, sampleOrder("nk0")))
	got, err := db.PaymentOrders().Get(ctx, "nk1")
	require.NoError(t, err)
	require.True(t, got.TokenNewKey)
	got, err = db.PaymentOrders().Get(ctx, "nk0")
	require.NoError(t, err)
	require.False(t, got.TokenNewKey)
}

func TestPaymentOrderRepo_SumBalancePaidByKey(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	token := func(id, payMethod string, status PaymentOrderStatus, micros int64) PaymentOrder {
		o := sampleOrder(id)
		o.Product, o.PayMethod, o.Status, o.BalanceMicros, o.CreditMicros = ProductToken, payMethod, status, micros, 0
		if payMethod == PayMethodBalance {
			o.Provider, o.ProviderPaymentID, o.PaymentLinkURL = "", "", ""
		}
		return o
	}
	require.NoError(t, db.PaymentOrders().Create(ctx, token("b1", PayMethodBalance, PaymentCompleted, 1_000_000)))
	require.NoError(t, db.PaymentOrders().Create(ctx, token("b2", PayMethodBalance, PaymentCompleted, 250_000)))
	require.NoError(t, db.PaymentOrders().Create(ctx, token("g1", PayMethodGateway, PaymentCompleted, 0)))
	other := token("b3", PayMethodBalance, PaymentCompleted, 9_000_000)
	other.KeyID = "key2"
	require.NoError(t, db.PaymentOrders().Create(ctx, other))
	credit := sampleOrder("c1")
	credit.Status = PaymentCompleted
	require.NoError(t, db.PaymentOrders().Create(ctx, credit))

	sum, err := db.PaymentOrders().SumBalancePaidByKey(ctx, "key1")
	require.NoError(t, err)
	require.EqualValues(t, 1_250_000, sum)
	sum, err = db.PaymentOrders().SumBalancePaidByKey(ctx, "nobody")
	require.NoError(t, err)
	require.EqualValues(t, 0, sum)
}
