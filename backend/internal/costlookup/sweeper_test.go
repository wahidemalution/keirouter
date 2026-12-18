package costlookup

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/mydisha/keirouter/backend/internal/config"
	"github.com/mydisha/keirouter/backend/internal/store"
)

const provID = "custom-openai-subrouter"

type deltaCall struct {
	Tenant, Project, Key string
	At                   time.Time
	Delta                int64
}

type fakeBudget struct {
	mu    sync.Mutex
	calls []deltaCall
}

func (f *fakeBudget) ObserveCostDelta(tenant, project, key string, at time.Time, d int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, deltaCall{tenant, project, key, at, d})
}

// fakeLog serves the usage log. respond decides each reply; requests counts calls.
type fakeLog struct {
	mu       sync.Mutex
	requests int
	queries  []map[string]string
	respond  func(n int, q map[string]string) (int, any)
}

func (f *fakeLog) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests++
	n := f.requests
	q := map[string]string{"authorization": r.Header.Get("Authorization"), "user": r.Header.Get("New-Api-User"), "path": r.URL.Path}
	for k := range r.URL.Query() {
		q[k] = r.URL.Query().Get(k)
	}
	f.queries = append(f.queries, q)
	f.mu.Unlock()
	status, body := f.respond(n, q)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// count returns how many usage-log page requests were made (stat calls excluded).
func (f *fakeLog) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, q := range f.queries {
		if q["path"] == "/api/log/self" {
			n++
		}
	}
	return n
}

func pageOf(items []LogItem, hasMore bool, next string) map[string]any {
	return map[string]any{"success": true, "message": "",
		"data": map[string]any{"items": items, "has_more": hasMore, "next_cursor": next, "page_size": 100}}
}

type harness struct {
	db     *store.DB
	log    *fakeLog
	budget *fakeBudget
	now    time.Time
	sw     *Sweeper
}

func newHarness(t *testing.T, respond func(n int, q map[string]string) (int, any)) *harness {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, config.DatabaseConfig{Driver: "sqlite", DSN: ":memory:"}, t.TempDir())
	require.NoError(t, err)
	require.NoError(t, db.Migrate(ctx))
	require.NoError(t, db.Tenants().EnsureDefault(ctx))
	t.Cleanup(func() { _ = db.Close() })

	fl := &fakeLog{respond: respond}
	srv := httptest.NewServer(fl)
	t.Cleanup(srv.Close)
	require.NoError(t, db.CustomProviders().CreateProvider(ctx, store.CustomProvider{
		ID: provID, TenantID: store.DefaultTenantID, DisplayName: "Subrouter", Alias: "subrouter",
		Dialect: "openai", BaseURL: "https://asiasouth.up.railway.app/v1",
		CostLookup: store.CostLookupSubrouter, CostLookupBaseURL: srv.URL,
		CostLookupUserID: "19579", CostLookupToken: "sealed-token",
	}))

	h := &harness{db: db, log: fl, budget: &fakeBudget{}, now: time.Unix(1793458400, 0).UTC()}
	h.sw = New(Deps{
		Usage: db.Usage(), Providers: db.CustomProviders(), DB: db,
		Open:   func(s string) (string, error) { return "plain-" + s, nil },
		Budget: h.budget, HTTP: srv.Client(), Log: slog.Default(),
		Now: func() time.Time { return h.now },
	})
	return h
}

// seed stores a provisional row billed at 150000 nanos for 100000 upstream.
func (h *harness) seed(t *testing.T, id, upstreamID string, at time.Time, prompt, completion int) {
	t.Helper()
	require.NoError(t, h.db.Usage().Record(context.Background(), store.UsageRecord{
		ID: id, TenantID: store.DefaultTenantID, APIKeyID: "k1", Provider: provID, Model: "deepseek-v4.1-flash",
		Status: "success", ReconcileStatus: "pending", UpstreamRequestID: upstreamID,
		PromptTokens: prompt, CompletionTokens: completion, CostNanos: 150000, UpstreamCostNanos: 100000,
		OutputCostNanos: 150000, CreatedAt: at,
	}))
}

