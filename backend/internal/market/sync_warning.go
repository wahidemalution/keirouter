package market

// SyncWarning is returned by a market sync that wrote its chain prices but
// had to work around a problem an admin should see, such as a safety margin
// priced from a stand-in. Callers record it in LastFetchError while still
// counting the sync as done.
type SyncWarning struct {
	Msg string
}

func (w *SyncWarning) Error() string { return w.Msg }
