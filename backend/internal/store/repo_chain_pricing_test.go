package store

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestChainPricingRoundTrip(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	now := time.Now().UTC()
	c := Chain{
		ID: "c-price", TenantID: DefaultTenantID, Name: "priced", Strategy: "priority",
		InputPerM: 2.5, OutputPerM: 10, CacheWritePerM: 3.125, CacheReadPerM: 0.25,
		CreatedAt: now, UpdatedAt: now,
		Steps: []ChainStep{{
			ID: "s1", ChainID: "c-price", Position: 0, Provider: "openai", Model: "gpt-4o", CreatedAt: now,
		}},
	}
	require.NoError(t, db.Chains().Create(ctx, c))

	got, err := db.Chains().Get(ctx, "c-price")
	require.NoError(t, err)
	require.Equal(t, 2.5, got.InputPerM)
	require.Equal(t, 10.0, got.OutputPerM)
	require.Equal(t, 3.125, got.CacheWritePerM)
	require.Equal(t, 0.25, got.CacheReadPerM)

	// Update path must keep chain rates.
	c.CacheReadPerM = 0.5
	require.NoError(t, db.Chains().Update(ctx, c))
	again, err := db.Chains().Get(ctx, "c-price")
	require.NoError(t, err)
	require.Equal(t, 0.5, again.CacheReadPerM)

	list, err := db.Chains().ListByTenant(ctx, DefaultTenantID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, 3.125, list[0].CacheWritePerM)
}

func TestChainMarkupOverrideRoundTrip(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	now := time.Now().UTC()
	step := []ChainStep{{ID: "s", ChainID: "c-mk", Position: 0, Provider: "openai", Model: "gpt-4o", CreatedAt: now}}
	c := Chain{ID: "c-mk", TenantID: DefaultTenantID, Name: "mk", Strategy: "priority", CreatedAt: now, UpdatedAt: now, Steps: step}
	require.NoError(t, db.Chains().Create(ctx, c))
	got, err := db.Chains().Get(ctx, "c-mk")
	require.NoError(t, err)
	require.Nil(t, got.MarkupPercent, "unset markup must follow global (nil)")

	zero := 0.0
	c.MarkupPercent = &zero
	require.NoError(t, db.Chains().Update(ctx, c))
	got, err = db.Chains().Get(ctx, "c-mk")
	require.NoError(t, err)
	require.NotNil(t, got.MarkupPercent, "explicit 0 must survive as an override")
	require.Equal(t, 0.0, *got.MarkupPercent)

	v := 25.5
	c.MarkupPercent = &v
	require.NoError(t, db.Chains().Update(ctx, c))
	list, err := db.Chains().ListByTenant(ctx, DefaultTenantID)
	require.NoError(t, err)
	require.Equal(t, 25.5, *list[0].MarkupPercent)

	c.MarkupPercent = nil
	require.NoError(t, db.Chains().Update(ctx, c))
	got, err = db.Chains().Get(ctx, "c-mk")
	require.NoError(t, err)
	require.Nil(t, got.MarkupPercent)
}