func (h *harness) row(t *testing.T, id string) (status string, cost int64, upstreamID string) {
	t.Helper()
	require.NoError(t, h.db.SQL().QueryRowContext(context.Background(),
		`SELECT reconcile_status, cost_nanos, upstream_request_id FROM usage_records WHERE id = ?`, id).Scan(&status, &cost, &upstreamID))
	return
}

func (h *harness) status(t *testing.T) string {
	t.Helper()
	p, err := h.db.CustomProviders().GetProvider(context.Background(), provID)
	require.NoError(t, err)
	return p.CostLookupStatus
}

func (h *harness) orphans(t *testing.T) int {
	t.Helper()
	var n int
	require.NoError(t, h.db.SQL().QueryRowContext(context.Background(), `SELECT COUNT(*) FROM cost_lookup_orphans`).Scan(&n))
	return n
}

func logItem(id string, at time.Time, prompt, completion int, quota int64) LogItem {
	return LogItem{CreatedAt: at.Unix(), ModelName: "deepseek-v4.1-flash", PromptTokens: prompt,
		CompletionTokens: completion, Quota: quota, RequestID: id, IsStream: true}
}

func TestSweepSettlesStreamAndFingerprint(t *testing.T) {
	var h *harness
	h = newHarness(t, func(int, map[string]string) (int, any) {
		at := h.now.Add(-time.Minute)
		return 200, pageOf([]LogItem{
			logItem("20261031145028472218319QeMWIGBK", at, 872, 515, 17),
			logItem("20261031145059384885689jMgnd0ql", at.Add(2*time.Second), 900, 20, 1000),
		}, false, "")
	})
	at := h.now.Add(-time.Minute)
	h.seed(t, "stream", "20261031145028472218319QeMWIGBK", at, 872, 515)
	h.seed(t, "plain", "", at, 900, 20)

	h.sw.Pass(context.Background())

	st, cost, _ := h.row(t, "stream")
	require.Equal(t, "reconciled", st)
	require.Equal(t, int64(51000), cost, "17 quota × 2000 × 1.5")
	st, cost, uid := h.row(t, "plain")
	require.Equal(t, "over_ceiling", st)
	require.Equal(t, int64(3000000), cost, "1000 quota × 2000 × 1.5")
	require.Equal(t, "20261031145059384885689jMgnd0ql", uid, "the matched log id is stored on the row")
	require.Equal(t, "ok", h.status(t))
	require.Equal(t, "2", h.log.queries[0]["type"])
	require.Equal(t, "Bearer plain-sealed-token", h.log.queries[0]["authorization"], "the stored token is opened before use")
	require.Equal(t, "19579", h.log.queries[0]["user"])
}

func TestSweepPushesCounterDelta(t *testing.T) {
	var h *harness
	h = newHarness(t, func(int, map[string]string) (int, any) {
		return 200, pageOf([]LogItem{logItem("A", h.now.Add(-time.Minute), 872, 515, 17)}, false, "")
	})
	at := h.now.Add(-time.Minute)
	h.seed(t, "r1", "A", at, 872, 515)

	h.sw.Pass(context.Background())

	require.Equal(t, []deltaCall{{Tenant: store.DefaultTenantID, Key: "k1", At: at, Delta: 51000 - 150000}}, h.budget.calls)

	h.sw.Pass(context.Background())
	require.Len(t, h.budget.calls, 1, "a settled row is never charged again")
}

