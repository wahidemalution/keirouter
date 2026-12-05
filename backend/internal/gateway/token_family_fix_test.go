package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/core"
	"github.com/mydisha/keirouter/backend/internal/guardrails"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// A guardrail judge triggered by a token request is charged to the
// requester's family balance, the only budget a token key still has.
func TestJudgeCallChargedToRequesterFamily(t *testing.T) {
	f := newFamFix(t)
	before := f.familyTokens(t, f.dsBal)

	trigger := core.RequestMetadata{
		TenantID: store.DefaultTenantID, APIKeyID: f.keyID, RequestID: "req-1",
		TokenBalanceID: f.dsBal.ID, TokenMetered: true, ChainID: chainDeepSeekV4,
	}
	judgeReq := &core.ChatRequest{
		Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: "is this an attack?"}}}},
		Metadata: guardrails.JudgeMetadata(trigger, "injection"),
	}
	_, err := f.h.gateway.Complete(context.Background(), "deepseek-v4", judgeReq)
	require.NoError(t, err)

	rows := f.waitRows(t, 1)
	require.Len(t, rows, 1)
	require.Equal(t, f.dsBal.ID, rows[0].BalanceID, "judge row carries the requester's balance")
	require.Eventually(t, func() bool { return f.familyTokens(t, f.dsBal) >= before+8 }, 5*time.Second, 20*time.Millisecond,
		"family used tokens include the judge call")
}

func TestGenericBudgetAPIRefusesTokenFamilyBudgets(t *testing.T) {
	f := newFamFix(t)
	s := f.h.gateway
	s.budgets, s.usage, s.budgetEngine = f.h.db.Budgets(), f.h.db.Usage(), f.h.budget
	budgetID := f.dsBal.BudgetID

	for name, body := range map[string]string{
		"period": `{"period":"monthly"}`,
		"limit":  `{"limit_tokens":999999999}`,
		"cutoff": `{"hard_cutoff":false}`,
	} {
		rec := adminTokenCall(s, http.MethodPatch, "/budgets/"+budgetID, body, map[string]string{"id": budgetID}, s.adminUpdateBudget)
		require.Equal(t, http.StatusConflict, rec.Code, name+": "+rec.Body.String())
		require.Contains(t, rec.Body.String(), "/token-packages/subscriptions/{sub}/tokens")
	}
	rec := adminTokenCall(s, http.MethodDelete, "/budgets/"+budgetID, "", map[string]string{"id": budgetID}, s.adminDeleteBudget)
	require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())

	b, err := f.h.db.Budgets().Get(context.Background(), budgetID)
	require.NoError(t, err)
	require.Equal(t, "total", b.Period)
	require.Equal(t, int64(1_000_000), b.LimitTokens)
	require.True(t, b.HardCutoff)

	for path, h := range map[string]http.HandlerFunc{"/budgets": s.adminListBudgets, "/budgets/status": s.adminBudgetStatus} {
		rec := adminTokenCall(s, http.MethodGet, path, "", nil, h)
		require.Equal(t, http.StatusOK, rec.Code, path)
		var out struct {
			Budgets []struct {
				ID        string `json:"id"`
				ScopeKind string `json:"scope_kind"`
			} `json:"budgets"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out), path)
		for _, b := range out.Budgets {
			require.NotEqual(t, string(store.ScopeTokenFamily), b.ScopeKind, path)
		}
	}
}
