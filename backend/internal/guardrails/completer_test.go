package guardrails_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/core"
	"github.com/mydisha/keirouter/backend/internal/guardrails"
)

// A token key's judge calls must draw on the requester's family balance; the
// legacy per-key token budget that used to catch them no longer exists.
func TestJudgeMetadataCarriesTokenBalance(t *testing.T) {
	meta := core.RequestMetadata{
		APIKeyID: "k", TenantID: "t", ProjectID: "p", RequestID: "r",
		TokenBalanceID: "bal-1", TokenMetered: true, ChainID: "chain-x",
	}
	out := guardrails.JudgeMetadata(meta, "injection")
	require.Equal(t, "bal-1", out.TokenBalanceID)
	require.False(t, out.TokenMetered, "the judge is never capped or refused by the token guard")
	require.Equal(t, "k", out.APIKeyID)
	require.Equal(t, "r-guardrails-injection", out.RequestID)
	require.Empty(t, out.ChainID)
}
