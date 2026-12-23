package gateway

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"

	"github.com/mydisha/keirouter/backend/internal/audit"
	"github.com/mydisha/keirouter/backend/internal/store"
)

// The portal's token key, order and management key routes. They are thin
// wrappers over the services the management API uses (token_keys_service.go),
// acting for the portal session's user.

// maxManagementKeys is how many management keys a portal user may hold.
const maxManagementKeys = 2

var errPortalSessionRequired = newAPIErr(http.StatusUnauthorized, "unauthorized", "portal session required")

// mountPortalTokenRoutes registers the token routes on a router that
// already runs portalSessionMiddleware.
func (s *Server) mountPortalTokenRoutes(r chi.Router) {
	r.Get("/portal/api/token", s.handlePortalTokenStatus)
	r.Get("/portal/api/token/keys", s.handlePortalListTokenKeys)
	r.Get("/portal/api/token/keys/{id}", s.handlePortalGetTokenKey)
	r.Get("/portal/api/token/quote", s.handlePortalTokenQuote)
	r.Get("/portal/api/token/orders", s.handlePortalListTokenOrders)
	r.Get("/portal/api/token/usage", s.handlePortalTokenUsage)
	r.Get("/portal/api/management-keys", s.handlePortalListManagementKeys)
	r.Group(func(r chi.Router) {
		r.Use(s.portalWriteGuard)
		r.Patch("/portal/api/token/keys/{id}", s.handlePortalRenameTokenKey)
		r.Post("/portal/api/token/keys/{id}/enable", s.handlePortalEnableTokenKey)
		r.Post("/portal/api/token/keys/{id}/disable", s.handlePortalDisableTokenKey)
		r.Post("/portal/api/token/keys/{id}/rotate", s.handlePortalRotateTokenKey)
		r.Post("/portal/api/token/keys/{id}/reveal", s.handlePortalRevealTokenKey)
		r.Delete("/portal/api/token/keys/{id}", s.handlePortalDeleteTokenKey)
		r.Post("/portal/api/token/orders", s.handlePortalCreateTokenOrder)
		r.Post("/portal/api/token/coupons/check", s.handlePortalCheckTokenCoupon)
		r.Post("/portal/api/management-keys", s.handlePortalCreateManagementKey)
		r.Post("/portal/api/management-keys/{id}/rotate", s.handlePortalRotateManagementKey)
		r.Delete("/portal/api/management-keys/{id}", s.handlePortalDeleteManagementKey)
	})
}

// portalWriteGuard refuses cross-site requests on the routes that spend
// the balance, mint or reveal keys, or change them. SameSite=Lax alone is
// not enough: hosting instances live on subdomains of the same site, so a
// page there could post with the user's cookie. The rule follows
// imageWriteAllowed, adjusted for the bodyless POSTs and DELETEs the portal
// sends for key actions:
//   - a request with a body must send it as application/json, which a
//     cross-site page cannot do without a preflight;
//   - an Origin header, when present, must name this server;
//   - a request that is not application/json must carry that Origin, as
//     every browser does on a POST or DELETE, so a simple cross-site
//     request without one is refused too.
func (s *Server) portalWriteGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		isJSON := err == nil && mt == "application/json"
		if r.ContentLength != 0 && !isJSON {
			writeAPIErr(w, newAPIErr(http.StatusUnsupportedMediaType, "json_required", "send the body as application/json"))
			return
		}
		origin := r.Header.Get("Origin")
		if origin == "" && isJSON {
			next.ServeHTTP(w, r)
			return
		}
		if origin != "" {
			if u, err := url.Parse(origin); err == nil && u.Host != "" && slices.Contains(s.portalOriginHosts(r), strings.ToLower(u.Host)) {
				next.ServeHTTP(w, r)
				return
			}
		}
		writeAPIErr(w, newAPIErr(http.StatusForbidden, "bad_origin", "this request must come from the portal"))
	})
}

