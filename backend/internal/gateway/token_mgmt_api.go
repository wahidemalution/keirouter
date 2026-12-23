package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/mydisha/keirouter/backend/internal/audit"
	"github.com/mydisha/keirouter/backend/internal/identity"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// mgmtCaller is the management key a request authenticated with and the
// portal user it acts for.
type mgmtCaller struct {
	KeyID string
	User  store.PortalUser
}

func mgmtCallerOf(ctx context.Context) (mgmtCaller, bool) {
	c, ok := ctx.Value(mgmtCallerCtxKey).(mgmtCaller)
	return c, ok
}

var errManagementKeyRequired = newAPIErr(http.StatusForbidden, "management_key_required",
	"this endpoint needs a management key; PAYG and token package keys cannot use it")

// managementAuth admits only management keys: an api key with the
// token_management scope, a management_keys row and an owner who is still a
// portal user. A missing or invalid key gets the same 401, and the same
// per-IP throttling of invalid keys, as the model routes; any other key gets
// 403 management_key_required. Each management key may send
// managementRequestsPerMinute requests a minute.
func (s *Server) managementAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := extractToken(r)
		if token == "" {
			writeAPIErr(w, newAPIErr(http.StatusUnauthorized, "unauthorized", "missing API key"))
			return
		}
		key, err := s.identity.Authenticate(r.Context(), token)
		if err != nil {
			if errors.Is(err, identity.ErrUnauthorized) {
				if s.authFailureBlocked(w, r) {
					return
				}
				s.recordAuthFailure(r)
				writeAPIErr(w, newAPIErr(http.StatusUnauthorized, "unauthorized", "invalid API key"))
				return
			}
			s.log.Error("management auth lookup failed", "err", err)
			writeError(w, http.StatusInternalServerError, "authentication error")
			return
		}
		if key.Scopes != store.ScopeTokenManagement {
			writeAPIErr(w, errManagementKeyRequired)
			return
		}
		if !s.allowManagementRequest(w, key.ID) {
			return
		}
		mk, err := s.db.ManagementKeys().Get(r.Context(), key.ID)
		if errors.Is(err, store.ErrNotFound) {
			writeAPIErr(w, errManagementKeyRequired)
			return
		}
		if err != nil {
			writeAPIErr(w, s.internalAPIErr(err))
			return
		}
		if mk.AdminDisabled {
			writeAPIErr(w, errDisabledByAdmin)
			return
		}
		user, err := s.db.PortalUsers().GetBySub(r.Context(), mk.GoogleSub)
		if errors.Is(err, store.ErrNotFound) {
			writeAPIErr(w, errManagementKeyRequired)
			return
		}
		if err != nil {
			writeAPIErr(w, s.internalAPIErr(err))
			return
		}
		ctx := context.WithValue(r.Context(), mgmtCallerCtxKey, mgmtCaller{KeyID: key.ID, User: user})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// mountManagementAPI registers the management API on a router that already
// runs managementAuth.
func (s *Server) mountManagementAPI(r chi.Router) {
	r.Get("/v1/balance", s.mgmtBalance)
	r.Get("/v1/token-orders/quote", s.mgmtQuote)
	r.Post("/v1/token-orders", s.mgmtCreateOrder)
	r.Get("/v1/token-orders", s.mgmtListOrders)
	r.Get("/v1/token-keys", s.mgmtListKeys)
	r.Get("/v1/token-keys/{id}", s.mgmtGetKey)
	r.Patch("/v1/token-keys/{id}", s.mgmtRenameKey)
	r.Post("/v1/token-keys/{id}/enable", s.mgmtEnableKey)
	r.Post("/v1/token-keys/{id}/disable", s.mgmtDisableKey)
	r.Post("/v1/token-keys/{id}/rotate", s.mgmtRotateKey)
	r.Delete("/v1/token-keys/{id}", s.mgmtDeleteKey)
}

