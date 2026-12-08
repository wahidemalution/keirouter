package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/core"
	"github.com/mydisha/keirouter/backend/internal/dispatch"
	"github.com/mydisha/keirouter/backend/internal/store"
	"github.com/mydisha/keirouter/backend/internal/tokenpkg"
	"github.com/mydisha/keirouter/backend/internal/vault"
)

// famUpstream is one fake upstream serving several accounts, each under its
// own path prefix (base_url = upstream/<account>). It counts calls per
// account and model and fails the accounts marked failing.
type famUpstream struct {
	mu    sync.Mutex
	calls map[string]int // "<account>|<model>"
	fail  map[string]bool
	// hold, when set, blocks every call until it is closed.
	hold chan struct{}
}

func newFamUpstream() *famUpstream {
	return &famUpstream{calls: map[string]int{}, fail: map[string]bool{}}
}

func (u *famUpstream) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		account := "root"
		path := strings.TrimPrefix(r.URL.Path, "/")
		if before, _, ok := strings.Cut(path, "/"); ok && before != "chat" {
			account = before
		}
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		_ = json.Unmarshal(raw, &body)
		u.mu.Lock()
		u.calls[account+"|"+body.Model]++
		failing := u.fail[account]
		hold := u.hold
		u.mu.Unlock()
		if hold != nil {
			select {
			case <-hold:
			case <-time.After(5 * time.Second):
			}
		}
		if failing {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprint(w, `{"error":{"message":"upstream down","type":"server_error"}}`)
			return
		}
		if body.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: {\"id\":\"s1\",\"object\":\"chat.completion.chunk\",\"model\":%q,\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hello\"},\"finish_reason\":null}]}\n\n", body.Model)
			fmt.Fprintf(w, "data: {\"id\":\"s1\",\"object\":\"chat.completion.chunk\",\"model\":%q,\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":3,\"total_tokens\":8}}\n\n", body.Model)
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"up1","model":%q,"choices":[{"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":3,"total_tokens":8}}`, body.Model)
	}
}

func (u *famUpstream) setFail(account string, fail bool) {
	u.mu.Lock()
	u.fail[account] = fail
	u.mu.Unlock()
}

// count returns the calls account received, for every model when model is "".
func (u *famUpstream) count(account, model string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	n := 0
	for k, v := range u.calls {
		acc, m, _ := strings.Cut(k, "|")
		if acc == account && (model == "" || m == model) {
			n += v
		}
	}
	return n
}

func (u *famUpstream) total() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	n := 0
	for _, v := range u.calls {
		n += v
	}
	return n
}

const (
	famSub          = "sub-fam"
	famDeepSeek     = "fam-deepseek"
	chainOpus       = "chain-claude-opus"
	chainSonnet     = "chain-claude-sonnet"
	chainDeepSeekV4 = "chain-deepseek-v4"
)

// famFix is a gateway with user famSub holding a Claude balance (chains
// claude-opus and claude-sonnet) and a DeepSeek balance (chain deepseek-v4).
//
// Accounts: acc1 (openai), acc2 (deepseek), accfb (groq). claude-opus routes
// {openai, opus-5.5, acc1}, then {deepseek, opus-5.5, any account}, then the
// chain fallback {groq, fb-1}.
type famFix struct {
	h                    *e2eHarness
	up                   *famUpstream
	tokenKey, keyID      string
	claudeBal, dsBal     store.TokenFamilyBalance
	claudeChains, dsList []store.TokenFamilyChain
}

func addFamAccount(t *testing.T, h *e2eHarness, id, provider string) {
	t.Helper()
	now := time.Now()
	acc := store.Account{
		ID: id, TenantID: store.DefaultTenantID, Provider: provider, Label: id,
		AuthKind: store.AuthAPIKey, Priority: 10, CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, h.vault.Seal(&acc, vault.NewSecret{
		APIKey: "sk-" + id, Metadata: map[string]string{"base_url": h.upstream.URL + "/" + id},
	}))
	require.NoError(t, h.db.Accounts().Create(context.Background(), acc))
}

// grantFamilyBalance gives the token key keyID of sub a balance in familyID:
// a token_family budget of limit tokens and an expiry, stored as fulfilment
// stores them.
func grantFamilyBalance(t *testing.T, db *store.DB, sub, keyID, familyID string, limit int64, expires time.Time) store.TokenFamilyBalance {
	t.Helper()
	ctx := context.Background()
	now := time.Now()
	bal := store.TokenFamilyBalance{
		ID: "bal-" + sub + "-" + familyID, GoogleSub: sub, KeyID: keyID, FamilyID: familyID,
		BudgetID: "bud-bal-" + sub + "-" + familyID, ExpiresAt: expires, CreatedAt: now, UpdatedAt: now,
	}
	tx, err := db.SQL().BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, db.Budgets().CreateOnTx(ctx, tx, store.Budget{
		ID: bal.BudgetID, TenantID: store.DefaultTenantID, ScopeKind: store.ScopeTokenFamily, ScopeID: bal.ID,
		LimitTokens: limit, Period: "total", AlertPct: 80, HardCutoff: true, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, db.TokenFamilyBalances().CreateOnTx(ctx, tx, bal))
	require.NoError(t, tx.Commit())
	return bal
}

// createTokenKey issues a token-plan key for sub with a token_keys row that
// expires at expires.
func createTokenKey(t *testing.T, s *Server, sub string, expires time.Time) (string, string) {
	t.Helper()
	ctx := context.Background()
	now := time.Now()
	issued, err := s.identity.Generate(store.DefaultTenantID, "", "token:"+sub)
	require.NoError(t, err)
	issued.Record.PlanID = tokenpkg.DefaultPlanID
	require.NoError(t, s.identity.Keys().Create(ctx, issued.Record))
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, s.db.TokenKeys().CreateOnTx(ctx, tx, store.TokenKey{
		GoogleSub: sub, KeyID: issued.Record.ID, ExpiresAt: expires, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, tx.Commit())
	return issued.Plaintext, issued.Record.ID
}

func newFamFix(t *testing.T) *famFix {
	t.Helper()
	up := newFamUpstream()
	h := newE2E(t, up.handler())
	ctx := context.Background()
	now := time.Now()
	addFamAccount(t, h, "acc1", "openai")
	addFamAccount(t, h, "acc2", "deepseek")
	addFamAccount(t, h, "accfb", "groq")

	chains := []store.Chain{
		{ID: chainOpus, Name: "claude-opus", Steps: []store.ChainStep{
			{ID: "opus-s1", Position: 0, Provider: "openai", Model: "opus-5.5", AccountID: "acc1"},
			{ID: "opus-s2", Position: 1, Provider: "deepseek", Model: "opus-5.5"},
		}, FallbackProvider: "groq", FallbackModel: "fb-1", FallbackInputPerM: 1, FallbackOutputPerM: 2},
		{ID: chainSonnet, Name: "claude-sonnet", Steps: []store.ChainStep{
			{ID: "sonnet-s1", Position: 0, Provider: "openai", Model: "sonnet-5", AccountID: "acc1"},
		}},
		{ID: chainDeepSeekV4, Name: "deepseek-v4", Steps: []store.ChainStep{
			{ID: "ds-s1", Position: 0, Provider: "deepseek", Model: "deepseek-v4"},
		}},
	}
	for _, c := range chains {
		c.TenantID, c.Strategy, c.CreatedAt, c.UpdatedAt = store.DefaultTenantID, "fallback", now, now
		require.NoError(t, h.gateway.chains.Create(ctx, c))
	}

	f := &famFix{
		h: h, up: up,
		claudeChains: []store.TokenFamilyChain{{ChainID: chainOpus}, {ChainID: chainSonnet}},
		dsList:       []store.TokenFamilyChain{{ChainID: chainDeepSeekV4}},
	}
	require.NoError(t, h.db.TokenFamilies().Create(ctx, store.TokenFamily{
		ID: famClaude, Name: "Claude", Enabled: true, Sort: 1, Chains: f.claudeChains, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, h.db.TokenFamilies().Create(ctx, store.TokenFamily{
		ID: famDeepSeek, Name: "DeepSeek", Enabled: true, Sort: 2, Chains: f.dsList, CreatedAt: now, UpdatedAt: now,
	}))
	payg, err := h.gateway.identity.Authenticate(ctx, h.apiKey)
	require.NoError(t, err)
	require.NoError(t, h.db.PortalUsers().Upsert(ctx, store.PortalUser{
		GoogleSub: famSub, Email: "fam@example.com", KeyID: payg.ID, CreatedAt: now, UpdatedAt: now,
	}))
	f.tokenKey, f.keyID = createTokenKey(t, h.gateway, famSub, now.Add(24*time.Hour))
	f.claudeBal = grantFamilyBalance(t, h.db, famSub, f.keyID, famClaude, 1_000_000, now.Add(24*time.Hour))
	f.dsBal = grantFamilyBalance(t, h.db, famSub, f.keyID, famDeepSeek, 1_000_000, now.Add(24*time.Hour))
	return f
}

// setClaudeChains rewrites the Claude family's chains as an admin save does.
func (f *famFix) setFamily(t *testing.T, id, name string, enabled bool, chains []store.TokenFamilyChain) {
	t.Helper()
	require.NoError(t, f.h.db.TokenFamilies().Update(context.Background(), store.TokenFamily{
		ID: id, Name: name, Enabled: enabled, Chains: chains, UpdatedAt: time.Now(),
	}))
	f.h.gateway.invalidateAllTokenSubs()
}

// lockOpus locks claude-opus to its acc1 step.
func (f *famFix) lockOpus(t *testing.T, allowFallback bool) {
	t.Helper()
	f.claudeChains[0] = store.TokenFamilyChain{
		ChainID:       chainOpus,
		AllowedSteps:  []store.StepRef{{Provider: "openai", Model: "opus-5.5", AccountID: "acc1"}},
		AllowFallback: allowFallback,
	}
	if allowFallback {
		f.claudeChains[0].AllowedSteps = append(f.claudeChains[0].AllowedSteps,
			store.StepRef{Provider: "groq", Model: "fb-1", Fallback: true})
	}
	f.setFamily(t, famClaude, "Claude", true, f.claudeChains)
}

func famChatBody(model string, stream bool) string {
	b, _ := json.Marshal(map[string]any{
		"model": model, "stream": stream, "max_tokens": 50,
		"messages": []map[string]string{{"role": "user", "content": "hi"}},
	})
	return string(b)
}

func (f *famFix) chat(t *testing.T, model string) (int, string) {
	t.Helper()
	resp := f.h.post(t, "/v1/chat/completions", famChatBody(model, false), f.tokenKey)
	body := readAllString(t, resp)
	return resp.StatusCode, body
}

type famUsageRow struct {
	Provider, Model, ChainID, BalanceID, Status string
}

func usageRowsFor(t *testing.T, db *store.DB, keyID string) []famUsageRow {
	t.Helper()
	rows, err := db.SQL().QueryContext(context.Background(),
		`SELECT provider, model, COALESCE(chain_id, ''), COALESCE(token_balance_id, ''), status
		 FROM usage_records WHERE api_key_id = ? ORDER BY created_at`, keyID)
	require.NoError(t, err)
	defer rows.Close()
	var out []famUsageRow
	for rows.Next() {
		var r famUsageRow
		require.NoError(t, rows.Scan(&r.Provider, &r.Model, &r.ChainID, &r.BalanceID, &r.Status))
		out = append(out, r)
	}
	require.NoError(t, rows.Err())
	return out
}

func (f *famFix) rows(t *testing.T) []famUsageRow { return usageRowsFor(t, f.h.db, f.keyID) }

// waitRows waits until the key has n usage rows.
func (f *famFix) waitRows(t *testing.T, n int) []famUsageRow {
	t.Helper()
	require.Eventually(t, func() bool { return len(f.rows(t)) >= n }, 5*time.Second, 20*time.Millisecond,
		"want %d usage rows", n)
	return f.rows(t)
}

func (f *famFix) familyTokens(t *testing.T, bal store.TokenFamilyBalance) int64 {
	t.Helper()
	_, tokens, err := f.h.db.Usage().SpendAndTokens(context.Background(), store.ScopeTokenFamily, bal.ID, time.Time{})
	require.NoError(t, err)
	return tokens
}

func TestClaudeRequestChargesClaudeOnly(t *testing.T) {
	f := newFamFix(t)
	status, body := f.chat(t, "claude-opus")
	require.Equal(t, http.StatusOK, status, body)
	rows := f.waitRows(t, 1)
	require.Len(t, rows, 1)
	require.Equal(t, f.claudeBal.ID, rows[0].BalanceID)
	require.Equal(t, chainOpus, rows[0].ChainID)
	require.Equal(t, 1, f.up.count("acc1", "opus-5.5"))
	require.Positive(t, f.familyTokens(t, f.claudeBal))
	require.Zero(t, f.familyTokens(t, f.dsBal))
}

func TestExpiredFamilyRejectedOtherWorks(t *testing.T) {
	f := newFamFix(t)
	ctx := context.Background()
	tx, err := f.h.db.SQL().BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, f.h.db.TokenFamilyBalances().SetExpiresOnTx(ctx, tx, f.claudeBal.ID, time.Now().Add(-time.Minute)))
	require.NoError(t, tx.Commit())
	f.h.gateway.invalidateTokenSub(f.keyID)

	for _, model := range []string{"claude-opus", "claude-sonnet"} {
		status, body := f.chat(t, model)
		require.Equal(t, http.StatusForbidden, status, body)
		require.Contains(t, body, `token package for family \"Claude\" is not active; buy a package for it`)
	}
	resp := f.h.post(t, "/v1beta/models/claude-opus:generateContent", `{"contents":[{"parts":[{"text":"hi"}]}]}`, f.tokenKey)
	body := readAllString(t, resp)
	require.Equal(t, http.StatusForbidden, resp.StatusCode, body)
	require.Zero(t, f.up.total(), "a rejected request never reaches a provider")
	require.Empty(t, f.rows(t))

	status, body := f.chat(t, "deepseek-v4")
	require.Equal(t, http.StatusOK, status, body)
	rows := f.waitRows(t, 1)
	require.Equal(t, f.dsBal.ID, rows[0].BalanceID)
}