func TestSweepRecordsOrphanOnce(t *testing.T) {
	start := time.Unix(1793458400, 0).UTC()
	entries := []LogItem{
		logItem("old-orphan", start.Add(-130*time.Second), 5, 5, 3),
		logItem("young", start.Add(-60*time.Second), 6, 6, 3),
		logItem("matched", start.Add(-200*time.Second), 872, 515, 17),
	}
	h := newHarness(t, func(int, map[string]string) (int, any) { return 200, pageOf(entries, false, "") })
	h.seed(t, "r1", "matched", start.Add(-200*time.Second), 872, 515)

	h.sw.Pass(context.Background())
	require.Equal(t, 1, h.orphans(t), "only the unmatched entry older than 120 s")

	h.now = h.now.Add(10 * time.Second)
	h.sw.Pass(context.Background())
	require.Equal(t, 1, h.orphans(t), "re-reading the same entries adds nothing; young is 70 s old")

	h.now = h.now.Add(60 * time.Second)
	h.sw.Pass(context.Background())
	require.Equal(t, 2, h.orphans(t), "young is 130 s old now")
}

func TestSweepFollowsCursorAndCapsPages(t *testing.T) {
	h := newHarness(t, func(n int, q map[string]string) (int, any) {
		return 200, pageOf(nil, true, "c"+strconv.Itoa(n))
	})
	h.sw.Pass(context.Background())
	require.Equal(t, 50, h.log.count())
	require.Equal(t, "first", h.log.queries[0]["cursor"])
	require.Equal(t, "c1", h.log.queries[1]["cursor"])
}

func TestSweepExpiresStaleRows(t *testing.T) {
	var h *harness
	h = newHarness(t, func(int, map[string]string) (int, any) { return 200, pageOf(nil, false, "") })
	h.seed(t, "stale", "", h.now.Add(-61*time.Minute), 1, 1)
	h.sw.Pass(context.Background())
	st, cost, _ := h.row(t, "stale")
	require.Equal(t, "unverified", st)
	require.Equal(t, int64(150000), cost, "keeps the ceiling bill")
}

func TestSweepUnauthorizedStopsProvider(t *testing.T) {
	h := newHarness(t, func(int, map[string]string) (int, any) { return 401, map[string]any{"success": false} })
	h.seed(t, "r1", "A", h.now.Add(-time.Minute), 1, 1)

	h.sw.Pass(context.Background())
	require.Equal(t, "unauthorized", h.status(t))
	st, _, _ := h.row(t, "r1")
	require.Equal(t, "pending", st)

	h.now = h.now.Add(time.Hour)
	h.sw.Pass(context.Background())
	require.Equal(t, 1, h.log.count(), "no further requests until the settings change")
}

func TestSweepResumesAfterSettingsChange(t *testing.T) {
	h := newHarness(t, func(n int, _ map[string]string) (int, any) {
		if n == 1 {
			return 401, map[string]any{"success": false}
		}
		return 200, pageOf(nil, false, "")
	})
	h.sw.Pass(context.Background())
	require.Equal(t, "unauthorized", h.status(t))

	ctx := context.Background()
	p, err := h.db.CustomProviders().GetProvider(ctx, provID)
	require.NoError(t, err)
	p.CostLookupToken = "new-sealed-token"
	p.CostLookupStatus = ""
	time.Sleep(1100 * time.Millisecond) // updated_at has second precision
	require.NoError(t, h.db.CustomProviders().UpdateProvider(ctx, p))

	h.sw.Pass(ctx)
	require.Equal(t, 2, h.log.count())
	require.Equal(t, "ok", h.status(t))
}

func TestSweepBackoffOnTransient(t *testing.T) {
	h := newHarness(t, func(int, map[string]string) (int, any) { return 429, map[string]any{} })
	ctx := context.Background()
	base := h.now

	h.sw.Pass(ctx)
	require.Equal(t, "error: rate limited", h.status(t))
	require.Equal(t, 1, h.log.count())

	h.now = base.Add(4 * time.Second)
	h.sw.Pass(ctx)
	require.Equal(t, 1, h.log.count(), "waits 5 s after the first failure")

	h.now = base.Add(5 * time.Second)
	h.sw.Pass(ctx)
	require.Equal(t, 2, h.log.count())

	h.now = base.Add(14 * time.Second)
	h.sw.Pass(ctx)
	require.Equal(t, 2, h.log.count(), "then 10 s")
	h.now = base.Add(15 * time.Second)
	h.sw.Pass(ctx)
	require.Equal(t, 3, h.log.count())

	for i := 0; i < 6; i++ {
		h.now = h.now.Add(61 * time.Second)
		h.sw.Pass(ctx)
	}
	require.Equal(t, 9, h.log.count(), "capped at 60 s")
}

