package gateway

import (
	"net/http"
	"time"
)

// heroEvents are the events the frontend has a scene for
// (frontend/src/lib/tk/heroEvents.ts).
var heroEvents = map[string]bool{
	"christmas":      true,
	"lunar-new-year": true,
	"valentine":      true,
	"ramadan":        true,
	"eid":            true,
	"easter":         true,
	"halloween":      true,
}

var wib = time.FixedZone("WIB", 7*60*60)

// activeHeroEvent returns the event to show at now, or "" when there is none or
// its last day has passed.
func (b BrandingSettings) activeHeroEvent(now time.Time) string {
	if !heroEvents[b.HeroEvent] {
		return ""
	}
	// Dates in this format sort as text.
	if b.HeroEventUntil != "" && now.In(wib).Format(time.DateOnly) > b.HeroEventUntil {
		return ""
	}
	return b.HeroEvent
}

// publicHero returns the event the public heroes show now. It is separate from
// the branding endpoint, whose inline logo can be large.
func (s *Server) publicHero(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{
		"event": s.loadBrandingSettings(r.Context()).activeHeroEvent(time.Now()),
	})
}