func TestExhaustedFamilyDoesNotBorrow(t *testing.T) {
	f := newFamFix(t)
	status, body := f.chat(t, "claude-opus")
	require.Equal(t, http.StatusOK, status, body)
	f.waitRows(t, 1)
	spent := f.familyTokens(t, f.claudeBal)
	require.Positive(t, spent)

	ctx := context.Background()
	tx, err := f.h.db.SQL().BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, f.h.db.Budgets().SetTokenLimitOnTx(ctx, tx, f.claudeBal.BudgetID, spent))
	require.NoError(t, tx.Commit())
	f.h.budget.InvalidateBudgetCache()

	calls := f.up.total()
	status, body = f.chat(t, "claude-opus")
	require.Equal(t, http.StatusPaymentRequired, status, body)
	require.Contains(t, body, "token balance for this model family is used up")
	require.Equal(t, calls, f.up.total(), "no provider call")
	require.Zero(t, f.familyTokens(t, f.dsBal), "DeepSeek is never borrowed from")
	require.Equal(t, spent, f.familyTokens(t, f.claudeBal))

	status, body = f.chat(t, "deepseek-v4")
	require.Equal(t, http.StatusOK, status, body)
}

func TestModelNameTricks(t *testing.T) {
	f := newFamFix(t)
	ctx := context.Background()
	now := time.Now()
	require.NoError(t, f.h.db.Aliases().Set(ctx, "my-opus", "openai/opus-5.5"))
	require.NoError(t, f.h.gateway.chains.Create(ctx, store.Chain{
		ID: "chain-lonely", TenantID: store.DefaultTenantID, Name: "lonely", Strategy: "fallback",
		Steps:     []store.ChainStep{{ID: "lonely-s1", Position: 0, Provider: "openai", Model: "opus-5.5", AccountID: "acc1"}},
		CreatedAt: now, UpdatedAt: now,
	}))

	for _, model := range []string{
		"CHAIN:Claude-Opus", "chain:claude-opus ", "Claude-Opus", " claude-opus", "chain: claude-opus",
		"wegoo/claude-opus-5.5", "openai/opus-5.5", "deepseek/opus-5.5", "my-opus", "lonely", "chain:lonely",
		"chain-claude-opus", "chain:chain-claude-opus",
	} {
		t.Run(model, func(t *testing.T) {
			before := len(f.rows(t))
			calls := f.up.total()
			status, body := f.chat(t, model)
			if status == http.StatusOK {
				rows := f.waitRows(t, before+1)
				last := rows[len(rows)-1]
				require.Equal(t, f.claudeBal.ID, last.BalanceID, "%s is charged to Claude", model)
				require.Equal(t, chainOpus, last.ChainID)
				return
			}
			require.GreaterOrEqual(t, status, 400, body)
			require.Equal(t, calls, f.up.total(), "%s reached a provider", model)
			require.Len(t, f.rows(t), before)
		})
	}
	require.Zero(t, f.familyTokens(t, f.dsBal))
	for _, r := range f.rows(t) {
		require.Equal(t, f.claudeBal.ID, r.BalanceID, "every metered row is billed to Claude")
	}
}