func TestSweepUnknownMultiplierMarksUnverified(t *testing.T) {
	var h *harness
	h = newHarness(t, func(int, map[string]string) (int, any) {
		return 200, pageOf([]LogItem{logItem("A", h.now.Add(-time.Minute), 1, 1, 17)}, false, "")
	})
	require.NoError(t, h.db.Usage().Record(context.Background(), store.UsageRecord{
		ID: "zero", TenantID: store.DefaultTenantID, Provider: provID, Model: "deepseek-v4.1-flash",
		Status: "success", ReconcileStatus: "pending", UpstreamRequestID: "A", PromptTokens: 1, CompletionTokens: 1,
		CostNanos: 500, UpstreamCostNanos: 0, CreatedAt: h.now.Add(-time.Minute),
	}))
	h.sw.Pass(context.Background())
	st, cost, _ := h.row(t, "zero")
	require.Equal(t, "unverified", st)
	require.Equal(t, int64(34000), cost, "floored at Subrouter's charge (quota 17)")
	require.Len(t, h.budget.calls, 1)
	require.Equal(t, int64(34000-500), h.budget.calls[0].Delta)
	require.Equal(t, 0, h.orphans(t), "the entry is accounted for by the row")
}

func TestSweepSkipsProvidersWithoutCostLookup(t *testing.T) {
	h := newHarness(t, func(int, map[string]string) (int, any) { return 200, pageOf(nil, false, "") })
	ctx := context.Background()
	p, err := h.db.CustomProviders().GetProvider(ctx, provID)
	require.NoError(t, err)
	p.CostLookup = ""
	require.NoError(t, h.db.CustomProviders().UpdateProvider(ctx, p))
	h.sw.Pass(ctx)
	require.Equal(t, 0, h.log.count())
}

type countingHandler struct {
	mu    sync.Mutex
	warns []string
}

func (c *countingHandler) Enabled(context.Context, slog.Level) bool { return true }
func (c *countingHandler) Handle(_ context.Context, r slog.Record) error {
	if r.Level == slog.LevelWarn {
		c.mu.Lock()
		c.warns = append(c.warns, r.Message)
		c.mu.Unlock()
	}
	return nil
}
func (c *countingHandler) WithAttrs([]slog.Attr) slog.Handler { return c }
func (c *countingHandler) WithGroup(string) slog.Handler      { return c }

func (c *countingHandler) count(msg string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, m := range c.warns {
		if m == msg {
			n++
		}
	}
	return n
}

func TestSweepWarnsDailyGapOnce(t *testing.T) {
	statCalls := 0
	h := newHarness(t, func(_ int, q map[string]string) (int, any) {
		if q["path"] == "/api/log/self/stat" {
			statCalls++
			return 200, map[string]any{"success": true, "data": map[string]any{"quota": 50000}}
		}
		return 200, pageOf(nil, false, "")
	})
	logs := &countingHandler{}
	h.sw.d.Log = slog.New(logs)
	h.now = time.Date(2026, 10, 31, 0, 30, 0, 0, time.UTC)

	h.sw.Pass(context.Background())
	require.Equal(t, 0, statCalls, "yesterday is not checked before 01:00 UTC")

	h.now = time.Date(2026, 10, 31, 1, 5, 0, 0, time.UTC)
	h.sw.Pass(context.Background())
	h.now = h.now.Add(10 * time.Second)
	h.sw.Pass(context.Background())
	require.Equal(t, 1, statCalls)
	require.Equal(t, 1, logs.count("cost lookup: provider charged more than keirouter recorded"))

	h.now = time.Date(2026, 11, 1, 2, 0, 0, 0, time.UTC)
	h.sw.Pass(context.Background())
	require.Equal(t, 2, statCalls, "next day is checked again")
}

