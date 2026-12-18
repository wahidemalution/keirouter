package costlookup

import (
	"time"

	"github.com/mydisha/keirouter/backend/internal/store"
)

// fingerprintWindow is how far apart (seconds) a row and a log entry may be
// created and still match on model and token counts.
const fingerprintWindow = 10

// Pair is a usage row and the log entry that priced it.
type Pair struct {
	Row  store.ReconcileRow
	Item LogItem
}

// Match pairs rows with log entries; each entry is used at most once. A row
// carrying the provider's request id matches only the entry with that id. A
// row without one matches the nearest unused entry with the same model and
// token counts created within fingerprintWindow seconds, rows taken in the
// order given (oldest first). Entries left over are returned as unmatched.
func Match(rows []store.ReconcileRow, items []LogItem) (pairs []Pair, unmatched []LogItem) {
	used := make([]bool, len(items))
	byID := make(map[string]int, len(items))
	for i, it := range items {
		if it.RequestID != "" {
			byID[it.RequestID] = i
		}
	}
	matched := make([]bool, len(rows))
	for ri, r := range rows {
		if r.UpstreamRequestID == "" {
			continue
		}
		if i, ok := byID[r.UpstreamRequestID]; ok && !used[i] {
			used[i] = true
			matched[ri] = true
			pairs = append(pairs, Pair{Row: r, Item: items[i]})
		}
	}
	for ri, r := range rows {
		if matched[ri] || r.UpstreamRequestID != "" {
			continue
		}
		best, bestDist := -1, int64(fingerprintWindow+1)
		for i, it := range items {
			if used[i] || it.ModelName != r.Model || it.PromptTokens != r.PromptTokens ||
				it.CompletionTokens != r.CompletionTokens {
				continue
			}
			d := it.CreatedAt - r.CreatedAt.Unix()
			if d < 0 {
				d = -d
			}
			if d <= fingerprintWindow && d < bestDist {
				best, bestDist = i, d
			}
		}
		if best >= 0 {
			used[best] = true
			pairs = append(pairs, Pair{Row: r, Item: items[best]})
		}
	}
	for i, it := range items {
		if !used[i] {
			unmatched = append(unmatched, it)
		}
	}
	return pairs, unmatched
}

// MatchByOutput pairs rows that carry no request id on model, output tokens
// and creation time, for logs whose prompt count leaves out cached input
// (new-api sites serving Anthropic-format requests). Output alone is a weaker
// fingerprint, so a pair needs the row and the entry to fit only each other.
// items must hold every unused entry created from completeFrom on; rows whose
// window reaches further back are not paired, as a rival entry may be missing.
// Rows created after before still compete but are not paired: a rival row or
// entry may not have shown up yet.
func MatchByOutput(rows []store.ReconcileRow, items []LogItem, completeFrom, before time.Time) (pairs []Pair, unmatched []LogItem) {
	rowFits, rowItem := make([]int, len(rows)), make([]int, len(rows))
	itemFits := make([]int, len(items))
	for ri, r := range rows {
		if r.UpstreamRequestID != "" || r.CompletionTokens <= 0 {
			continue
		}
		for i, it := range items {
			d := it.CreatedAt - r.CreatedAt.Unix()
			if it.ModelName != r.Model || it.CompletionTokens != r.CompletionTokens ||
				it.PromptTokens > r.PromptTokens || d < -fingerprintWindow || d > fingerprintWindow {
				continue
			}
			rowFits[ri]++
			rowItem[ri] = i
			itemFits[i]++
		}
	}
	earliest := completeFrom.Add(fingerprintWindow * time.Second)
	used := make([]bool, len(items))
	for ri, r := range rows {
		i := rowItem[ri]
		if rowFits[ri] != 1 || itemFits[i] != 1 || r.CreatedAt.Before(earliest) || r.CreatedAt.After(before) {
			continue
		}
		used[i] = true
		pairs = append(pairs, Pair{Row: r, Item: items[i]})
	}
	for i, it := range items {
		if !used[i] {
			unmatched = append(unmatched, it)
		}
	}
	return pairs, unmatched
}
