package gateway

import "context"

// MigrateTokenKeys brings token key ownership up to date at startup:
// migration 0076 moved token subscriptions into token_keys and gave each
// family balance its owner key, but a database restored from an older backup
// has neither, and a build that still wrote token_subscriptions may have
// renewed a subscription after the copy. It copies any subscription without
// a token key, re-syncs a key whose subscription is newer, and gives any
// owner-less balance its user's key. Running it again changes nothing. It
// runs before anything reads token keys.
func (s *Server) MigrateTokenKeys(ctx context.Context) error {
	copied, synced, owned, err := s.db.TokenKeys().HealFromSubscriptions(ctx)
	if err != nil {
		return err
	}
	if copied > 0 || synced > 0 || owned > 0 {
		s.log.Info("token keys: healed data from before token keys",
			"keys_copied", copied, "keys_synced", synced, "balances_owned", owned)
	}
	s.invalidateAllTokenSubs()
	return nil
}

// MigrateTokenData runs the startup token data moves in order: token keys
// first, then the family move, which reads them. When the token key heal
// fails, the family move is skipped for this start, so it never runs on keys
// that are not healed; both retry on the next start. Failures are logged and
// the server keeps serving.
func (s *Server) MigrateTokenData(ctx context.Context) {
	if err := s.MigrateTokenKeys(ctx); err != nil {
		s.log.Error("token keys: startup migration failed; token families skipped; both retry on next start", "err", err)
		return
	}
	s.MigrateTokenFamilies(ctx)
}