// timedLog serves entries the way Subrouter does: filtered by
// start/end_timestamp (inclusive), newest first, 100 per page, cursor paging.
func timedLog(entries []LogItem) func(int, map[string]string) (int, any) {
	return func(_ int, q map[string]string) (int, any) {
		if q["path"] != "/api/log/self" {
			return 200, map[string]any{"success": true, "data": map[string]any{"quota": 0}}
		}
		start, _ := strconv.ParseInt(q["start_timestamp"], 10, 64)
		end, _ := strconv.ParseInt(q["end_timestamp"], 10, 64)
		var in []LogItem
		for i := len(entries) - 1; i >= 0; i-- { // entries are oldest first
			if e := entries[i]; e.CreatedAt >= start && (end == 0 || e.CreatedAt <= end) {
				in = append(in, e)
			}
		}
		off := 0
		if c := q["cursor"]; c != "first" {
			off, _ = strconv.Atoi(c)
		}
		page := in[min(off, len(in)):min(off+100, len(in))]
		more := off+100 < len(in)
		return 200, pageOf(page, more, strconv.Itoa(off+100))
	}
}

func TestSweepWalksBackwardWhenCapped(t *testing.T) {
	now := time.Unix(1793458400, 0).UTC()
	// 6,000 entries over the last 60 s; the oldest belongs to a pending row.
	var entries []LogItem
	for i := 0; i < 6000; i++ {
		at := now.Add(-60*time.Second + time.Duration(i)*10*time.Millisecond)
		entries = append(entries, logItem(fmt.Sprintf("e%05d", i), at, 100+i, 7, 3))
	}
	h := newHarness(t, timedLog(entries))
	h.seed(t, "oldest", "e00000", now.Add(-60*time.Second), 100, 7)

	h.sw.Pass(context.Background())
	st, _, _ := h.row(t, "oldest")
	require.Equal(t, "pending", st, "the newest 5,000 entries filled the page budget")
	require.Equal(t, 50, h.log.count())

	h.now = now.Add(10 * time.Second)
	h.sw.Pass(context.Background())
	st, cost, _ := h.row(t, "oldest")
	require.Equal(t, "reconciled", st, "the unread older part is read on the next pass")
	require.Equal(t, int64(9000), cost)
}

func TestSweepMatchesRowRecordedAfterItsEntryWasRead(t *testing.T) {
	now := time.Unix(1793458400, 0).UTC()
	entries := []LogItem{logItem("late", now.Add(-5*time.Second), 872, 515, 17)}
	h := newHarness(t, timedLog(entries))

	h.sw.Pass(context.Background())
	require.Equal(t, 0, h.orphans(t), "a young entry waits for its row")

	h.seed(t, "r1", "", now.Add(-5*time.Second), 872, 515)
	h.now = now.Add(40 * time.Second) // the entry is outside the next window
	h.sw.Pass(context.Background())
	st, cost, _ := h.row(t, "r1")
	require.Equal(t, "reconciled", st)
	require.Equal(t, int64(51000), cost)
}

func TestSweepHeadWindowIsSmall(t *testing.T) {
	h := newHarness(t, timedLog(nil))
	h.sw.Pass(context.Background())
	h.now = h.now.Add(10 * time.Second)
	h.sw.Pass(context.Background())
	last := h.log.queries[len(h.log.queries)-1]
	for i := len(h.log.queries) - 1; i >= 0; i-- {
		if h.log.queries[i]["path"] == "/api/log/self" {
			last = h.log.queries[i]
			break
		}
	}
	start, _ := strconv.ParseInt(last["start_timestamp"], 10, 64)
	end, _ := strconv.ParseInt(last["end_timestamp"], 10, 64)
	require.LessOrEqual(t, end-start, int64(30), "a steady pass reads only the new interval plus a short overlap")
}

