package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/config"
	"github.com/mydisha/keirouter/backend/internal/connectors"
	"github.com/mydisha/keirouter/backend/internal/dispatch"
	"github.com/mydisha/keirouter/backend/internal/identity"
	"github.com/mydisha/keirouter/backend/internal/store"
)

const rowsProvider = "custom-openai-wegoo-rows"

// channelChain is a chain of two Wegoo channels pinned to their own keys,
// priced in CNY at a rate of 6 CNY per USD with no markup.
func channelChain(t *testing.T) (*Server, store.Chain) {
	t.Helper()
	connectors.RegisterDynamicProvider(connectors.DynamicProvider{ID: rowsProvider, BalanceCNY: true, CNYRate: 6})
	t.Cleanup(func() { connectors.UnregisterDynamicProvider(rowsProvider) })
	db, err := store.Open(context.Background(), config.DatabaseConfig{Driver: "sqlite", DSN: ":memory:"}, t.TempDir())
	require.NoError(t, err)
	require.NoError(t, db.Migrate(context.Background()))
	require.NoError(t, db.Tenants().EnsureDefault(context.Background()))
	t.Cleanup(func() { _ = db.Close() })
	gw := New(Deps{Config: config.Default(), DB: db, Usage: db.Usage(), Settings: db.Settings(), Chains: db.Chains(), Identity: identity.New(db.APIKeys())})
	zero := 0.0
	c := store.Chain{ID: "c-wg", Name: "ds", Strategy: "priority", MarkupPercent: &zero, Steps: []store.ChainStep{
		{ID: "s-lite", Position: 0, Provider: rowsProvider, Model: "ds", AccountID: "acc-lite", DisplayName: "Wegoo Lite", StaticInputPerM: 0.6, StaticOutputPerM: 2.4},
		{ID: "s-native", Position: 1, Provider: rowsProvider, Model: "ds", AccountID: "acc-native", DisplayName: "Wegoo Native", StaticInputPerM: 3, StaticOutputPerM: 12},
	}}
	return gw, c
}

func TestPublicPriceListsEachChannel(t *testing.T) {
	gw, c := channelChain(t)
	raw, err := json.Marshal(gw.publicChainPrice(c, 0, nil))
	require.NoError(t, err)
	var out struct {
		Providers []struct {
			Name      string   `json:"name"`
			InputPerM *float64 `json:"input_per_m"`
		} `json:"providers"`
	}
	require.NoError(t, json.Unmarshal(raw, &out))
	require.Len(t, out.Providers, 2, string(raw))
	require.Equal(t, "Wegoo Lite", out.Providers[0].Name)
	require.Equal(t, "Wegoo Native", out.Providers[1].Name)
	require.InDelta(t, 0.1, *out.Providers[0].InputPerM, 1e-9)
	require.InDelta(t, 0.5, *out.Providers[1].InputPerM, 1e-9)
}

func TestModelSettingsListsEachChannel(t *testing.T) {
	gw, c := channelChain(t)
	key := store.APIKey{ID: "k", ModelDisabledProviders: map[string][]string{"ds": {rowsProvider + "@acc-native"}}}
	row := gw.modelSettingsRow(key, c, 0, nil, nil)
	require.Len(t, row.Providers, 2)
	require.Equal(t, "Wegoo Lite", row.Providers[0].Name)
	require.True(t, row.Providers[0].Enabled)
	require.Equal(t, "Wegoo Native", row.Providers[1].Name)
	require.False(t, row.Providers[1].Enabled)

	redactModelSettingsRow(&row, c)
	require.Equal(t, "s-lite", row.Providers[0].ID)
	require.Equal(t, "s-native", row.Providers[1].ID)
	got, ok := resolvePortalProvider(c, "s-native")
	require.True(t, ok)
	require.Equal(t, rowsProvider+"@acc-native", got)
}

