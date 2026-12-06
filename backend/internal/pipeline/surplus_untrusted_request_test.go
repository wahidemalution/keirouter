package pipeline

import (
	"context"
	"sync"
	"testing"

	"github.com/mydisha/keirouter/backend/internal/core"
	"github.com/mydisha/keirouter/backend/internal/dispatch"
	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/transform"
	"github.com/stretchr/testify/require"
)

// capturingConnector records the request and credentials of each attempt.
type capturingConnector struct {
	plannerConnector
	mu    sync.Mutex
	reqs  []*core.ChatRequest
	creds []core.Credentials
}

func (c *capturingConnector) Stream(_ context.Context, req *core.ChatRequest, creds core.Credentials, _ core.StreamConfig) (<-chan core.StreamChunk, error) {
	c.mu.Lock()
	c.reqs = append(c.reqs, req)
	c.creds = append(c.creds, creds)
	c.mu.Unlock()
	return streamOf(
		core.StreamChunk{Type: core.ChunkText, Delta: "ok"},
		core.StreamChunk{Type: core.ChunkFinish, FinishReason: core.FinishStop},
	), nil
}

// A surplus-untrusted step reaches Surplus exactly like a trusted one: the
// allow-list as the body field provider and the ceiling as X-Min-Discount.
func TestSurplusUpstreamRequestCarriesAllowListAndCeiling(t *testing.T) {
	for _, slug := range []string{"surplus-untrusted:glm", "surplus-trusted:glm"} {
		t.Run(slug, func(t *testing.T) {
			conn := &capturingConnector{}
			d := newPlannerDispatcherWithConnector(t, conn, "acc-1")
			p := New(Deps{Dispatcher: d})
			req := &core.ChatRequest{
				Model:    "glm",
				Stream:   true,
				Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hello"}}}},
				Metadata: core.RequestMetadata{TenantID: store.DefaultTenantID, SourceDialect: core.DialectOpenAI},
			}
			result, err := p.Stream(context.Background(), req, Options{Targets: []dispatch.Target{{
				Provider: "openai", Model: "glm", MarketSlug: slug,
				BillUpstreamCost: true, UpstreamCostMult: 1.1, MinDiscountPct: 48,
				UpstreamProviders: "chutes,inferhub",
			}}})
			require.NoError(t, err)
			for range result.Chunks {
			}
			require.Len(t, conn.reqs, 1)
			require.Equal(t, []string{"chutes", "inferhub"}, conn.reqs[0].UpstreamProviders)
			require.True(t, conn.reqs[0].UpstreamUsage, "Surplus must be asked for usage so buyer_cost_micro arrives")
			require.Equal(t, "48", conn.creds[0].Headers["X-Min-Discount"])
			body, err := transform.OpenAICodec{}.RenderRequestForProvider(conn.reqs[0], "openai")
			require.NoError(t, err)
			require.Contains(t, string(body), `"provider":["chutes","inferhub"]`)
		})
	}
}