func TestSweepDoesNotExpireWhileFailing(t *testing.T) {
	h := newHarness(t, func(int, map[string]string) (int, any) { return 500, map[string]any{} })
	h.seed(t, "stale", "", h.now.Add(-61*time.Minute), 1, 1)
	h.sw.Pass(context.Background())
	st, _, _ := h.row(t, "stale")
	require.Equal(t, "pending", st, "rows are only given up after the log was read")
}

func TestSweepExpiresRowsOfDisabledProvider(t *testing.T) {
	h := newHarness(t, timedLog(nil))
	ctx := context.Background()
	h.seed(t, "stale", "", h.now.Add(-61*time.Minute), 1, 1)
	p, err := h.db.CustomProviders().GetProvider(ctx, provID)
	require.NoError(t, err)
	p.CostLookup = ""
	require.NoError(t, h.db.CustomProviders().UpdateProvider(ctx, p))
	h.sw.Pass(ctx)
	st, _, _ := h.row(t, "stale")
	require.Equal(t, "unverified", st)
}

func TestPassPublishesProviderFlags(t *testing.T) {
	h := newHarness(t, timedLog(nil))
	var got map[string]bool
	h.sw.d.OnProviders = func(ps []store.CustomProvider) {
		got = map[string]bool{}
		for _, p := range ps {
			got[p.ID] = p.CostLookup == store.CostLookupSubrouter
		}
	}
	h.sw.Pass(context.Background())
	require.Equal(t, map[string]bool{provID: true}, got)
}

func TestSweepSettlesRowWithoutIDWhenLogLeavesOutCachedInput(t *testing.T) {
	at := time.Unix(1793458400, 0).UTC()
	h := newHarness(t, timedLog([]LogItem{logItem("req_A", at, 4, 173, 100)}))
	h.now = at.Add(10 * time.Second)
	h.seed(t, "r1", "", at, 92087, 173)

	h.sw.Pass(context.Background())
	st, _, _ := h.row(t, "r1")
	require.Equal(t, "pending", st, "waits until a competing entry or row would have shown up")

	h.now = at.Add(70 * time.Second)
	h.sw.Pass(context.Background())
	st, cost, uid := h.row(t, "r1")
	require.Equal(t, "over_ceiling", st)
	require.Equal(t, int64(300000), cost, "100 quota × 2000 × 1.5")
	require.Equal(t, "req_A", uid)

	h.now = at.Add(200 * time.Second)
	h.sw.Pass(context.Background())
	require.Zero(t, h.orphans(t))
}

func TestSweepNeverReusesAnEntryThatPricedAnotherRow(t *testing.T) {
	at := time.Unix(1793458400, 0).UTC()
	h := newHarness(t, func(int, map[string]string) (int, any) {
		return 200, pageOf([]LogItem{logItem("A", at, 4, 173, 100)}, false, "")
	})
	h.now = at.Add(5 * time.Second)
	h.seed(t, "owner", "A", at, 92087, 173)
	h.sw.Pass(context.Background())
	st, _, _ := h.row(t, "owner")
	require.Equal(t, "over_ceiling", st)

	h.seed(t, "other", "", at.Add(2*time.Second), 50000, 173)
	h.now = at.Add(70 * time.Second)
	h.sw.Pass(context.Background())
	st, _, _ = h.row(t, "other")
	require.Equal(t, "pending", st, "the re-read entry already belongs to owner")
}

func TestSweepKeepsEstimateWhenTwoRowsFitOneEntry(t *testing.T) {
	at := time.Unix(1793458400, 0).UTC()
	h := newHarness(t, timedLog([]LogItem{logItem("req_A", at, 4, 173, 100)}))
	h.now = at.Add(70 * time.Second)
	h.seed(t, "r1", "", at, 92087, 173)
	h.seed(t, "r2", "", at.Add(time.Second), 88000, 173)

	h.sw.Pass(context.Background())
	h.now = at.Add(61 * time.Minute)
	h.sw.Pass(context.Background())
	for _, id := range []string{"r1", "r2"} {
		st, cost, _ := h.row(t, id)
		require.Equal(t, "unverified", st)
		require.Equal(t, int64(150000), cost)
	}
}