func TestFilterStepsDropsOnlyDisabledChannel(t *testing.T) {
	_, c := channelChain(t)
	key := store.APIKey{ID: "k", ModelDisabledProviders: map[string][]string{"ds": {rowsProvider + "@acc-native"}},
		AllowedProviders: []string{rowsProvider}}
	kept, _ := filterStepsForKey(dispatch.TargetsFromChain(c), key, "ds")
	require.Len(t, kept, 1)
	require.Equal(t, "acc-lite", kept[0].AccountID)

	// Turning the whole provider off still drops every channel.
	key.ModelDisabledProviders = map[string][]string{"ds": {rowsProvider}}
	kept, _ = filterStepsForKey(dispatch.TargetsFromChain(c), key, "ds")
	require.Empty(t, kept)
}

func TestProviderHeaderNamesTheServingChannel(t *testing.T) {
	gw, c := channelChain(t)
	c.TenantID = store.DefaultTenantID
	require.NoError(t, gw.chains.Create(context.Background(), c))
	got := gw.publicProviderHeader(context.Background(), store.DefaultTenantID, rowsProvider, c.ID, "acc-native")
	require.Equal(t, "Wegoo Native", got)
	got = gw.publicProviderHeader(context.Background(), store.DefaultTenantID, rowsProvider, c.ID, "acc-lite")
	require.Equal(t, "Wegoo Lite", got)
}

// storedChannelChain stores the two-channel chain with an official price of
// $1/$4, so the catalog can compute discounts.
func storedChannelChain(t *testing.T) (*Server, store.Chain) {
	t.Helper()
	gw, c := channelChain(t)
	in, out := 1.0, 4.0
	c.TenantID, c.OfficialInputPerM, c.OfficialOutputPerM = store.DefaultTenantID, &in, &out
	require.NoError(t, gw.chains.Create(context.Background(), c))
	return gw, c
}

func TestCatalogShowsChannelRange(t *testing.T) {
	gw, _ := storedChannelChain(t)
	rows, err := gw.publicModelRows(context.Background())
	require.NoError(t, err)
	require.Len(t, rows, 1)
	r := rows[0]
	require.Equal(t, "live", r.PriceBasis)
	require.InDelta(t, 0.1, r.InputPerM, 1e-9)
	require.InDelta(t, 0.4, r.OutputPerM, 1e-9)
	require.InDelta(t, 0.5, r.MaxInputPerM, 1e-9)
	require.InDelta(t, 2.0, r.MaxOutputPerM, 1e-9)
	require.Equal(t, 90, r.UpToDiscountPct)
	require.True(t, r.HasDetail)
}

func TestCatalogSingleStaticStepStaysFixed(t *testing.T) {
	gw, c := channelChain(t)
	c.TenantID, c.Steps = store.DefaultTenantID, c.Steps[:1]
	require.NoError(t, gw.chains.Create(context.Background(), c))
	rows, err := gw.publicModelRows(context.Background())
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "fixed", rows[0].PriceBasis)
	require.Zero(t, rows[0].MaxInputPerM)
	require.False(t, rows[0].HasDetail)
}

func TestModelDetailListsStaticChannels(t *testing.T) {
	gw, _ := storedChannelChain(t)
	rec := httptest.NewRecorder()
	gw.publicModelDetail(rec, httptest.NewRequest(http.MethodGet, "/v1/public/model-detail?model=ds", nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var d struct {
		Best *struct {
			InputPerM float64 `json:"input_per_m"`
		} `json:"best"`
		Performance *struct {
			Routes []struct {
				Name      string   `json:"name"`
				InputPerM *float64 `json:"input_per_m"`
			} `json:"routes"`
		} `json:"performance"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &d))
	require.NotNil(t, d.Performance)
	require.Len(t, d.Performance.Routes, 2)
	require.Equal(t, "Wegoo Lite", d.Performance.Routes[0].Name)
	require.Equal(t, "Wegoo Native", d.Performance.Routes[1].Name)
	require.InDelta(t, 0.1, d.Best.InputPerM, 1e-9)
}