// portalSessionSub returns the google sub of the portal session, writing 401
// without one.
func (s *Server) portalSessionSub(w http.ResponseWriter, r *http.Request) (string, bool) {
	sessionSub, ok := s.portalSubject(r)
	if !ok {
		writeAPIErr(w, errPortalSessionRequired)
		return "", false
	}
	return portalGoogleSub(sessionSub), true
}

// portalSessionUser returns the portal session's user. A user who has not
// claimed a PAYG key has no row yet and gets 409 payg_key_disabled.
func (s *Server) portalSessionUser(w http.ResponseWriter, r *http.Request) (store.PortalUser, bool) {
	sub, ok := s.portalSessionSub(w, r)
	if !ok {
		return store.PortalUser{}, false
	}
	u, err := s.db.PortalUsers().GetBySub(r.Context(), sub)
	if errors.Is(err, store.ErrNotFound) {
		writeAPIErr(w, newAPIErr(http.StatusConflict, "payg_key_disabled", "claim a PAYG key first"))
		return store.PortalUser{}, false
	}
	if err != nil {
		writeAPIErr(w, s.internalAPIErr(err))
		return store.PortalUser{}, false
	}
	return u, true
}

// portalAudit records a portal mutation, attributed to the portal session
// (hashed, never the token itself). details must never hold a key plaintext.
func (s *Server) portalAudit(r *http.Request, sub, action, resourceType, resourceID string, status int, details map[string]string) {
	actor := ""
	if tok := portalSessionToken(r); tok != "" {
		actor = sessionActor(tok)
	}
	s.recordTokenAudit(r, audit.ActorPortal, actor, sub, action, resourceType, resourceID, status, details)
}

