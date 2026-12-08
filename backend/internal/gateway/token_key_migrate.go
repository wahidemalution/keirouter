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
