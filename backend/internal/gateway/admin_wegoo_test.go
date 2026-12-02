package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/cnyrate"
	"github.com/mydisha/keirouter/backend/internal/connectors"
	"github.com/mydisha/keirouter/backend/internal/dispatch"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// wegooStatus serves a new-api /api/status with the given rate.
func wegooStatus(t *testing.T, rate float64) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"official_price_usd_cny_rate": rate}})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// createWegoo creates a CNY custom provider whose rate is read from status.
func createWegoo(t *testing.T, s *Server, db *store.DB, status *httptest.Server) string {
	t.Helper()
	s.cnyRates = &cnyrate.Refresher{Repo: db.CustomProviders(), HTTP: status.Client(), Log: s.log, Now: time.Now}
	code, body := callCustomProvider(t, s.adminCreateCustomProvider, http.MethodPost, "", map[string]any{
		"display_name": "Wegoo Test", "dialect": "openai", "base_url": "https://api-cf.wegoo.example/v1"})
	require.Equal(t, http.StatusCreated, code, body)
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(body), &out))
	id := out["id"].(string)
	t.Cleanup(func() { connectors.UnregisterDynamicProvider(id) })

	// The admin API refuses loopback URLs, so point the rate source at the
	// test server directly in the store.
	p, err := db.CustomProviders().GetProvider(context.Background(), id)
	require.NoError(t, err)
	p.CostLookupBaseURL = status.URL
	require.NoError(t, db.CustomProviders().UpdateProvider(context.Background(), p))

	code, body = callCustomProvider(t, s.adminUpdateCustomProvider, http.MethodPatch, id, map[string]any{
		"balance_currency": "CNY", "cny_rate_buffer_percent": 5})
	require.Equal(t, http.StatusOK, code, body)
	return id
}

func addAccount(t *testing.T, db *store.DB, id, provider string) {
	t.Helper()
	now := time.Now()
	require.NoError(t, db.Accounts().Create(context.Background(), store.Account{
		ID: id, TenantID: store.DefaultTenantID, Provider: provider, Label: id,
		AuthKind: store.AuthAPIKey, Metadata: "{}", CreatedAt: now, UpdatedAt: now}))
}

func TestAdminCNYProviderFetchesRateOnSave(t *testing.T) {
	s, db := newCustomProviderTestServer(t)
	id := createWegoo(t, s, db, wegooStatus(t, 6.6646))

	p, err := db.CustomProviders().GetProvider(context.Background(), id)
	require.NoError(t, err)
	require.Equal(t, store.BalanceCNY, p.BalanceCurrency)
	require.Equal(t, 6.6646, p.CNYRate)
	rate, isCNY := connectors.CNYRate(id)
	require.True(t, isCNY)
	require.InDelta(t, 6.6646*0.95, rate, 1e-9)

	code, list := callCustomProvider(t, s.adminListCustomProviders, http.MethodGet, "", nil)
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, list, `"cny_rate":6.6646`)
	require.Contains(t, list, `"balance_currency":"CNY"`)
}

func TestAdminCNYProviderRejectsBadBalanceInput(t *testing.T) {
	s, db := newCustomProviderTestServer(t)
	id := createWegoo(t, s, db, wegooStatus(t, 6.6646))
	for _, body := range []map[string]any{
		{"balance_currency": "EUR"},
		{"cny_rate_buffer_percent": 60},
		{"cny_rate_buffer_percent": -1},
	} {
		code, out := callCustomProvider(t, s.adminUpdateCustomProvider, http.MethodPatch, id, body)
		require.Equal(t, http.StatusBadRequest, code, out)
	}
}

func TestAdminChainPinnedCNYSteps(t *testing.T) {
	s, db := newCustomProviderTestServer(t)
	s.chains = db.Chains()
	id := createWegoo(t, s, db, wegooStatus(t, 6.6646))
	addAccount(t, db, "acc-lite", id)
	addAccount(t, db, "acc-openai", "openai")

	step := func(extra string) string {
		return `{"name":"wg","steps":[{"provider":"` + id + `","model":"deepseek-v4.1-flash"` + extra + `}]}`
	}
	cases := []struct{ name, body, want string }{
		{"account of another provider", step(`,"account_id":"acc-openai","static_input_per_m":1,"static_output_per_m":4`), "does not belong"},
		{"unknown account", step(`,"account_id":"nope","static_input_per_m":1,"static_output_per_m":4`), "does not belong"},
		{"cny step without price", step(`,"account_id":"acc-lite"`), "needs its own static price"},
		{"cny fallback", `{"name":"wg","fallback_provider":"` + id + `","fallback_model":"m","steps":[{"provider":"openai","model":"gpt-4o"}]}`, "cannot be the chain fallback"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, _, body := postChain(t, s, tc.body)
			require.Equal(t, http.StatusBadRequest, code, body)
			require.Contains(t, body, tc.want)
		})
	}

	code, _, body := postChain(t, s, step(`,"account_id":"acc-lite","static_input_per_m":1,"static_output_per_m":4,"display_name":"Wegoo Lite"`))
	require.Equal(t, http.StatusCreated, code, body)
	st := listChains(t, s)[0]["steps"].([]any)[0].(map[string]any)
	require.Equal(t, "acc-lite", st["account_id"])
}

func TestAdminRefusesCurrencySwitchWhileChainsUseProvider(t *testing.T) {
	s, db := newCustomProviderTestServer(t)
	s.chains = db.Chains()
	code, body := callCustomProvider(t, s.adminCreateCustomProvider, http.MethodPost, "", map[string]any{
		"display_name": "Priced USD", "dialect": "openai", "base_url": "https://api.example.com/v1"})
	require.Equal(t, http.StatusCreated, code, body)
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(body), &out))
	id := out["id"].(string)
	t.Cleanup(func() { connectors.UnregisterDynamicProvider(id) })

	code, _, body = postChain(t, s, `{"name":"usd-priced","steps":[{"provider":"`+id+`","model":"m","static_input_per_m":1,"static_output_per_m":4}]}`)
	require.Equal(t, http.StatusCreated, code, body)

	code, body = callCustomProvider(t, s.adminUpdateCustomProvider, http.MethodPatch, id, map[string]any{"balance_currency": "CNY"})
	require.Equal(t, http.StatusBadRequest, code, body)
	require.Contains(t, body, "usd-priced")
	_, isCNY := connectors.CNYRate(id)
	require.False(t, isCNY, "the provider must stay USD")

	// Other settings still save while the currency is unchanged.
	code, body = callCustomProvider(t, s.adminUpdateCustomProvider, http.MethodPatch, id, map[string]any{"balance_currency": "USD", "cny_rate_buffer_percent": 7})
	require.Equal(t, http.StatusOK, code, body)
}

func TestDeclaredOrderMatchesCNYImageStep(t *testing.T) {
	connectors.RegisterDynamicProvider(connectors.DynamicProvider{ID: "custom-openai-wegoo-img", BalanceCNY: true, CNYRate: 6.3314})
	t.Cleanup(func() { connectors.UnregisterDynamicProvider("custom-openai-wegoo-img") })
	c := store.Chain{Steps: []store.ChainStep{
		{Position: 0, Provider: "custom-openai-wegoo-img", Model: "gpt-image-1", AccountID: "acc-img", StaticPerImage: 0.3},
		{Position: 1, Provider: "openai", Model: "gpt-image-1", StaticPerImage: 0.04},
	}}
	ts := dispatch.TargetsFromChain(c)
	got := declaredOrder(c, []dispatch.Target{ts[1], ts[0]})
	require.Equal(t, "custom-openai-wegoo-img", got[0].Provider)
}