// handlePortalTokenStatus returns the counts the portal menu shows: the
// user's token keys and how many of them are active (enabled, with a running
// family balance).
func (s *Server) handlePortalTokenStatus(w http.ResponseWriter, r *http.Request) {
	sub, ok := s.portalSessionSub(w, r)
	if !ok {
		return
	}
	total, active, err := s.db.TokenKeys().CountsBySub(r.Context(), sub, time.Now())
	if err != nil {
		writeAPIErr(w, s.internalAPIErr(err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"token_keys": total, "active_keys": active})
}

func (s *Server) handlePortalListTokenKeys(w http.ResponseWriter, r *http.Request) {
	sub, ok := s.portalSessionSub(w, r)
	if !ok {
		return
	}
	cursor, limit, aerr := listParams(r)
	if aerr == nil {
		var page tokenKeyPage
		if page, aerr = s.listTokenKeys(r.Context(), sub, r.URL.Query().Get("q"), cursor, limit); aerr == nil {
			writeJSON(w, http.StatusOK, page)
			return
		}
	}
	writeAPIErr(w, aerr)
}

func (s *Server) handlePortalGetTokenKey(w http.ResponseWriter, r *http.Request) {
	sub, ok := s.portalSessionSub(w, r)
	if !ok {
		return
	}
	id, ok := mgmtKeyID(w, r)
	if !ok {
		return
	}
	v, aerr := s.tokenKeyDetail(r.Context(), sub, id)
	if aerr != nil {
		writeAPIErr(w, aerr)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handlePortalRenameTokenKey(w http.ResponseWriter, r *http.Request) {
	sub, ok := s.portalSessionSub(w, r)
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
	v, aerr := s.renameTokenKey(r.Context(), sub, id, body.Name)
	s.writePortalKeyResult(w, r, sub, "portal.token_key.rename", id, v, aerr)
}

func (s *Server) handlePortalEnableTokenKey(w http.ResponseWriter, r *http.Request) {
	s.portalSetTokenKeyDisabled(w, r, false)
}

func (s *Server) handlePortalDisableTokenKey(w http.ResponseWriter, r *http.Request) {
	s.portalSetTokenKeyDisabled(w, r, true)
}

func (s *Server) portalSetTokenKeyDisabled(w http.ResponseWriter, r *http.Request, disabled bool) {
	sub, ok := s.portalSessionSub(w, r)
	if !ok {
		return
	}
	id, ok := mgmtKeyID(w, r)
	if !ok {
		return
	}
	action := "portal.token_key.enable"
	if disabled {
		action = "portal.token_key.disable"
	}
	v, aerr := s.setTokenKeyDisabled(r.Context(), sub, id, disabled)
	s.writePortalKeyResult(w, r, sub, action, id, v, aerr)
}

// writePortalKeyResult audits a token key mutation and answers with the key
// view or the refusal.
func (s *Server) writePortalKeyResult(w http.ResponseWriter, r *http.Request, sub, action, id string, v tokenKeyView, aerr *apiErr) {
	if aerr != nil {
		s.portalAudit(r, sub, action, "token_keys", id, aerr.Status, map[string]string{"code": aerr.Code})
		writeAPIErr(w, aerr)
		return
	}
	s.portalAudit(r, sub, action, "token_keys", id, http.StatusOK, nil)
	writeJSON(w, http.StatusOK, v)
}

// handlePortalRotateTokenKey replaces a token key's secret and returns the
// new plaintext; the old key stops at once.
func (s *Server) handlePortalRotateTokenKey(w http.ResponseWriter, r *http.Request) {
	sub, ok := s.portalSessionSub(w, r)
	if !ok {
		return
	}
	id, ok := mgmtKeyID(w, r)
	if !ok {
		return
	}
	plaintext, aerr := s.rotateTokenKey(r.Context(), sub, id)
	s.writePortalSecret(w, r, sub, "portal.token_key.rotate", "token_keys", id, plaintext, aerr)
}

// handlePortalRevealTokenKey opens the sealed copy of one of the user's
// token keys.
func (s *Server) handlePortalRevealTokenKey(w http.ResponseWriter, r *http.Request) {
	sub, ok := s.portalSessionSub(w, r)
	if !ok {
		return
	}
	id, ok := mgmtKeyID(w, r)
	if !ok {
		return
	}
	plaintext, aerr := s.revealTokenKey(r.Context(), sub, id)
	s.writePortalSecret(w, r, sub, "portal.token_key.reveal", "token_keys", id, plaintext, aerr)
}

// revealTokenKey returns the plaintext of sub's token key keyID from its
// sealed copy; a key made before copies were sealed cannot be revealed.
func (s *Server) revealTokenKey(ctx context.Context, sub, keyID string) (string, *apiErr) {
	tk, _, aerr := s.ownedTokenKey(ctx, sub, keyID)
	if aerr != nil {
		return "", aerr
	}
	if tk.SealedKey.WrappedDEK == "" || tk.SealedKey.Ciphertext == "" {
		return "", newAPIErr(http.StatusNotFound, "key_not_revealable", "this key cannot be revealed; rotate it to get a new one you can reveal later")
	}
	if s.vault == nil {
		return "", s.internalAPIErr(errors.New("token: reveal without a vault"))
	}
	plaintext, err := s.vault.Sealer().OpenString(tk.SealedKey)
	if err != nil {
		return "", s.internalAPIErr(err)
	}
	return plaintext, nil
}

// writePortalSecret audits a request that hands out a key plaintext and
// answers {key} uncached, or the refusal. The plaintext is never audited.
func (s *Server) writePortalSecret(w http.ResponseWriter, r *http.Request, sub, action, resourceType, id, plaintext string, aerr *apiErr) {
	if aerr != nil {
		s.portalAudit(r, sub, action, resourceType, id, aerr.Status, map[string]string{"code": aerr.Code})
		writeAPIErr(w, aerr)
		return
	}
	s.portalAudit(r, sub, action, resourceType, id, http.StatusOK, nil)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{"key": plaintext})
}

func (s *Server) handlePortalDeleteTokenKey(w http.ResponseWriter, r *http.Request) {
	sub, ok := s.portalSessionSub(w, r)
	if !ok {
		return
	}
	id, ok := mgmtKeyID(w, r)
	if !ok {
		return
	}
	if aerr := s.deleteTokenKey(r.Context(), sub, id); aerr != nil {
		s.portalAudit(r, sub, "portal.token_key.delete", "token_keys", id, aerr.Status, map[string]string{"code": aerr.Code})
		writeAPIErr(w, aerr)
		return
	}
	s.portalAudit(r, sub, "portal.token_key.delete", "token_keys", id, http.StatusOK, nil)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
}

func (s *Server) handlePortalTokenQuote(w http.ResponseWriter, r *http.Request) {
	u, ok := s.portalSessionUser(w, r)
	if !ok {
		return
	}
	q, aerr := s.quoteTokenOrder(r.Context(), u.GoogleSub, r.URL.Query().Get("package_id"), "")
	if aerr != nil {
		writeAPIErr(w, aerr)
		return
	}
	writeJSON(w, http.StatusOK, q.json())
}

// handlePortalListTokenOrders lists the user's token package orders, newest
// first, paged.
func (s *Server) handlePortalListTokenOrders(w http.ResponseWriter, r *http.Request) {
	sub, ok := s.portalSessionSub(w, r)
	if !ok {
		return
	}
	cursor, limit, aerr := listParams(r)
	if aerr == nil {
		var page tokenOrderPage
		if page, aerr = s.listTokenOrders(r.Context(), sub, cursor, limit); aerr == nil {
			writeJSON(w, http.StatusOK, page)
			return
		}
	}
	writeAPIErr(w, aerr)
}

// handlePortalTokenUsage returns usage for one of the user's token keys
// (key_id, else the oldest), in the shape handlePortalUsage returns for the
// PAYG key. family_id narrows the recent requests to one family the key
// holds.
func (s *Server) handlePortalTokenUsage(w http.ResponseWriter, r *http.Request) {
	sub, ok := s.portalSessionSub(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var tk store.TokenKey
	if keyID := strings.TrimSpace(r.URL.Query().Get("key_id")); keyID != "" {
		var aerr *apiErr
		if tk, _, aerr = s.ownedTokenKey(ctx, sub, keyID); aerr != nil {
			writeAPIErr(w, aerr)
			return
		}
	} else {
		var err error
		tk, err = s.oldestTokenKey(ctx, sub)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusConflict, "no token key")
			return
		}
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to load token package")
			return
		}
	}
	familyID := strings.TrimSpace(r.URL.Query().Get("family_id"))
	if familyID != "" {
		bals, err := s.db.TokenFamilyBalances().ListByKey(ctx, tk.KeyID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to load token package")
			return
		}
		if !slices.ContainsFunc(bals, func(b store.TokenFamilyBalance) bool { return b.FamilyID == familyID }) {
			writeError(w, http.StatusNotFound, "no balance in this family")
			return
		}
	}
	s.writePortalKeyUsageFamily(w, r, tk.KeyID, true, familyID)
}

