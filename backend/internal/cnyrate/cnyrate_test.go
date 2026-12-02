package cnyrate

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/store"
)

func TestFetchReadsOfficialRate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/status", r.URL.Path)
		_, _ = w.Write([]byte(`{"success":true,"data":{"official_price_usd_cny_rate":6.6646,"quota_per_unit":500000}}`))
	}))
	defer srv.Close()

	rate, err := Fetch(context.Background(), srv.Client(), srv.URL)
	require.NoError(t, err)
	require.Equal(t, 6.6646, rate)
}

func TestFetchRejectsMissingRate(t *testing.T) {
	for _, body := range []string{`{"data":{}}`, `{"data":{"official_price_usd_cny_rate":0}}`, `not json`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(body))
		}))
		_, err := Fetch(context.Background(), srv.Client(), srv.URL)
		srv.Close()
		require.Error(t, err, body)
	}
}

func TestNextOnlyMovesPastTwoPercent(t *testing.T) {
	require.Equal(t, 6.6646, Next(6.6646, 6.70))
	require.Equal(t, 6.85, Next(6.6646, 6.85))
	require.Equal(t, 6.5, Next(6.6646, 6.5))
	require.Equal(t, 6.6, Next(0, 6.6))
}

func TestStatusBaseURL(t *testing.T) {
	require.Equal(t, "https://ai.wegoo.site",
		StatusBaseURL(store.CustomProvider{CostLookupBaseURL: "https://ai.wegoo.site/", BaseURL: "https://api-cf.wegoo.site/v1"}))
	require.Equal(t, "https://api-cf.wegoo.site",
		StatusBaseURL(store.CustomProvider{BaseURL: "https://api-cf.wegoo.site/v1"}))
}