func TestChainOfficialPriceRoundTrip(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	now := time.Now().UTC()
	in, out := 0.36, 6.84
	c := Chain{
		ID: "c-off", TenantID: DefaultTenantID, Name: "official", Strategy: "priority",
		OfficialInputPerM: &in, OfficialOutputPerM: &out, CreatedAt: now, UpdatedAt: now,
		Steps: []ChainStep{{ID: "s1", ChainID: "c-off", Provider: "openai", Model: "gpt-4o", CreatedAt: now}},
	}
	require.NoError(t, db.Chains().Create(ctx, c))
	got, err := db.Chains().Get(ctx, "c-off")
	require.NoError(t, err)
	require.Equal(t, 0.36, *got.OfficialInputPerM)
	require.Equal(t, 6.84, *got.OfficialOutputPerM)

	c.OfficialInputPerM, c.OfficialOutputPerM = nil, nil
	require.NoError(t, db.Chains().Update(ctx, c))
	list, err := db.Chains().ListByTenant(ctx, DefaultTenantID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Nil(t, list[0].OfficialInputPerM)
	require.Nil(t, list[0].OfficialOutputPerM)
}

func TestChainRepoPersistsStepStaticPrice(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	now := time.Now().UTC()
	f := func(v float64) *float64 { return &v }
	c := Chain{
		ID: "c-static", TenantID: DefaultTenantID, Name: "static", Strategy: "priority",
		CreatedAt: now, UpdatedAt: now,
		Steps: []ChainStep{
			{ID: "s0", ChainID: "c-static", Position: 0, Provider: "openai", Model: "glm-5", MarketSlug: "surplus-untrusted:glm-5", CreatedAt: now},
			{ID: "s1", ChainID: "c-static", Position: 1, Provider: "openai", Model: "glm-5", CreatedAt: now,
				StaticInputPerM: 0.5, StaticOutputPerM: 2, StaticCacheReadPerM: f(0.04), MarkupPercent: f(0)},
		},
	}
	require.NoError(t, db.Chains().Create(ctx, c))

	check := func(got Chain) {
		t.Helper()
		require.Len(t, got.Steps, 2)
		require.Equal(t, 0.5, got.Steps[1].StaticInputPerM)
		require.Equal(t, 2.0, got.Steps[1].StaticOutputPerM)
		require.Equal(t, 0.04, *got.Steps[1].StaticCacheReadPerM)
		require.Nil(t, got.Steps[1].StaticCacheWritePerM)
		require.Equal(t, 0.0, *got.Steps[1].MarkupPercent)
		require.Nil(t, got.Steps[0].MarkupPercent)
		require.False(t, got.Steps[0].HasStaticPrice())
		require.True(t, got.Steps[1].HasStaticPrice())
	}
	got, err := db.Chains().Get(ctx, "c-static")
	require.NoError(t, err)
	check(got)
	list, err := db.Chains().ListByTenant(ctx, DefaultTenantID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	check(list[0])

	c.Steps[1].MarkupPercent = f(15)
	c.Steps[1].StaticCacheReadPerM = nil
	require.NoError(t, db.Chains().Update(ctx, c))
	again, err := db.Chains().Get(ctx, "c-static")
	require.NoError(t, err)
	require.Equal(t, 15.0, *again.Steps[1].MarkupPercent)
	require.Nil(t, again.Steps[1].StaticCacheReadPerM)
	require.Equal(t, 0.5, again.Steps[1].StaticInputPerM)
}

func TestChainRepoPersistsStepDiscount(t *testing.T) {
	ctx := context.Background()
	db := newTestDB(t)
	now := time.Now().UTC()
	f := func(v float64) *float64 { return &v }
	c := Chain{
		ID: "c-disc", TenantID: DefaultTenantID, Name: "disc", Strategy: "priority",
		CreatedAt: now, UpdatedAt: now,
		Steps: []ChainStep{
			{ID: "s0", ChainID: "c-disc", Position: 0, Provider: "openai", Model: "glm-5", CreatedAt: now,
				StaticInputPerM: 1, StaticOutputPerM: 4, DiscountPercent: f(90), CostMultiplier: f(0.01)},
			{ID: "s1", ChainID: "c-disc", Position: 1, Provider: "openai", Model: "glm-5", MarketSlug: "surplus-untrusted:glm-5", CreatedAt: now},
		},
	}
	require.NoError(t, db.Chains().Create(ctx, c))
	got, err := db.Chains().Get(ctx, "c-disc")
	require.NoError(t, err)
	require.Equal(t, 90.0, *got.Steps[0].DiscountPercent)
	require.Equal(t, 0.01, *got.Steps[0].CostMultiplier)
	require.Nil(t, got.Steps[1].DiscountPercent)
	require.Nil(t, got.Steps[1].CostMultiplier)
}