// managementKeyView is a management key as the portal shows it. It never
// carries the plaintext, which is shown once at create and at rotate.
type managementKeyView struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Display       string  `json:"display"`
	Disabled      bool    `json:"disabled"`
	AdminDisabled bool    `json:"admin_disabled"`
	LastUsedAt    *string `json:"last_used_at"`
	CreatedAt     string  `json:"created_at"`
}

func managementKeyViewOf(mk store.ManagementKey, key store.APIKey) managementKeyView {
	v := managementKeyView{
		ID: mk.KeyID, Name: mk.Name, Display: key.Display, Disabled: key.Disabled,
		AdminDisabled: mk.AdminDisabled, CreatedAt: mk.CreatedAt.UTC().Format(time.RFC3339),
	}
	if key.LastUsedAt != nil && !key.LastUsedAt.IsZero() {
		at := key.LastUsedAt.UTC().Format(time.RFC3339)
		v.LastUsedAt = &at
	}
	return v
}

// listManagementKeys returns sub's management keys, oldest first.
func (s *Server) listManagementKeys(ctx context.Context, sub string) ([]managementKeyView, *apiErr) {
	mks, err := s.db.ManagementKeys().ListBySub(ctx, sub)
	if err != nil {
		return nil, s.internalAPIErr(err)
	}
	out := make([]managementKeyView, 0, len(mks))
	for _, mk := range mks {
		key, err := s.identity.Get(ctx, mk.KeyID)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, s.internalAPIErr(err)
		}
		out = append(out, managementKeyViewOf(mk, key))
	}
	return out, nil
}