// mgmtAudit records a management API mutation, attributed to the
// management key. details must never hold a key plaintext.
func (s *Server) mgmtAudit(r *http.Request, c mgmtCaller, action, resourceID string, status int, details map[string]string) {
	resourceType := "token_keys"
	if action == "token_api.order" {
		resourceType = "token_orders"
	}
	s.recordTokenAudit(r, audit.ActorAPIKey, c.KeyID, c.User.GoogleSub, action, resourceType, resourceID, status, details)
}

// recordTokenAudit records a token key, order or management key mutation
// made through the management API or the portal. Every value a client could
// choose is cut to a bounded length, so the log cannot be padded through a
// refused request. details must never hold a key plaintext.
func (s *Server) recordTokenAudit(r *http.Request, actorType, actorID, sub, action, resourceType, resourceID string, status int, details map[string]string) {
	if s.audit == nil {
		return
	}
	ev := audit.Event{
		TenantID: adminTenant, Action: action, ActorType: actorType, ActorID: actorID,
		ClientIP: s.clientIP(r), UserAgent: auditText(r.UserAgent(), 256), Method: r.Method,
		Route: auditText(r.URL.Path, 256), StatusCode: status, Outcome: audit.OutcomeForStatus(status),
		ResourceType: resourceType, ResourceID: auditText(resourceID, maxClientIDLen),
		RequestID: middleware.GetReqID(r.Context()), Details: map[string]string{"google_sub": sub},
	}
	for k, v := range details {
		ev.Details[k] = auditText(v, maxClientIDLen)
	}
	ev.TraceID, ev.SpanID = audit.ParseTraceparent(r.Header.Get("traceparent"))
	s.audit.Record(ev)
}

// auditText is a client-chosen value made fit for the audit log: control
// characters removed, valid UTF-8, at most n bytes.
func auditText(v string, n int) string {
	return truncateString(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, v), n)
}

// mgmtRequest returns the caller, writing a 500 when the middleware did not
// run (a routing mistake, never a client error).
func mgmtRequest(w http.ResponseWriter, r *http.Request) (mgmtCaller, bool) {
	c, ok := mgmtCallerOf(r.Context())
	if !ok {
		writeAPIErr(w, newAPIErr(http.StatusInternalServerError, "internal_error", "internal server error"))
	}
	return c, ok
}

// decodeMgmtJSON decodes a request body into v, writing 400 invalid_json on
// failure. It returns false when the caller should stop.
func decodeMgmtJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeAPIErr(w, newAPIErr(http.StatusBadRequest, "invalid_json", "the body is not valid JSON for this endpoint"))
		return false
	}
	return true
}

// mgmtKeyID returns the {id} URL parameter, writing 404 key_not_found for
// one too long to be a key id, before any lookup or audit.
func mgmtKeyID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := chi.URLParam(r, "id")
	if !validClientID(id) {
		writeAPIErr(w, errKeyNotFound)
		return "", false
	}
	return id, true
}

// listParams reads cursor and limit. limit must be a whole number; values
// above the cap are lowered to it.
func listParams(r *http.Request) (cursor string, limit int, aerr *apiErr) {
	q := r.URL.Query()
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return "", 0, newAPIErr(http.StatusBadRequest, "invalid_limit", fmt.Sprintf("limit is a whole number from 1 to %d", tokenListMaxLimit))
		}
		limit = n
	}
	return strings.TrimSpace(q.Get("cursor")), limit, nil
}

