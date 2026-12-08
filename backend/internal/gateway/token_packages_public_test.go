package gateway

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
)

// getRouted serves path through the full router with no credentials.
func getRouted(t *testing.T, s *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func TestPublicTokenPackagesMatchesPortal(t *testing.T) {
	s, _, _ := tokenPortalServer(t)
	s.router = s.routes()
	ctx := t.Context()

	pub := getRouted(t, s, "/v1/token-packages")
	require.Equal(t, http.StatusOK, pub.Code, pub.Body.String())
	portal := getRouted(t, s, "/portal/token/packages")
	require.Equal(t, http.StatusOK, portal.Code, portal.Body.String())
	require.JSONEq(t, portal.Body.String(), pub.Body.String())
	require.Contains(t, pub.Body.String(), "tp-100m")

	// A key in the header is ignored: the route never runs key auth.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/token-packages", nil)
	req.Header.Set("Authorization", "Bearer not-a-real-key")
	s.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.JSONEq(t, portal.Body.String(), rec.Body.String())

	// A disabled package is hidden from both the same way.
	p, err := s.db.TokenPackages().Get(ctx, "tp-100m")
	require.NoError(t, err)
	p.Enabled = false
	require.NoError(t, s.db.TokenPackages().Update(ctx, p))

	pub = getRouted(t, s, "/v1/token-packages")
	require.Equal(t, http.StatusOK, pub.Code, pub.Body.String())
	require.NotContains(t, pub.Body.String(), "tp-100m")
	require.Contains(t, pub.Body.String(), "tp-days-15")
	require.JSONEq(t, getRouted(t, s, "/portal/token/packages").Body.String(), pub.Body.String())

	// Not on sale: no packages, on_sale false, still no key needed.
	require.NoError(t, tokenpkg.Save(ctx, s.db.Settings(), tokenpkg.Settings{Enabled: false}))
	pub = getRouted(t, s, "/v1/token-packages")
	require.Equal(t, http.StatusOK, pub.Code, pub.Body.String())
	require.JSONEq(t, `{"on_sale":false,"packages":[],"models":[],"terms_version":"`+tokenpkg.TermsVersion+`","rpm_limit":null,"concurrency_limit":null}`, pub.Body.String())
}