// sweepUntil runs a pass every 10 s from h.now until end.
func (h *harness) sweepUntil(end time.Time) {
	for ; !h.now.After(end); h.now = h.now.Add(10 * time.Second) {
		h.sw.Pass(context.Background())
	}
}

func (h *harness) requireEstimateKept(t *testing.T, id string) {
	t.Helper()
	st, cost, _ := h.row(t, id)
	require.Equal(t, "pending", st)
	require.Equal(t, int64(150000), cost)
}

func TestSweepStaysAmbiguousAfterARivalEntryAgesOut(t *testing.T) {
	at := time.Unix(1793458400, 0).UTC()
	h := newHarness(t, timedLog([]LogItem{
		logItem("E1", at.Add(-8*time.Second), 4, 173, 100),
		logItem("E2", at.Add(3*time.Second), 4, 173, 100),
	}))
	h.seed(t, "r1", "", at, 92087, 173)
	h.now = at.Add(10 * time.Second)
	h.sweepUntil(at.Add(10 * time.Minute))
	h.requireEstimateKept(t, "r1")
	require.Equal(t, 2, h.orphans(t))
}

func TestSweepEntryWithoutIDIsARival(t *testing.T) {
	at := time.Unix(1793458400, 0).UTC()
	h := newHarness(t, timedLog([]LogItem{
		logItem("", at, 4, 173, 100),
		logItem("B", at.Add(2*time.Second), 4, 173, 100),
	}))
	h.seed(t, "r1", "", at, 92087, 173)
	h.now = at.Add(10 * time.Second)
	h.sweepUntil(at.Add(5 * time.Minute))
	h.requireEstimateKept(t, "r1")
}

func TestSweepDoesNotPairAcrossAnUnreadPartOfTheLog(t *testing.T) {
	at := time.Unix(1793458400, 0).UTC()
	// The first pass reads the newest 5,000 entries: E2 but not E1.
	entries := []LogItem{logItem("E1", at.Add(-5*time.Second), 4, 173, 100)}
	for i := 0; i < 300; i++ {
		entries = append(entries, logItem(fmt.Sprintf("a%05d", i), at, 100, 7, 3))
	}
	entries = append(entries, logItem("E2", at.Add(5*time.Second), 4, 173, 100))
	for i := 0; i < 4900; i++ {
		entries = append(entries, logItem(fmt.Sprintf("b%05d", i), at.Add(time.Duration(10+i/100)*time.Second), 100, 7, 3))
	}
	h := newHarness(t, timedLog(entries))
	h.seed(t, "r1", "", at, 92087, 173)
	h.now = at.Add(70 * time.Second)
	h.sweepUntil(at.Add(5 * time.Minute))
	h.requireEstimateKept(t, "r1")
}

func TestSweepDoesNotPairOnOutputWithATruncatedBacklog(t *testing.T) {
	at := time.Unix(1793458400, 0).UTC()
	h := newHarness(t, timedLog([]LogItem{logItem("E", at.Add(time.Second), 4, 173, 100)}))
	for i := 0; i < maxPendingRows-1; i++ {
		h.seed(t, fmt.Sprintf("b%05d", i), "", at.Add(-time.Minute), 10, 9)
	}
	h.seed(t, "r1", "", at, 92087, 173)
	h.seed(t, "r2", "", at.Add(time.Second), 88000, 173)
	h.now = at.Add(70 * time.Second)
	h.sw.Pass(context.Background())
	h.requireEstimateKept(t, "r1")
}

