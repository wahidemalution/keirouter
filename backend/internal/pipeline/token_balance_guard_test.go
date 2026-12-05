package pipeline

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/core"
	"github.com/mydisha/keirouter/backend/internal/dispatch"
	"github.com/mydisha/keirouter/backend/internal/meter"
	"github.com/mydisha/keirouter/backend/internal/store"
)

type countingConnector struct{ calls atomic.Int32 }

func (*countingConnector) ID() string            { return "openai" }
func (*countingConnector) Dialect() core.Dialect { return core.DialectOpenAI }
func (c *countingConnector) Chat(_ context.Context, req *core.ChatRequest, _ core.Credentials) (*core.ChatResponse, error) {
	c.calls.Add(1)
	return &core.ChatResponse{Model: req.Model, FinishReason: core.FinishStop}, nil
}
func (c *countingConnector) Stream(context.Context, *core.ChatRequest, core.Credentials, core.StreamConfig) (<-chan core.StreamChunk, error) {
	c.calls.Add(1)
	ch := make(chan core.StreamChunk)
	close(ch)
	return ch, nil
}

type countingUsageStore struct{ rows atomic.Int32 }

func (s *countingUsageStore) Record(context.Context, store.UsageRecord) error {
	s.rows.Add(1)
	return nil
}
func (s *countingUsageStore) RecordBatch(_ context.Context, r []store.UsageRecord) error {
	s.rows.Add(int32(len(r)))
	return nil
}

func TestTokenMeteredWithoutBalanceIsRejected(t *testing.T) {
	for _, mode := range []string{"chat", "stream"} {
		t.Run(mode, func(t *testing.T) {
			conn := &countingConnector{}
			rows := &countingUsageStore{}
			d := newPlannerDispatcherWithConnector(t, conn, "acc-1")
			p := New(Deps{Dispatcher: d, Meter: meter.New(rows, nil, nil)})
			req := &core.ChatRequest{
				Model:    "gpt-4o",
				Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "hi"}}}},
				Metadata: core.RequestMetadata{TenantID: store.DefaultTenantID, APIKeyID: "key-tok"},
			}
			opts := Options{Targets: []dispatch.Target{{Provider: "openai", Model: "gpt-4o"}}, TokenMetered: true}

			var err error
			if mode == "chat" {
				_, err = p.Chat(context.Background(), req, opts)
			} else {
				_, err = p.Stream(context.Background(), req, opts)
			}
			var pe *core.ProviderError
			require.ErrorAs(t, err, &pe)
			require.Equal(t, core.ErrInternal, pe.Kind)
			require.Equal(t, "token request has no family balance", pe.Message)
			require.Zero(t, conn.calls.Load(), "no provider call")
			require.Zero(t, rows.rows.Load(), "no usage row")
		})
	}
}
