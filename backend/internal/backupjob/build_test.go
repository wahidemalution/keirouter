package backupjob

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/config"
	"github.com/mydisha/keirouter/backend/internal/crypto"
	"github.com/mydisha/keirouter/backend/internal/store"
)

func newDB(t *testing.T) *store.DB {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", DSN: ":memory:"}, t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	require.NoError(t, db.Migrate(ctx))
	require.NoError(t, db.Tenants().EnsureDefault(ctx))
	return db
}

func newSealer(t *testing.T) *crypto.Sealer {
	t.Helper()
	key, err := crypto.GenerateMasterKey()
	require.NoError(t, err)
	s, err := crypto.NewSealer(key)
	require.NoError(t, err)
	return s
}

func TestBuildEncryptsSecretsAndRestoresUnderAnotherKey(t *testing.T) {
	ctx := context.Background()
	db, sealer := newDB(t), newSealer(t)
	sec, err := sealer.SealString("plain-secret-42")
	require.NoError(t, err)
	raw, _ := json.Marshal(map[string]any{"token": sec})
	require.NoError(t, db.Settings().Set(ctx, "test.sealed", string(raw)))

	var buf bytes.Buffer
	n, err := Build(ctx, db, sealer, "long-enough-pass", &buf)
	require.NoError(t, err)
	require.Positive(t, n)
	require.NotContains(t, buf.String(), "plain-secret-42")

	b, err := store.DecodeBackup(&buf)
	require.NoError(t, err)
	other := newSealer(t)
	require.ErrorIs(t, PrepareRestore(&b, other, "wrong-passphrase"), ErrWrongPassphrase)
	require.NoError(t, PrepareRestore(&b, other, "long-enough-pass"))

	dst := newDB(t)
	_, err = dst.RestoreBackup(ctx, b)
	require.NoError(t, err)
	got, err := dst.Settings().Get(ctx, "test.sealed")
	require.NoError(t, err)
	var doc struct {
		Token crypto.Sealed `json:"token"`
	}
	require.NoError(t, json.Unmarshal([]byte(got), &doc))
	plain, err := other.OpenString(doc.Token)
	require.NoError(t, err)
	require.Equal(t, "plain-secret-42", plain)
}

func TestBuildRejectsShortPassphrase(t *testing.T) {
	_, err := Build(context.Background(), newDB(t), newSealer(t), "short", &bytes.Buffer{})
	require.Error(t, err)
	require.False(t, errors.Is(err, ErrWrongPassphrase))
}

// A token key's sealed plaintext copy is re-sealed under the restoring
// master key, so the owner can still reveal it after a restore.
func TestBuildResealsTokenKeyCopies(t *testing.T) {
	ctx := context.Background()
	db, sealer := newDB(t), newSealer(t)
	now := time.Now()
	for _, id := range []string{"payg-1", "tok-1"} {
		require.NoError(t, db.APIKeys().Create(ctx, store.APIKey{
			ID: id, TenantID: store.DefaultTenantID, Name: id, KeyHash: "h-" + id, LookupHash: "l-" + id,
			Display: id, CreatedAt: now,
		}))
	}
	require.NoError(t, db.PortalUsers().Upsert(ctx, store.PortalUser{
		GoogleSub: "sub-1", Email: "a@example.com", KeyID: "payg-1", CreatedAt: now, UpdatedAt: now,
	}))
	sealed, err := sealer.SealString("sk-token-plain-77")
	require.NoError(t, err)
	tx, err := db.SQL().BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, db.TokenKeys().CreateOnTx(ctx, tx, store.TokenKey{
		KeyID: "tok-1", GoogleSub: "sub-1", Name: "k", SealedKey: sealed,
		ExpiresAt: now.Add(time.Hour), CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, tx.Commit())

	var buf bytes.Buffer
	_, err = Build(ctx, db, sealer, "long-enough-pass", &buf)
	require.NoError(t, err)
	b, err := store.DecodeBackup(&buf)
	require.NoError(t, err)
	other := newSealer(t)
	require.NoError(t, PrepareRestore(&b, other, "long-enough-pass"))
	dst := newDB(t)
	_, err = dst.RestoreBackup(ctx, b)
	require.NoError(t, err)

	got, err := dst.TokenKeys().Get(ctx, "tok-1")
	require.NoError(t, err)
	plain, err := other.OpenString(got.SealedKey)
	require.NoError(t, err)
	require.Equal(t, "sk-token-plain-77", plain)
}