func TestChainMovedBetweenFamilies(t *testing.T) {
	f := newFamFix(t)
	status, body := f.chat(t, "claude-sonnet")
	require.Equal(t, http.StatusOK, status, body)
	f.waitRows(t, 1)
	claudeSpent := f.familyTokens(t, f.claudeBal)
	require.Positive(t, claudeSpent)

	f.setFamily(t, famClaude, "Claude", true, []store.TokenFamilyChain{{ChainID: chainOpus}})
	f.setFamily(t, famDeepSeek, "DeepSeek", true, []store.TokenFamilyChain{{ChainID: chainDeepSeekV4}, {ChainID: chainSonnet}})

	status, body = f.chat(t, "claude-sonnet")
	require.Equal(t, http.StatusOK, status, body)
	rows := f.waitRows(t, 2)
	require.Equal(t, f.claudeBal.ID, rows[0].BalanceID)
	require.Equal(t, f.dsBal.ID, rows[1].BalanceID)
	require.Equal(t, claudeSpent, f.familyTokens(t, f.claudeBal), "old rows stay under Claude")
	require.Positive(t, f.familyTokens(t, f.dsBal))
}

func TestStepLockNoJump(t *testing.T) {
	f := newFamFix(t)
	f.lockOpus(t, false)
	f.up.setFail("acc1", true)

	status, body := f.chat(t, "claude-opus")
	require.GreaterOrEqual(t, status, 400, body)
	require.Positive(t, f.up.count("acc1", "opus-5.5"))
	require.Zero(t, f.up.count("acc2", ""), "the unlocked step is never tried")
	require.Zero(t, f.up.count("accfb", ""), "the fallback is never tried")
	require.Zero(t, f.up.count("root", ""))
	for _, r := range f.rows(t) {
		require.NotEqual(t, "deepseek", r.Provider)
		require.NotEqual(t, "groq", r.Provider)
	}
}