// ownedManagementKey returns sub's management key keyID with its api key,
// or 404 key_not_found when keyID is not a management key of sub.
func (s *Server) ownedManagementKey(ctx context.Context, sub, keyID string) (store.ManagementKey, store.APIKey, *apiErr) {
	if !validClientID(keyID) {
		return store.ManagementKey{}, store.APIKey{}, errKeyNotFound
	}
	mk, err := s.db.ManagementKeys().Get(ctx, keyID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && mk.GoogleSub != sub) {
		return store.ManagementKey{}, store.APIKey{}, errKeyNotFound
	}
	if err != nil {
		return store.ManagementKey{}, store.APIKey{}, s.internalAPIErr(err)
	}
	key, err := s.identity.Get(ctx, keyID)
	if errors.Is(err, store.ErrNotFound) {
		return store.ManagementKey{}, store.APIKey{}, errKeyNotFound
	}
	if err != nil {
		return store.ManagementKey{}, store.APIKey{}, s.internalAPIErr(err)
	}
	return mk, key, nil
}

// managementKeyCreated answers a create: the plaintext, shown this once,
// beside the key's view.
type managementKeyCreated struct {
	Key string `json:"key"`
	managementKeyView
}

// createManagementKey issues a management key for user. The count and the
// insert run under a per-user lock (in process, and an advisory lock on
// Postgres), so concurrent creates never pass maxManagementKeys. Only the
// key's hashes are stored; the plaintext is returned once and never sealed.
func (s *Server) createManagementKey(ctx context.Context, user store.PortalUser, name string) (managementKeyCreated, *apiErr) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxTokenKeyNameLen || !cleanClientText(name) {
		return managementKeyCreated{}, errInvalidKeyName
	}
	lock := "mgmt:" + user.GoogleSub
	unlock := s.lockCreditOrders(lock)
	defer unlock()
	issued, err := s.identity.Generate(store.DefaultTenantID, "", "mgmt:"+user.Email)
	if err != nil {
		return managementKeyCreated{}, s.internalAPIErr(err)
	}
	issued.Record.Scopes = store.ScopeTokenManagement
	now := time.Now()
	mk := store.ManagementKey{KeyID: issued.Record.ID, GoogleSub: user.GoogleSub, Name: name, CreatedAt: now}

	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return managementKeyCreated{}, s.internalAPIErr(err)
	}
	defer func() { _ = tx.Rollback() }()
	if s.budgets != nil {
		if err := s.budgets.LockKeyTopup(ctx, tx, lock); err != nil {
			return managementKeyCreated{}, s.internalAPIErr(err)
		}
	}
	n, err := s.db.ManagementKeys().CountBySubOnTx(ctx, tx, user.GoogleSub)
	if err != nil {
		return managementKeyCreated{}, s.internalAPIErr(err)
	}
	if n >= maxManagementKeys {
		return managementKeyCreated{}, newAPIErr(http.StatusConflict, "management_key_limit", "you already have 2 management keys, the most allowed; delete one first")
	}
	if err := s.identity.Keys().CreateOnTx(ctx, tx, issued.Record); err != nil {
		return managementKeyCreated{}, s.internalAPIErr(err)
	}
	if err := s.db.ManagementKeys().CreateOnTx(ctx, tx, mk); err != nil {
		return managementKeyCreated{}, s.internalAPIErr(err)
	}
	if err := tx.Commit(); err != nil {
		return managementKeyCreated{}, s.internalAPIErr(err)
	}
	return managementKeyCreated{Key: issued.Plaintext, managementKeyView: managementKeyViewOf(mk, issued.Record)}, nil
}

// rotateManagementKey replaces the secret of sub's management key keyID and
// returns the new plaintext once. The old key stops at once. A key an admin
// disabled stays disabled.
func (s *Server) rotateManagementKey(ctx context.Context, sub, keyID string) (string, *apiErr) {
	_, key, aerr := s.ownedManagementKey(ctx, sub, keyID)
	if aerr != nil {
		return "", aerr
	}
	issued, err := s.rotateKeyMaterial(ctx, key)
	if errors.Is(err, store.ErrNotFound) {
		return "", errKeyNotFound
	}
	if err != nil {
		return "", s.internalAPIErr(err)
	}
	return issued.Plaintext, nil
}

