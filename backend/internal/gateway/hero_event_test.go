package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func postBranding(s *Server, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.adminUpdateBranding(rec, httptest.NewRequest(http.MethodPost, "/settings/branding", strings.NewReader(body)))
	return rec
}

func getHero(t *testing.T, s *Server) string {
	t.Helper()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/public/hero", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	return rec.Body.String()
}

func TestHeroEventEndsAfterItsLastDayInWIB(t *testing.T) {
	b := BrandingSettings{HeroEvent: "christmas", HeroEventUntil: "2027-01-01"}
	require.Equal(t, "christmas", b.activeHeroEvent(time.Date(2027, 1, 1, 16, 59, 59, 0, time.UTC)))
	require.Empty(t, b.activeHeroEvent(time.Date(2027, 1, 1, 17, 0, 0, 0, time.UTC)))

	b.HeroEventUntil = ""
	require.Equal(t, "christmas", b.activeHeroEvent(time.Date(2030, 6, 1, 0, 0, 0, 0, time.UTC)))
}

func TestHeroEventIgnoresUnknownStoredEvent(t *testing.T) {
	require.Empty(t, BrandingSettings{HeroEvent: "birthday"}.activeHeroEvent(time.Now()))
}

func TestPublicHeroFollowsBranding(t *testing.T) {
	s, _ := newBrandingGateway(t)
	require.JSONEq(t, `{"event":""}`, getHero(t, s))

	require.Equal(t, http.StatusOK, postBranding(s, `{"hero_event":"easter"}`).Code)
	require.JSONEq(t, `{"event":"easter"}`, getHero(t, s))

	require.Equal(t, http.StatusOK, postBranding(s, `{"hero_event_until":"2020-01-01"}`).Code)
	require.JSONEq(t, `{"event":""}`, getHero(t, s))

	require.Equal(t, http.StatusOK, postBranding(s, `{"hero_event":"","hero_event_until":""}`).Code)
	require.JSONEq(t, `{"event":""}`, getHero(t, s))
}

func TestUpdateBrandingRejectsBadHeroEvent(t *testing.T) {
	s, _ := newBrandingGateway(t)
	require.Equal(t, http.StatusBadRequest, postBranding(s, `{"hero_event":"birthday"}`).Code)
	require.Equal(t, http.StatusBadRequest, postBranding(s, `{"hero_event_until":"01/01/2027"}`).Code)
	require.Equal(t, http.StatusBadRequest, postBranding(s, `{"hero_event_until":"2027-02-30"}`).Code)
	require.Empty(t, s.loadBrandingSettings(context.Background()).HeroEvent)
}