func TestSweepRefusesAnImplausibleOutputPair(t *testing.T) {
	at := time.Unix(1793458400, 0).UTC()
	// The row's provisional upstream cost is 100000 nanos, 50 quota.
	for quota, want := range map[int64]string{150: "over_ceiling", 151: "pending"} {
		h := newHarness(t, timedLog([]LogItem{logItem("E", at, 4, 173, quota)}))
		h.seed(t, "r1", "", at, 92087, 173)
		h.now = at.Add(70 * time.Second)
		h.sweepUntil(at.Add(3 * time.Minute))
		st, _, _ := h.row(t, "r1")
		require.Equal(t, want, st, "quota %d", quota)
		if want == "pending" {
			require.Equal(t, 1, h.orphans(t), "the refused entry is still reported")
		}
	}
}

func TestMatchByOutputKeepsKnownEntriesUnmatched(t *testing.T) {
	at := time.Unix(1793458400, 0).UTC()
	h := newHarness(t, timedLog(nil))
	h.seed(t, "late", "X", at, 872, 515)
	known := logItem("X", at, 872, 515, 17)
	open := store.ReconcileRow{ID: "open", Model: "deepseek-v4.1-flash", PromptTokens: 9, CompletionTokens: 9, CreatedAt: at}

	_, rest, err := h.sw.matchByOutput(context.Background(), provID, 0, []store.ReconcileRow{open}, nil, []LogItem{known}, at, time.Time{})
	require.NoError(t, err)
	require.Equal(t, []LogItem{known}, rest, "its row was recorded mid-pass and needs the entry next time")
}

func TestSweepFirstPassDoesNotClaimADroppedRange(t *testing.T) {
	now := time.Unix(1793458400, 0).UTC()
	// E1 lies past the page budget and past the hour, so it is never read.
	entries := []LogItem{logItem("E1", now.Add(-3606*time.Second), 4, 173, 100)}
	for i := 0; i < 4899; i++ {
		entries = append(entries, logItem(fmt.Sprintf("e%05d", i), now.Add(-3605*time.Second), 100, 7, 3))
	}
	entries = append(entries, logItem("E2", now.Add(-3600*time.Second), 4, 173, 100))
	h := newHarness(t, timedLog(entries))
	h.now = now
	h.seed(t, "r1", "", now.Add(-3598*time.Second), 92087, 173)

	h.sw.Pass(context.Background())
	require.Equal(t, 50, h.log.count())
	_, cost, uid := h.row(t, "r1")
	require.Equal(t, int64(150000), cost)
	require.Empty(t, uid)
}

func TestSweepDoesNotPairAcrossASettingsChange(t *testing.T) {
	at := time.Unix(1793458400, 0).UTC()
	h := newHarness(t, timedLog([]LogItem{logItem("E", at, 4, 173, 100)}))
	h.seed(t, "r1", "", at, 92087, 173)
	h.now = at.Add(10 * time.Second)
	h.sw.Pass(context.Background())

	_, err := h.db.SQL().ExecContext(context.Background(),
		`UPDATE custom_providers SET updated_at = ? WHERE id = ?`, "2031-01-01T00:00:00Z", provID)
	require.NoError(t, err)
	h.now = at.Add(70 * time.Second)
	h.sweepUntil(at.Add(3 * time.Minute))
	h.requireEstimateKept(t, "r1")
}

func TestSweepDoesNotPairAfterAPanic(t *testing.T) {
	at := time.Unix(1793458400, 0).UTC()
	h := newHarness(t, timedLog([]LogItem{logItem("E", at, 4, 173, 100)}))
	h.seed(t, "r1", "", at, 92087, 173)
	h.now = at.Add(10 * time.Second)
	h.sw.Pass(context.Background())

	open := h.sw.d.Open
	h.sw.d.Open = func(string) (string, error) { panic("boom") }
	h.now = at.Add(20 * time.Second)
	h.sw.Pass(context.Background())
	h.sw.d.Open = open
	h.now = at.Add(70 * time.Second)
	h.sweepUntil(at.Add(3 * time.Minute))
	h.requireEstimateKept(t, "r1")
}
