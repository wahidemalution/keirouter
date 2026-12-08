package store

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestManagementKeysCRUD(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	seedKeyAndUser(t, db, "sub-m", "payg-m", "mk-1", "mk-2")
	seedKeyAndUser(t, db, "sub-o", "payg-o", "mk-o")

	create := func(k ManagementKey) error {
		tx := mustTx(t, db)
		if err := db.ManagementKeys().CreateOnTx(ctx, tx, k); err != nil {
			require.NoError(t, tx.Rollback())
			return err
		}
		return tx.Commit()
	}
	require.NoError(t, create(ManagementKey{KeyID: "mk-1", GoogleSub: "sub-m", Name: "ci", CreatedAt: now}))
	require.NoError(t, create(ManagementKey{KeyID: "mk-2", GoogleSub: "sub-m", Name: "bot", CreatedAt: now.Add(time.Second)}))
	require.NoError(t, create(ManagementKey{KeyID: "mk-o", GoogleSub: "sub-o", CreatedAt: now}))
	require.ErrorIs(t, create(ManagementKey{KeyID: "mk-1", GoogleSub: "sub-m", CreatedAt: now}), ErrAlreadyExists)

	got, err := db.ManagementKeys().Get(ctx, "mk-1")
	require.NoError(t, err)
	require.Equal(t, ManagementKey{KeyID: "mk-1", GoogleSub: "sub-m", Name: "ci", CreatedAt: now}, ManagementKey{
		KeyID: got.KeyID, GoogleSub: got.GoogleSub, Name: got.Name, CreatedAt: got.CreatedAt.UTC()})
	_, err = db.ManagementKeys().Get(ctx, "nope")
	require.ErrorIs(t, err, ErrNotFound)

	list, err := db.ManagementKeys().ListBySub(ctx, "sub-m")
	require.NoError(t, err)
	require.Len(t, list, 2)
	require.Equal(t, "mk-1", list[0].KeyID)
	require.Equal(t, "mk-2", list[1].KeyID)

	tx := mustTx(t, db)
	n, err := db.ManagementKeys().CountBySubOnTx(ctx, tx, "sub-m")
	require.NoError(t, err)
	require.Equal(t, 2, n)
	require.NoError(t, tx.Commit())

	require.NoError(t, db.ManagementKeys().Delete(ctx, "mk-1"))
	require.ErrorIs(t, db.ManagementKeys().Delete(ctx, "mk-1"), ErrNotFound)
	list, err = db.ManagementKeys().ListBySub(ctx, "sub-m")
	require.NoError(t, err)
	require.Len(t, list, 1)

	// Deleting the api key or the portal user removes the management key.
	require.NoError(t, db.APIKeys().Delete(ctx, "mk-2"))
	_, err = db.ManagementKeys().Get(ctx, "mk-2")
	require.ErrorIs(t, err, ErrNotFound)
	require.NoError(t, db.PortalUsers().Delete(ctx, "sub-o"))
	_, err = db.ManagementKeys().Get(ctx, "mk-o")
	require.ErrorIs(t, err, ErrNotFound)
}
