package pipeline

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/cache"
	"github.com/mydisha/keirouter/backend/internal/core"
	"github.com/mydisha/keirouter/backend/internal/dispatch"
	"github.com/mydisha/keirouter/backend/internal/meter"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// The response cache keys on the prompt only, so a token request could be
// served another family's cached reply and charged to its own balance.
func TestTokenMeteredSkipsResponseCache(t *testing.T) {
	conn := &countingConnector{}
	rows := &countingUsageStore{}
	d := newPlannerDispatcherWithConnector(t, conn, "acc-1")
	mem := cache.NewMemoryStore(0, 0)
	c := cache.New(cache.Config{Enabled: true, SimilarityThreshold: 0.99}, mem)
	emb := cache.NewHashEmbedder(64)
	p := New(Deps{Dispatcher: d, Meter: meter.New(rows, nil, nil), Cache: c, Embedder: emb})

	newReq := func() *core.ChatRequest {
		return &core.ChatRequest{
			Model:    "gpt-4o",
			Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi there"}}}},
			Metadata: core.RequestMetadata{TenantID: store.DefaultTenantID, APIKeyID: "key-tok", TokenBalanceID: "bal-1"},
		}
	}
	vec, err := emb.Embed(context.Background(), cache.PromptText(newReq()))
	require.NoError(t, err)
	require.NoError(t, c.Store(context.Background(), vec, &core.ChatResponse{
		Model: "claude-other", FinishReason: core.FinishStop,
		Message: core.Message{Role: core.RoleAssistant, Content: []core.ContentPart{{Type: core.PartText, Text: "cached"}}},
	}))
	require.Equal(t, 1, mem.Len())

	opts := Options{Targets: []dispatch.Target{{Provider: "openai", Model: "gpt-4o"}}, TokenMetered: true}
	res, err := p.Chat(context.Background(), newReq(), opts)
	require.NoError(t, err)
	require.False(t, res.CacheHit, "token request must not be served from the cache")
	require.Equal(t, int32(1), conn.calls.Load(), "token request reaches the upstream")
	require.Equal(t, 1, mem.Len(), "token reply is not stored in the cache")

	fresh := newReq()
	fresh.Messages[0].Content[0].Text = "a prompt nobody cached"
	_, err = p.Chat(context.Background(), fresh, opts)
	require.NoError(t, err)
	require.Equal(t, 1, mem.Len(), "token reply is not stored in the cache")
}