func (s *Server) mgmtBalance(w http.ResponseWriter, r *http.Request) {
	c, ok := mgmtRequest(w, r)
	if !ok {
		return
	}
	out, aerr := s.paygBalanceOf(r.Context(), c.User.GoogleSub)
	if aerr != nil {
		writeAPIErr(w, aerr)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) mgmtQuote(w http.ResponseWriter, r *http.Request) {
	c, ok := mgmtRequest(w, r)
	if !ok {
		return
	}
	q, aerr := s.quoteTokenOrder(r.Context(), c.User.GoogleSub, r.URL.Query().Get("package_id"), "")
	if aerr != nil {
		writeAPIErr(w, aerr)
		return
	}
	writeJSON(w, http.StatusOK, q.json())
}

// balanceOrderResponse is a balance purchase on the wire. Key is the new
// key's plaintext, sent only by the request that created it.
type balanceOrderResponse struct {
	Order tokenOrderView `json:"order"`
	KeyID string         `json:"key_id"`
	Key   string         `json:"key,omitempty"`
}

// balanceOrderResponseOf builds the answer to a balance purchase.
func (s *Server) balanceOrderResponseOf(ctx context.Context, res balanceOrderResult) balanceOrderResponse {
	names, err := s.tokenPackageNames(ctx)
	if err != nil {
		// The order stands; only its package name is missing.
		s.log.Warn("token: load package names", "err", err)
	}
	out := balanceOrderResponse{Order: tokenOrderViewOf(res.Order, names), KeyID: res.KeyID}
	if !res.Replayed {
		out.Key = res.Plaintext
	}
	return out
}

func (s *Server) mgmtCreateOrder(w http.ResponseWriter, r *http.Request) {
	c, ok := mgmtRequest(w, r)
	if !ok {
		return
	}
	idem := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if idem == "" {
		writeAPIErr(w, newAPIErr(http.StatusBadRequest, "idempotency_key_required", "an Idempotency-Key header is required"))
		return
	}
	var body struct {
		PackageID    string `json:"package_id"`
		KeyID        string `json:"key_id"`
		Name         string `json:"name"`
		TermsVersion string `json:"terms_version"`
		// The USD price the client was shown; another price refuses with
		// price_changed. Optional.
		ExpectedPayMicros *int64 `json:"expected_pay_micros"`
	}
	if !decodeMgmtJSON(w, r, &body) {
		return
	}
	// Over-long ids match nothing; refuse them before they reach the log.
	if len(strings.TrimSpace(body.KeyID)) > maxClientIDLen {
		writeAPIErr(w, errKeyNotFound)
		return
	}
	if len(strings.TrimSpace(body.PackageID)) > maxClientIDLen {
		writeAPIErr(w, errPackageNotFound)
		return
	}
	res, aerr := s.buyTokenPackageFromBalance(r.Context(), c.User, balanceOrderInput{
		PackageID: body.PackageID, TargetKeyID: body.KeyID, NewKeyName: body.Name,
		TermsVersion: body.TermsVersion, IdempotencyKey: idem, Source: store.OrderSourceAPI,
		ExpectedPayMicros: body.ExpectedPayMicros,
	})
	if aerr != nil {
		s.mgmtAudit(r, c, "token_api.order", strings.TrimSpace(body.KeyID), aerr.Status,
			map[string]string{"package_id": body.PackageID, "code": aerr.Code})
		writeAPIErr(w, aerr)
		return
	}
	status := http.StatusCreated
	if res.Replayed {
		status = http.StatusOK
	} else {
		s.mgmtAudit(r, c, "token_api.order", res.Order.ID, status, map[string]string{
			"package_id": res.Order.TokenPackageID, "token_key_id": res.KeyID,
			"new_key":        strconv.FormatBool(res.Order.TokenNewKey),
			"amount_idr":     strconv.FormatInt(res.Order.AmountIDR, 10),
			"balance_micros": strconv.FormatInt(res.Order.BalanceMicros, 10),
		})
	}
	writeJSON(w, status, s.balanceOrderResponseOf(r.Context(), res))
}

func (s *Server) mgmtListOrders(w http.ResponseWriter, r *http.Request) {
	c, ok := mgmtRequest(w, r)
	if !ok {
		return
	}
	cursor, limit, aerr := listParams(r)
	if aerr == nil {
		var page tokenOrderPage
		if page, aerr = s.listTokenOrders(r.Context(), c.User.GoogleSub, cursor, limit); aerr == nil {
			writeJSON(w, http.StatusOK, page)
			return
		}
	}
	writeAPIErr(w, aerr)
}

func (s *Server) mgmtListKeys(w http.ResponseWriter, r *http.Request) {
	c, ok := mgmtRequest(w, r)
	if !ok {
		return
	}
	cursor, limit, aerr := listParams(r)
	if aerr == nil {
		var page tokenKeyPage
		if page, aerr = s.listTokenKeys(r.Context(), c.User.GoogleSub, r.URL.Query().Get("q"), cursor, limit); aerr == nil {
			writeJSON(w, http.StatusOK, page)
			return
		}
	}
	writeAPIErr(w, aerr)
}

func (s *Server) mgmtGetKey(w http.ResponseWriter, r *http.Request) {
	c, ok := mgmtRequest(w, r)
	if !ok {
		return
	}
	id, ok := mgmtKeyID(w, r)
	if !ok {
		return
	}
	v, aerr := s.tokenKeyDetail(r.Context(), c.User.GoogleSub, id)
	if aerr != nil {
		writeAPIErr(w, aerr)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) mgmtRenameKey(w http.ResponseWriter, r *http.Request) {
	c, ok := mgmtRequest(w, r)
	if !ok {
		return
	}
	id, ok := mgmtKeyID(w, r)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if !decodeMgmtJSON(w, r, &body) {
		return
	}
	v, aerr := s.renameTokenKey(r.Context(), c.User.GoogleSub, id, body.Name)
	s.writeMgmtKeyResult(w, r, c, "token_api.key.rename", id, v, aerr)
}

func (s *Server) mgmtEnableKey(w http.ResponseWriter, r *http.Request) {
	s.mgmtSetDisabled(w, r, false)
}

func (s *Server) mgmtDisableKey(w http.ResponseWriter, r *http.Request) {
	s.mgmtSetDisabled(w, r, true)
}

func (s *Server) mgmtSetDisabled(w http.ResponseWriter, r *http.Request, disabled bool) {
	c, ok := mgmtRequest(w, r)
	if !ok {
		return
	}
	action := "token_api.key.enable"
	if disabled {
		action = "token_api.key.disable"
	}
	id, ok := mgmtKeyID(w, r)
	if !ok {
		return
	}
	v, aerr := s.setTokenKeyDisabled(r.Context(), c.User.GoogleSub, id, disabled)
	s.writeMgmtKeyResult(w, r, c, action, id, v, aerr)
}

// writeMgmtKeyResult audits a key mutation and answers with the key view or
// the refusal.
func (s *Server) writeMgmtKeyResult(w http.ResponseWriter, r *http.Request, c mgmtCaller, action, id string, v tokenKeyView, aerr *apiErr) {
	if aerr != nil {
		s.mgmtAudit(r, c, action, id, aerr.Status, map[string]string{"code": aerr.Code})
		writeAPIErr(w, aerr)
		return
	}
	s.mgmtAudit(r, c, action, id, http.StatusOK, nil)
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) mgmtRotateKey(w http.ResponseWriter, r *http.Request) {
	c, ok := mgmtRequest(w, r)
	if !ok {
		return
	}
	id, ok := mgmtKeyID(w, r)
	if !ok {
		return
	}
	plaintext, aerr := s.rotateTokenKey(r.Context(), c.User.GoogleSub, id)
	if aerr != nil {
		s.mgmtAudit(r, c, "token_api.key.rotate", id, aerr.Status, map[string]string{"code": aerr.Code})
		writeAPIErr(w, aerr)
		return
	}
	s.mgmtAudit(r, c, "token_api.key.rotate", id, http.StatusOK, nil)
	writeJSON(w, http.StatusOK, map[string]string{"key": plaintext})
}

func (s *Server) mgmtDeleteKey(w http.ResponseWriter, r *http.Request) {
	c, ok := mgmtRequest(w, r)
	if !ok {
		return
	}
	id, ok := mgmtKeyID(w, r)
	if !ok {
		return
	}
	if aerr := s.deleteTokenKey(r.Context(), c.User.GoogleSub, id); aerr != nil {
		s.mgmtAudit(r, c, "token_api.key.delete", id, aerr.Status, map[string]string{"code": aerr.Code})
		writeAPIErr(w, aerr)
		return
	}
	s.mgmtAudit(r, c, "token_api.key.delete", id, http.StatusOK, nil)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
}
