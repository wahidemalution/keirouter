package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/stretchr/testify/require"
)

// The Portal users list is paged on the server and can be searched, so the
// admin page never builds a view for every user at once.
func TestPortalUsersListPagedAndSearchable(t *testing.T) {
	s, _, _ := hostingTestServer(t)
	ctx := t.Context()
	for i := range 30 {
		id := fmt.Sprintf("pg-%02d", i)
		require.NoError(t, s.db.APIKeys().Create(ctx, store.APIKey{
			ID: "key-" + id, TenantID: adminTenant, Name: id,
			KeyHash: "h-" + id, LookupHash: "l-" + id, Display: "d", CreatedAt: time.Now(),
		}))
		require.NoError(t, s.db.PortalUsers().Upsert(ctx, store.PortalUser{
			GoogleSub: "sub-" + id, Email: id + "@paging.test", KeyID: "key-" + id,
		}))
	}

	type resp struct {
		Users []struct {
			GoogleSub string `json:"google_sub"`
		} `json:"users"`
		Total int `json:"total"`
		Page  int `json:"page"`
		Limit int `json:"limit"`
	}
	get := func(target string) resp {
		rec := httptest.NewRecorder()
		s.adminListPortalUsers(rec, httptest.NewRequest(http.MethodGet, target, nil))
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var out resp
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		return out
	}

	// Default: 25 per page; the fixture user "gsub" makes 31 in total.
	first := get("/api/portal-users")
	require.Equal(t, 31, first.Total)
	require.Len(t, first.Users, 25)
	require.Equal(t, 1, first.Page)

	second := get("/api/portal-users?page=2")
	require.Len(t, second.Users, 6)
	seen := map[string]bool{}
	for _, u := range append(first.Users, second.Users...) {
		require.False(t, seen[u.GoogleSub], "duplicate across pages: %s", u.GoogleSub)
		seen[u.GoogleSub] = true
	}

	// The limit is capped at 100.
	require.Equal(t, 100, get("/api/portal-users?limit=5000").Limit)

	found := get("/api/portal-users?q=PG-07%40PAGING")
	require.Equal(t, 1, found.Total)
	require.Equal(t, "sub-pg-07", found.Users[0].GoogleSub)

	require.Equal(t, 30, get("/api/portal-users?q=paging.test&limit=100").Total)
	require.Empty(t, get("/api/portal-users?q=nobody").Users)
}