// deleteManagementKey deletes sub's management key keyID: its row and its
// api key in one transaction, so a failure leaves the key whole, then drops
// the auth cache so it stops at once.
func (s *Server) deleteManagementKey(ctx context.Context, sub, keyID string) *apiErr {
	if _, _, aerr := s.ownedManagementKey(ctx, sub, keyID); aerr != nil {
		return aerr
	}
	tx, err := s.db.SQL().BeginTx(ctx, nil)
	if err != nil {
		return s.internalAPIErr(err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.db.ManagementKeys().DeleteOnTx(ctx, tx, keyID); err != nil && !errors.Is(err, store.ErrNotFound) {
		return s.internalAPIErr(err)
	}
	if err := s.identity.Keys().DeleteOnTx(ctx, tx, keyID); err != nil && !errors.Is(err, store.ErrNotFound) {
		return s.internalAPIErr(err)
	}
	if err := tx.Commit(); err != nil {
		return s.internalAPIErr(err)
	}
	s.identity.InvalidateAuthCacheForKey(keyID)
	return nil
}

func (s *Server) handlePortalListManagementKeys(w http.ResponseWriter, r *http.Request) {
	sub, ok := s.portalSessionSub(w, r)
	if !ok {
		return
	}
	keys, aerr := s.listManagementKeys(r.Context(), sub)
	if aerr != nil {
		writeAPIErr(w, aerr)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

// handlePortalCreateManagementKey creates a management key. The body must
// carry acknowledged: true, the user's confirmation that the key is shown
// once and spends their balance.
func (s *Server) handlePortalCreateManagementKey(w http.ResponseWriter, r *http.Request) {
	u, ok := s.portalSessionUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Name         string `json:"name"`
		Acknowledged bool   `json:"acknowledged"`
	}
	if !decodeMgmtJSON(w, r, &body) {
		return
	}
	const action = "portal.management_key.create"
	if !body.Acknowledged {
		aerr := newAPIErr(http.StatusBadRequest, "acknowledgement_required", "confirm that you will store the key safely; it is shown once")
		s.portalAudit(r, u.GoogleSub, action, "management_keys", "", aerr.Status, map[string]string{"code": aerr.Code})
		writeAPIErr(w, aerr)
		return
	}
	out, aerr := s.createManagementKey(r.Context(), u, body.Name)
	if aerr != nil {
		s.portalAudit(r, u.GoogleSub, action, "management_keys", "", aerr.Status, map[string]string{"code": aerr.Code})
		writeAPIErr(w, aerr)
		return
	}
	s.portalAudit(r, u.GoogleSub, action, "management_keys", out.ID, http.StatusCreated, nil)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) handlePortalRotateManagementKey(w http.ResponseWriter, r *http.Request) {
	sub, ok := s.portalSessionSub(w, r)
	if !ok {
		return
	}
	id, ok := mgmtKeyID(w, r)
	if !ok {
		return
	}
	plaintext, aerr := s.rotateManagementKey(r.Context(), sub, id)
	s.writePortalSecret(w, r, sub, "portal.management_key.rotate", "management_keys", id, plaintext, aerr)
}

func (s *Server) handlePortalDeleteManagementKey(w http.ResponseWriter, r *http.Request) {
	sub, ok := s.portalSessionSub(w, r)
	if !ok {
		return
	}
	id, ok := mgmtKeyID(w, r)
	if !ok {
		return
	}
	const action = "portal.management_key.delete"
	if aerr := s.deleteManagementKey(r.Context(), sub, id); aerr != nil {
		s.portalAudit(r, sub, action, "management_keys", id, aerr.Status, map[string]string{"code": aerr.Code})
		writeAPIErr(w, aerr)
		return
	}
	s.portalAudit(r, sub, action, "management_keys", id, http.StatusOK, nil)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
}
