package pipeline

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/mydisha/keirouter/backend/internal/core"
	"github.com/mydisha/keirouter/backend/internal/dispatch"
	"github.com/mydisha/keirouter/backend/internal/observ"
	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/transform"
	"github.com/prometheus/client_golang/prometheus/testutil"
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

// A surplus-untrusted or surplus-any: step reaches Surplus exactly like a
// trusted one: the allow-list as the body field provider and the ceiling as
// X-Min-Discount.
func TestSurplusUpstreamRequestCarriesAllowListAndCeiling(t *testing.T) {
	for _, slug := range []string{"surplus-untrusted:glm", "surplus-trusted:glm", "surplus-any:glm"} {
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

// servedByConnector reports a Surplus serving provider in the response headers.
type servedByConnector struct {
	plannerConnector
	served string
}

func (c servedByConnector) Stream(ctx context.Context, _ *core.ChatRequest, _ core.Credentials, _ core.StreamConfig) (<-chan core.StreamChunk, error) {
	core.ObserveResponseHeader(ctx, http.Header{"X-Si-Provider-Family": {c.served}})
	return streamOf(
		core.StreamChunk{Type: core.ChunkText, Delta: "ok"},
		core.StreamChunk{Type: core.ChunkFinish, FinishReason: core.FinishStop},
	), nil
}

func (c servedByConnector) Chat(ctx context.Context, _ *core.ChatRequest, _ core.Credentials) (*core.ChatResponse, error) {
	core.ObserveResponseHeader(ctx, http.Header{"X-Si-Provider-Family": {c.served}})
	return &core.ChatResponse{Model: "glm", FinishReason: core.FinishStop}, nil
}

func TestSurplusUntrustedWarnsWhenServedOutsideAllowList(t *testing.T) {
	cases := []struct {
		name, slug, served string
		warn               bool
	}{
		{"outside", "surplus-untrusted:glm", "zai", true},
		{"inside", "surplus-untrusted:glm", "InferHub", false},
		{"unknown", "surplus-untrusted:glm", "unknown", false},
		{"trusted slug untouched", "surplus-trusted:glm", "zai", false},
		{"any outside", "surplus-any:glm", "blocked-seller", true},
		{"any inside", "surplus-any:glm", "chutes", false},
	}
	for _, tc := range cases {
		for _, stream := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/stream=%v", tc.name, stream), func(t *testing.T) {
				var logs bytes.Buffer
				metrics := observ.New()
				d := newPlannerDispatcherWithConnector(t, servedByConnector{served: tc.served}, "acc-1")
				p := New(Deps{Dispatcher: d, Metrics: metrics, Logger: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))})
				req := &core.ChatRequest{
					Model:    "glm",
					Stream:   stream,
					Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hello"}}}},
					Metadata: core.RequestMetadata{TenantID: store.DefaultTenantID, SourceDialect: core.DialectOpenAI, RequestID: "req-42"},
				}
				opts := Options{Targets: []dispatch.Target{{
					Provider: "openai", Model: "glm", MarketSlug: tc.slug,
					BillUpstreamCost: true, UpstreamCostMult: 1, UpstreamProviders: "chutes,inferhub",
				}}}
				if stream {
					result, err := p.Stream(context.Background(), req, opts)
					require.NoError(t, err)
					for range result.Chunks {
					}
				} else {
					_, _ = p.Chat(context.Background(), req, opts)
				}
				out := logs.String()
				miss := testutil.ToFloat64(metrics.SurplusAllowListMisses.WithLabelValues("glm", strings.ToLower(tc.served)))
				if !tc.warn {
					require.NotContains(t, out, "outside its allow-list")
					require.Zero(t, miss)
					return
				}
				family, _, _ := strings.Cut(tc.slug, ":")
				require.Contains(t, out, family+" served outside its allow-list")
				require.Contains(t, out, "request_id=req-42")
				require.Contains(t, out, "model=glm")
				require.Contains(t, out, "surplus_provider="+tc.served)
				require.Equal(t, 1.0, miss)
			})
		}
	}
}