// adminPatchChain runs the admin chain update handler.
func adminPatchChain(t *testing.T, s *Server, id, body string) {
	t.Helper()
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", id)
	ctx := context.WithValue(context.Background(), chi.RouteCtxKey, rctx)
	req := httptest.NewRequest(http.MethodPatch, "/chains/"+id, strings.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()
	s.adminUpdateChain(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

func TestStepLockSurvivesChainResave(t *testing.T) {
	f := newFamFix(t)
	f.lockOpus(t, false)
	before, err := f.h.gateway.chains.Get(context.Background(), chainOpus)
	require.NoError(t, err)

	adminPatchChain(t, f.h.gateway, chainOpus, `{"steps":[
		{"provider":"openai","model":"opus-5.5","account_id":"acc1"},
		{"provider":"deepseek","model":"opus-5.5"}]}`)
	after, err := f.h.gateway.chains.Get(context.Background(), chainOpus)
	require.NoError(t, err)
	require.Len(t, after.Steps, 2)
	require.NotEqual(t, before.Steps[0].ID, after.Steps[0].ID, "a re-save gives the steps new ids")

	status, body := f.chat(t, "claude-opus")
	require.Equal(t, http.StatusOK, status, body)
	rows := f.waitRows(t, 1)
	require.Equal(t, f.claudeBal.ID, rows[len(rows)-1].BalanceID)
	require.Equal(t, 1, f.up.count("acc1", "opus-5.5"))

	f.up.setFail("acc1", true)
	status, body = f.chat(t, "claude-opus")
	require.GreaterOrEqual(t, status, 400, body)
	require.Greater(t, f.up.count("acc1", "opus-5.5"), 1, "only the locked step is retried")
	require.Zero(t, f.up.count("acc2", ""), "the unlocked step is never tried")
	require.Zero(t, f.up.count("accfb", ""))
}

func TestFallbackOnlyWhenAllowed(t *testing.T) {
	f := newFamFix(t)
	ctx := context.Background()
	// Stored straight to the key: the family lock decides, not this.
	require.NoError(t, f.h.gateway.identity.Keys().SetModelFinalFallback(ctx, f.keyID, "claude-opus", true))
	f.h.gateway.identity.InvalidateAuthCacheForKey(f.keyID)
	f.lockOpus(t, false)
	f.up.setFail("acc1", true)

	status, body := f.chat(t, "claude-opus")
	require.GreaterOrEqual(t, status, 400, body)
	require.Zero(t, f.up.count("accfb", ""), "fallback off in the lock is never called")

	f.lockOpus(t, true)
	status, body = f.chat(t, "claude-opus")
	require.Equal(t, http.StatusOK, status, body)
	require.Equal(t, 1, f.up.count("accfb", "fb-1"), "the allowed fallback runs after p1 fails")
	require.Zero(t, f.up.count("acc2", ""), "the unlocked step is still never tried")
	rows := f.waitRows(t, 1)
	last := rows[len(rows)-1]
	require.Equal(t, "groq", last.Provider)
	require.Equal(t, f.claudeBal.ID, last.BalanceID)
}

func TestEmptyLockKeepsLegacyBehavior(t *testing.T) {
	steps := []dispatch.Target{
		{Provider: "openai", Model: "opus-5.5", AccountID: "acc1"},
		{Provider: "deepseek", Model: "opus-5.5"},
		{Provider: "groq", Model: "fb-1", ChainFallback: true},
	}
	got, tail := lockTargets(store.TokenFamilyChain{ChainID: chainOpus}, steps, 1)
	require.Equal(t, steps, got)
	require.Equal(t, 1, tail)
	got, tail = lockTargets(store.TokenFamilyChain{ChainID: chainOpus, AllowFallback: false}, steps[:2], 0)
	require.Equal(t, steps[:2], got)
	require.Zero(t, tail)

	f := newFamFix(t)
	f.up.setFail("acc1", true)
	status, body := f.chat(t, "claude-opus")
	require.Equal(t, http.StatusOK, status, body)
	require.Equal(t, 1, f.up.count("acc2", "opus-5.5"), "every step stays available")
	require.Zero(t, f.up.count("accfb", ""), "a token key's fallback follows the key, which is off")
	rows := f.waitRows(t, 1)
	require.Equal(t, f.claudeBal.ID, rows[len(rows)-1].BalanceID)
}

func TestLockTargetsFiltersAndKeepsOrder(t *testing.T) {
	a := dispatch.Target{Provider: "p1", Model: "m", AccountID: "acc1"}
	b := dispatch.Target{Provider: "p2", Model: "m"}
	c := dispatch.Target{Provider: "p3", Model: "m", AccountID: "acc3"}
	fb := dispatch.Target{Provider: "pf", Model: "fb", ChainFallback: true}
	lock := store.TokenFamilyChain{AllowedSteps: []store.StepRef{
		{Provider: "p3", Model: "m", AccountID: "acc3"},
		{Provider: "p1", Model: "m", AccountID: "acc1"},
	}}

	got, tail := lockTargets(lock, []dispatch.Target{c, b, a, fb}, 1)
	require.Equal(t, []dispatch.Target{c, a}, got, "order from resolve is kept, unlocked steps and fallback dropped")
	require.Zero(t, tail)

	// AllowFallback alone does not admit a fallback: its provider and model
	// must be the approved ones.
	lock.AllowFallback = true
	got, tail = lockTargets(lock, []dispatch.Target{a, b, c, fb}, 1)
	require.Equal(t, []dispatch.Target{a, c}, got)
	require.Zero(t, tail)

	lock.AllowedSteps = append(lock.AllowedSteps, store.StepRef{Provider: "pf", Model: "fb", Fallback: true})
	got, tail = lockTargets(lock, []dispatch.Target{a, b, c, fb}, 1)
	require.Equal(t, []dispatch.Target{a, c, fb}, got)
	require.Equal(t, 1, tail)

	// A swapped fallback is not the approved one.
	swapped := dispatch.Target{Provider: "pf", Model: "fb-2", ChainFallback: true}
	got, tail = lockTargets(lock, []dispatch.Target{a, swapped}, 1)
	require.Equal(t, []dispatch.Target{a}, got)
	require.Zero(t, tail)

	// A fallback entry never admits a chain step with the same provider and
	// model, and the fallback switch off drops even the approved fallback.
	got, _ = lockTargets(lock, []dispatch.Target{{Provider: "pf", Model: "fb"}, a}, 0)
	require.Equal(t, []dispatch.Target{a}, got)
	lock.AllowFallback = false
	got, tail = lockTargets(lock, []dispatch.Target{a, fb}, 1)
	require.Equal(t, []dispatch.Target{a}, got)
	require.Zero(t, tail)
	lock.AllowFallback = true

	// With no chain step left, the fallback alone is not a route.
	got, tail = lockTargets(lock, []dispatch.Target{b, fb}, 1)
	require.Empty(t, got)
	require.Zero(t, tail)

	// The account is part of the step: the same provider and model on
	// another account, or on any account, is a different step.
	got, _ = lockTargets(lock, []dispatch.Target{
		{Provider: "p1", Model: "m", AccountID: "acc2"}, {Provider: "p1", Model: "m"},
		{Provider: "P1", Model: "m", AccountID: "acc1"}, {Provider: "p1", Model: "M", AccountID: "acc1"},
	}, 0)
	require.Empty(t, got)

	// A fallback-shaped target is only admitted as the pinned tail.
	got, tail = lockTargets(lock, []dispatch.Target{fb, a}, 0)
	require.Equal(t, []dispatch.Target{a}, got)
	require.Zero(t, tail)

	// A pinned tail that is not a chain fallback is not let through as one.
	got, tail = lockTargets(lock, []dispatch.Target{a, b}, 1)
	require.Equal(t, []dispatch.Target{a}, got)
	require.Zero(t, tail)

	// The input is never modified.
	in := []dispatch.Target{b, a, fb}
	_, _ = lockTargets(lock, in, 1)
	require.Equal(t, []dispatch.Target{b, a, fb}, in)
}

func TestTokenFamilyGateRejections(t *testing.T) {
	f := newFamFix(t)
	s := f.h.gateway
	ctx := context.Background()
	key, err := s.identity.Authenticate(ctx, f.tokenKey)
	require.NoError(t, err)
	targets := []dispatch.Target{{Provider: "openai", Model: "opus-5.5", AccountID: "acc1"}}

	_, _, bal, status, msg := s.tokenFamilyGate(ctx, key, "", "openai/opus-5.5", targets, 0)
	require.Equal(t, http.StatusForbidden, status)
	require.Equal(t, "access denied: this API key is not permitted to use model openai/opus-5.5", msg)
	require.Empty(t, bal)

	_, _, _, status, msg = s.tokenFamilyGate(ctx, key, "chain-unknown", "x", targets, 0)
	require.Equal(t, http.StatusForbidden, status)
	require.Equal(t, "access denied: this API key is not permitted to use model x", msg)

	out, tail, bal, status, _ := s.tokenFamilyGate(ctx, key, chainOpus, "claude-opus", targets, 0)
	require.Zero(t, status)
	require.Equal(t, targets, out)
	require.Zero(t, tail)
	require.Equal(t, f.claudeBal.ID, bal)

	f.lockOpus(t, false)
	_, _, bal, status, msg = s.tokenFamilyGate(ctx, key, chainOpus, "claude-opus",
		[]dispatch.Target{{Provider: "deepseek", Model: "opus-5.5"}}, 0)
	require.Equal(t, http.StatusForbidden, status)
	require.Equal(t, "no allowed provider step is available for this model in your token package", msg)
	require.Empty(t, bal)

	// A family the user holds no balance in is the same as no family.
	now := time.Now()
	require.NoError(t, s.chains.Create(ctx, store.Chain{
		ID: "chain-gpt", TenantID: store.DefaultTenantID, Name: "gpt-x", Strategy: "fallback",
		Steps: []store.ChainStep{{ID: "gpt-s1", Provider: "openai", Model: "gpt-x"}}, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, s.db.TokenFamilies().Create(ctx, store.TokenFamily{
		ID: "fam-gpt", Name: "GPT", Enabled: true, Chains: []store.TokenFamilyChain{{ChainID: "chain-gpt"}},
		CreatedAt: now, UpdatedAt: now,
	}))
	s.invalidateAllTokenSubs()
	_, _, _, status, msg = s.tokenFamilyGate(ctx, key, "chain-gpt", "gpt-x", targets, 0)
	require.Equal(t, http.StatusForbidden, status)
	require.Contains(t, msg, "access denied")
	status, body := f.chat(t, "gpt-x")
	require.Equal(t, http.StatusForbidden, status, body)
	require.Zero(t, f.up.count("root", ""))
}

func TestStreamingAndGeminiStampBalance(t *testing.T) {
	f := newFamFix(t)
	resp := f.h.post(t, "/v1/chat/completions", famChatBody("claude-opus", true), f.tokenKey)
	body := readAllString(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	rows := f.waitRows(t, 1)
	require.Equal(t, f.claudeBal.ID, rows[0].BalanceID)

	resp = f.h.post(t, "/v1beta/models/claude-opus:generateContent", `{"contents":[{"parts":[{"text":"hi"}]}]}`, f.tokenKey)
	body = readAllString(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	resp = f.h.post(t, "/v1beta/models/claude-opus:streamGenerateContent", `{"contents":[{"parts":[{"text":"hi"}]}]}`, f.tokenKey)
	body = readAllString(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	resp = f.h.post(t, "/v1/messages", `{"model":"claude-opus","max_tokens":20,"messages":[{"role":"user","content":"hi"}]}`, f.tokenKey)
	body = readAllString(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	resp = f.h.post(t, "/v1/responses", `{"model":"claude-opus","input":"hi","max_output_tokens":20}`, f.tokenKey)
	body = readAllString(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)

	rows = f.waitRows(t, 5)
	for _, r := range rows {
		require.Equal(t, f.claudeBal.ID, r.BalanceID)
	}
	require.Zero(t, f.familyTokens(t, f.dsBal))

	// count_tokens is answered locally on both dialects.
	calls := f.up.total()
	resp = f.h.post(t, "/v1/messages/count_tokens", `{"model":"claude-opus","messages":[{"role":"user","content":"hi"}]}`, f.tokenKey)
	require.Equal(t, http.StatusOK, resp.StatusCode, readAllString(t, resp))
	resp = f.h.post(t, "/v1beta/models/claude-opus:countTokens", `{"contents":[{"parts":[{"text":"hi"}]}]}`, f.tokenKey)
	require.Equal(t, http.StatusOK, resp.StatusCode, readAllString(t, resp))
	require.Equal(t, calls, f.up.total())
	require.Len(t, f.rows(t), 5)
}

func TestConcurrentNearLimit(t *testing.T) {
	f := newFamFix(t)
	ctx := context.Background()
	tx, err := f.h.db.SQL().BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, f.h.db.Budgets().SetTokenLimitOnTx(ctx, tx, f.claudeBal.BudgetID, 100))
	require.NoError(t, tx.Commit())
	f.h.budget.InvalidateBudgetCache()

	content := strings.Repeat("word ", 50)
	prompt := core.EstimateTokenPackagePromptTokens(&core.ChatRequest{
		Model: "claude-opus", Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: content}}}},
	})
	require.Greater(t, prompt, 50)
	require.Less(t, prompt, 100)
	b, _ := json.Marshal(map[string]any{"model": "claude-opus", "max_tokens": 50,
		"messages": []map[string]string{{"role": "user", "content": content}}})

	hold := make(chan struct{})
	f.up.mu.Lock()
	f.up.hold = hold
	f.up.mu.Unlock()

	var refused atomic.Int32
	var wg sync.WaitGroup
	statuses := make([]int, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp := f.h.post(t, "/v1/chat/completions", string(b), f.tokenKey)
			_ = readAllString(t, resp)
			statuses[i] = resp.StatusCode
			if resp.StatusCode != http.StatusOK {
				refused.Add(1)
			}
		}()
	}
	require.Eventually(t, func() bool { return int(refused.Load())+f.up.total() >= 2 }, 5*time.Second, 10*time.Millisecond)
	close(hold)
	wg.Wait()
	require.Equal(t, 1, f.up.total(), "at most one request dispatches: %v", statuses)
	require.EqualValues(t, 1, refused.Load())
}

func TestDisabledFamilyHolderStillServed(t *testing.T) {
	f := newFamFix(t)
	f.setFamily(t, famClaude, "Claude", false, f.claudeChains)
	status, body := f.chat(t, "claude-opus")
	require.Equal(t, http.StatusOK, status, body)
	rows := f.waitRows(t, 1)
	require.Equal(t, f.claudeBal.ID, rows[0].BalanceID)
}

func TestFamilyPAYGKeyUnaffected(t *testing.T) {
	f := newFamFix(t)
	s := f.h.gateway
	ctx := context.Background()
	payg, err := s.identity.Authenticate(ctx, f.h.apiKey)
	require.NoError(t, err)

	targets := []dispatch.Target{
		{Provider: "deepseek", Model: "opus-5.5"},
		{Provider: "groq", Model: "fb-1", ChainFallback: true},
	}
	f.lockOpus(t, false)
	out, tail, bal, status, msg := s.tokenFamilyGate(ctx, payg, chainOpus, "claude-opus", targets, 1)
	require.Zero(t, status, msg)
	require.Equal(t, targets, out, "the family lock never applies to PAYG")
	require.Equal(t, 1, tail)
	require.Empty(t, bal)

	_, _, bal, status, _ = s.tokenFamilyGate(ctx, payg, "", "openai/opus-5.5", targets[:1], 0)
	require.Zero(t, status)
	require.Empty(t, bal)

	f.up.setFail("acc1", true)
	for _, model := range []string{"claude-opus", "openai/gpt-4o", "lonely-missing"} {
		resp := f.h.post(t, "/v1/chat/completions", famChatBody(model, false), f.h.apiKey)
		body := readAllString(t, resp)
		if model == "lonely-missing" {
			require.NotEqual(t, http.StatusOK, resp.StatusCode, body)
			continue
		}
		require.Equal(t, http.StatusOK, resp.StatusCode, "%s: %s", model, body)
	}
	require.Equal(t, 1, f.up.count("acc2", "opus-5.5"), "PAYG still runs every chain step")
	rows := usageRowsFor(t, f.h.db, payg.ID)
	require.NotEmpty(t, rows)
	for _, r := range rows {
		require.Empty(t, r.BalanceID, "PAYG usage carries no balance")
	}
}

func TestTokenChainWhitelistActiveFamiliesOnly(t *testing.T) {
	f := newFamFix(t)
	s := f.h.gateway
	ctx := context.Background()
	key, err := s.identity.Authenticate(ctx, f.tokenKey)
	require.NoError(t, err)
	allowed, restricted, err := s.tokenChainWhitelist(ctx, key)
	require.NoError(t, err)
	require.True(t, restricted)
	require.Equal(t, map[string]bool{"claude-opus": true, "claude-sonnet": true, "deepseek-v4": true}, allowed)

	tx, err := s.db.SQL().BeginTx(ctx, nil)
	require.NoError(t, err)
	require.NoError(t, s.db.TokenFamilyBalances().SetExpiresOnTx(ctx, tx, f.claudeBal.ID, time.Now().Add(-time.Minute)))
	require.NoError(t, tx.Commit())
	s.invalidateTokenSub(f.keyID)
	allowed, _, err = s.tokenChainWhitelist(ctx, key)
	require.NoError(t, err)
	require.Equal(t, map[string]bool{"deepseek-v4": true}, allowed)

	payg, err := s.identity.Authenticate(ctx, f.h.apiKey)
	require.NoError(t, err)
	_, restricted, err = s.tokenChainWhitelist(ctx, payg)
	require.NoError(t, err)
	require.False(t, restricted)
}

func TestInvalidateAllTokenSubsDropsEveryKey(t *testing.T) {
	f := newFamFix(t)
	s := f.h.gateway
	ctx := context.Background()
	key, err := s.identity.Authenticate(ctx, f.tokenKey)
	require.NoError(t, err)
	st, err := s.tokenKeyState(ctx, key)
	require.NoError(t, err)
	require.Contains(t, st.families, chainSonnet)

	// Moved without invalidation, the cache still holds the old family.
	require.NoError(t, s.db.TokenFamilies().Update(ctx, store.TokenFamily{
		ID: famClaude, Name: "Claude", Enabled: true, Chains: []store.TokenFamilyChain{{ChainID: chainOpus}}, UpdatedAt: time.Now(),
	}))
	st, err = s.tokenKeyState(ctx, key)
	require.NoError(t, err)
	require.Contains(t, st.families, chainSonnet)

	s.invalidateAllTokenSubs()
	st, err = s.tokenKeyState(ctx, key)
	require.NoError(t, err)
	require.NotContains(t, st.families, chainSonnet)
	require.Equal(t, f.claudeBal.ID, st.families[chainOpus].balanceID)
	require.Equal(t, "Claude", st.families[chainOpus].familyName)
}

// Media is not metered in tokens, so a token key that got past the endpoint
// allowlist must still not get media targets: it would run unbilled.
func TestTokenKeyMediaOptionsRefused(t *testing.T) {
	f := newFamFix(t)
	ctx := context.Background()
	key, err := f.h.gateway.identity.Authenticate(ctx, f.tokenKey)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/v1/embeddings", nil).
		WithContext(context.WithValue(ctx, apiKeyCtxKey, key))
	_, err = f.h.gateway.mediaOptions(req, "claude-opus")
	var denied accessDeniedError
	require.ErrorAs(t, err, &denied)

	payg, err := f.h.gateway.identity.Authenticate(ctx, f.h.apiKey)
	require.NoError(t, err)
	req = httptest.NewRequest(http.MethodPost, "/v1/embeddings", nil).
		WithContext(context.WithValue(ctx, apiKeyCtxKey, payg))
	opts, err := f.h.gateway.mediaOptions(req, "claude-opus")
	require.NoError(t, err)
	require.NotEmpty(t, opts.Targets)
}

// Two steps that differ only in market slug are different upstreams and
// prices; locking one must not admit the other. The step's stored slug is
// matched, not the slug resolve may canonicalize or adopt from the chain.
func TestLockTargetsMatchesMarketSlug(t *testing.T) {
	c := store.Chain{Steps: []store.ChainStep{
		{Provider: "openai", Model: "glm", AccountID: "acc1", MarketSlug: "surplus-trusted@zai:glm"},
		{Provider: "openai", Model: "glm", AccountID: "acc1", MarketSlug: "surplus-any@inferhub:glm"},
		{Provider: "openai", Model: "glm", AccountID: "acc1"},
	}}
	targets := dispatch.TargetsFromChain(c)
	require.Len(t, targets, 3)
	for i, st := range c.Steps {
		require.Equal(t, st.MarketSlug, targets[i].StepMarketSlug)
	}

	lock := store.TokenFamilyChain{AllowedSteps: []store.StepRef{
		{Provider: "openai", Model: "glm", AccountID: "acc1", MarketSlug: "surplus-trusted@zai:glm"},
	}}
	got, _ := lockTargets(lock, targets, 0)
	require.Len(t, got, 1)
	require.Equal(t, "surplus-trusted@zai:glm", got[0].StepMarketSlug)

	// A slugless lock entry admits only the slugless step, even after resolve
	// stamped a chain-level slug on it.
	lock.AllowedSteps = []store.StepRef{{Provider: "openai", Model: "glm", AccountID: "acc1"}}
	adopted := append([]dispatch.Target(nil), targets...)
	adopted[2].MarketSlug = "surplus-trusted@zai:glm"
	got, _ = lockTargets(lock, adopted, 0)
	require.Len(t, got, 1)
	require.Empty(t, got[0].StepMarketSlug)

	// The gate hands dispatch only what the lock admits, so the other slug
	// is never called.
	f := newFamFix(t)
	s := f.h.gateway
	ctx := context.Background()
	key, err := s.identity.Authenticate(ctx, f.tokenKey)
	require.NoError(t, err)
	f.claudeChains[0] = store.TokenFamilyChain{ChainID: chainOpus, AllowedSteps: []store.StepRef{
		{Provider: "openai", Model: "glm", AccountID: "acc1", MarketSlug: "surplus-trusted@zai:glm"},
	}}
	f.setFamily(t, famClaude, "Claude", true, f.claudeChains)
	out, _, bal, status, msg := s.tokenFamilyGate(ctx, key, chainOpus, "claude-opus", targets, 0)
	require.Zero(t, status, msg)
	require.Equal(t, f.claudeBal.ID, bal)
	require.Len(t, out, 1)
	require.Equal(t, "surplus-trusted@zai:glm", out[0].StepMarketSlug)
}

func TestFallbackSwapNotAdmitted(t *testing.T) {
	f := newFamFix(t)
	f.lockOpus(t, true)
	adminPatchChain(t, f.h.gateway, chainOpus, `{"fallback_model":"fb-2"}`)
	chain, err := f.h.gateway.chains.Get(context.Background(), chainOpus)
	require.NoError(t, err)
	require.Equal(t, "fb-2", chain.FallbackModel)
	f.up.setFail("acc1", true)

	status, body := f.chat(t, "claude-opus")
	require.GreaterOrEqual(t, status, 400, body)
	require.Zero(t, f.up.count("accfb", ""), "a fallback the family did not approve is never called")
	require.Zero(t, f.up.count("acc2", ""))
}

func TestNoStepLeftRefusedEvenWithFallback(t *testing.T) {
	f := newFamFix(t)
	s := f.h.gateway
	ctx := context.Background()
	key, err := s.identity.Authenticate(ctx, f.tokenKey)
	require.NoError(t, err)
	f.lockOpus(t, true)
	const noStep = "no allowed provider step is available for this model in your token package"

	fb := dispatch.Target{Provider: "groq", Model: "fb-1", ChainFallback: true}
	_, _, bal, status, msg := s.tokenFamilyGate(ctx, key, chainOpus, "claude-opus",
		[]dispatch.Target{{Provider: "deepseek", Model: "opus-5.5"}, fb}, 1)
	require.Equal(t, http.StatusForbidden, status)
	require.Equal(t, noStep, msg)
	require.Empty(t, bal)

	_, _, _, status, msg = s.tokenFamilyGate(ctx, key, chainOpus, "claude-opus", []dispatch.Target{fb}, 1)
	require.Equal(t, http.StatusForbidden, status)
	require.Equal(t, noStep, msg)

	_, _, _, status, msg = s.tokenFamilyGate(ctx, key, chainOpus, "claude-opus", nil, 0)
	require.Equal(t, http.StatusForbidden, status)
	require.Equal(t, noStep, msg)

	// An empty lock with no targets is refused the same way.
	_, _, _, status, msg = s.tokenFamilyGate(ctx, key, chainSonnet, "claude-sonnet", nil, 0)
	require.Equal(t, http.StatusForbidden, status)
	require.Equal(t, noStep, msg)

	// Over HTTP: the chain's only allowed step removed from the chain.
	adminPatchChain(t, s, chainOpus, `{"steps":[{"provider":"deepseek","model":"opus-5.5"}]}`)
	status, body := f.chat(t, "claude-opus")
	require.Equal(t, http.StatusForbidden, status, body)
	require.Contains(t, body, noStep)
	require.Zero(t, f.up.total())
}
