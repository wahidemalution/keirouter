package store

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestChainStepAccountIDRoundTrip(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	now := time.Now().UTC()
	c := Chain{
		ID: "c-wg", TenantID: DefaultTenantID, Name: "wg", Strategy: "priority", CreatedAt: now, UpdatedAt: now,
		Steps: []ChainStep{
			{ID: "s1", ChainID: "c-wg", Position: 0, Provider: "wegoo", Model: "m", AccountID: "acc-lite",
				StaticInputPerM: 1, StaticOutputPerM: 4, CreatedAt: now},
			{ID: "s2", ChainID: "c-wg", Position: 1, Provider: "wegoo", Model: "m", CreatedAt: now},
		},
	}
	require.NoError(t, db.Chains().Create(ctx, c))
	got, err := db.Chains().Get(ctx, "c-wg")
	require.NoError(t, err)
	require.Equal(t, "acc-lite", got.Steps[0].AccountID)
	require.Equal(t, "", got.Steps[1].AccountID)
}

func TestCustomProviderCNYRoundTrip(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	repo := db.CustomProviders()
	override := 7.0
	p := CustomProvider{ID: "wegoo", TenantID: DefaultTenantID, DisplayName: "Wegoo", Alias: "wegoo",
		Dialect: "openai", BaseURL: "https://api-cf.wegoo.site/v1",
		BalanceCurrency: BalanceCNY, CNYRateBufferPercent: 5, CNYRateOverride: &override}
	require.NoError(t, repo.CreateProvider(ctx, p))

	fetched := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	require.NoError(t, repo.UpdateCNYRate(ctx, "wegoo", 6.6646, fetched))

	got, err := repo.GetProvider(ctx, "wegoo")
	require.NoError(t, err)
	require.Equal(t, BalanceCNY, got.BalanceCurrency)
	require.Equal(t, 6.6646, got.CNYRate)
	require.NotNil(t, got.CNYRateFetchedAt)
	require.True(t, fetched.Equal(*got.CNYRateFetchedAt))
	require.Equal(t, 5.0, got.CNYRateBufferPercent)
	require.NotNil(t, got.CNYRateOverride)
	require.Equal(t, 7.0, *got.CNYRateOverride)

	got.CNYRateOverride = nil
	require.NoError(t, repo.UpdateProvider(ctx, got))
	got, err = repo.GetProvider(ctx, "wegoo")
	require.NoError(t, err)
	require.Nil(t, got.CNYRateOverride)
	require.Equal(t, 6.6646, got.CNYRate)
}

func TestEffectiveCNYRate(t *testing.T) {
	override := 7.0
	cases := []struct {
		name string
		p    CustomProvider
		want float64
	}{
		{"fetched rate with buffer", CustomProvider{BalanceCurrency: BalanceCNY, CNYRate: 6.6646, CNYRateBufferPercent: 5}, 6.6646 * 0.95},
		{"override wins", CustomProvider{BalanceCurrency: BalanceCNY, CNYRate: 6.6646, CNYRateBufferPercent: 5, CNYRateOverride: &override}, 7 * 0.95},
		{"no rate yet", CustomProvider{BalanceCurrency: BalanceCNY, CNYRateBufferPercent: 5}, 0},
		{"usd provider", CustomProvider{BalanceCurrency: "USD", CNYRate: 6.6646}, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.InDelta(t, tc.want, tc.p.EffectiveCNYRate(), 1e-12)
		})
	}
}
