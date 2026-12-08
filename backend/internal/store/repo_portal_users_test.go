package store

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPortalUserRepo_BindAndGet(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	key := APIKey{
		ID: "key-1", TenantID: DefaultTenantID, Name: "k",
		KeyHash: "h", LookupHash: "l", Display: "d", CreatedAt: time.Now(),
	}
	require.NoError(t, db.APIKeys().Create(ctx, key))

	pu := PortalUser{GoogleSub: "sub-1", Email: "a@example.com", KeyID: "key-1",
		CreatedAt: time.Now(), UpdatedAt: time.Now()}
	require.NoError(t, db.PortalUsers().Upsert(ctx, pu))

	got, err := db.PortalUsers().GetBySub(ctx, "sub-1")
	require.NoError(t, err)
	require.Equal(t, "key-1", got.KeyID)
	require.Equal(t, "a@example.com", got.Email)

	byKey, err := db.PortalUsers().GetByKey(ctx, "key-1")
	require.NoError(t, err)
	require.Equal(t, "sub-1", byKey.GoogleSub)

	// A second sub cannot claim the same key.
	dup := PortalUser{GoogleSub: "sub-2", Email: "b@example.com", KeyID: "key-1",
		CreatedAt: time.Now(), UpdatedAt: time.Now()}
	require.ErrorIs(t, db.PortalUsers().Upsert(ctx, dup), ErrAlreadyExists)

	// Delete revokes the binding.
	require.NoError(t, db.PortalUsers().Delete(ctx, "sub-1"))
	_, err = db.PortalUsers().GetBySub(ctx, "sub-1")
	require.ErrorIs(t, err, ErrNotFound)
}

func TestPortalUserRepo_ListAndPlan(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	key := APIKey{
		ID: "key-9", TenantID: DefaultTenantID, Name: "k",
		KeyHash: "h", LookupHash: "l", Display: "d", CreatedAt: time.Now(),
	}
	require.NoError(t, db.APIKeys().Create(ctx, key))
	require.NoError(t, db.PortalUsers().Upsert(ctx, PortalUser{
		GoogleSub: "sub-9", Email: "u@example.com", KeyID: "key-9", PlanID: "free",
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}))

	got, err := db.PortalUsers().GetBySub(ctx, "sub-9")
	require.NoError(t, err)
	require.Equal(t, "free", got.PlanID)

	all, err := db.PortalUsers().List(ctx)
	require.NoError(t, err)
	require.Len(t, all, 1)

	require.NoError(t, db.PortalUsers().SetPlanID(ctx, "sub-9", "pro"))
	got, _ = db.PortalUsers().GetBySub(ctx, "sub-9")
	require.Equal(t, "pro", got.PlanID)

	require.ErrorIs(t, db.PortalUsers().SetPlanID(ctx, "missing", "pro"), ErrNotFound)
}

func TestPortalUserRepo_Search(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	for i, email := range []string{"Alice@Example.com", "bob@example.com", "carol_x@test.io", "dave%@test.io", "erin@test.io"} {
		id := string(rune('a' + i))
		require.NoError(t, db.APIKeys().Create(ctx, APIKey{
			ID: "key-" + id, TenantID: DefaultTenantID, Name: "k",
			KeyHash: "h" + id, LookupHash: "l" + id, Display: "d", CreatedAt: time.Now(),
		}))
		require.NoError(t, db.PortalUsers().Upsert(ctx, PortalUser{
			GoogleSub: "sub-" + id, Email: email, KeyID: "key-" + id,
		}))
	}

	all, total, err := db.PortalUsers().Search(ctx, "", 2, 0)
	require.NoError(t, err)
	require.Equal(t, 5, total)
	require.Len(t, all, 2)

	last, total, err := db.PortalUsers().Search(ctx, "", 2, 4)
	require.NoError(t, err)
	require.Equal(t, 5, total)
	require.Len(t, last, 1)

	// Case-insensitive match on email.
	got, total, err := db.PortalUsers().Search(ctx, "alice", 25, 0)
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Equal(t, "sub-a", got[0].GoogleSub)

	// Match on Google subject and key id.
	_, total, err = db.PortalUsers().Search(ctx, "SUB-B", 25, 0)
	require.NoError(t, err)
	require.Equal(t, 1, total)
	_, total, err = db.PortalUsers().Search(ctx, "key-e", 25, 0)
	require.NoError(t, err)
	require.Equal(t, 1, total)

	// LIKE wildcards in the query are literal.
	got, total, err = db.PortalUsers().Search(ctx, "_x", 25, 0)
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Equal(t, "sub-c", got[0].GoogleSub)
	_, total, err = db.PortalUsers().Search(ctx, "%", 25, 0)
	require.NoError(t, err)
	require.Equal(t, 1, total)

	none, total, err := db.PortalUsers().Search(ctx, "nobody", 25, 0)
	require.NoError(t, err)
	require.Zero(t, total)
	require.Empty(t, none)
}
