package gateway

import (
	"io"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestUnbilledMediaRoutesClosedForAPIKeys: these routes never reserve, debit
// or meter (SEC-MEDIA-NO-DEBIT). Image understanding even falls back to a
// plain chat call, which made it free unlimited chat. Every API key is
// refused before any upstream call.
func TestUnbilledMediaRoutesClosedForAPIKeys(t *testing.T) {
	var upstream atomic.Int32
	inner := imageUpstream()
	h := newE2E(t, func(w http.ResponseWriter, r *http.Request) {
		upstream.Add(1)
		inner(w, r)
	})
	cases := []struct{ path, body string }{
		{"/v1/images/understanding", `{"model":"openai/gpt-4o","prompt":"say hi","images":["data:image/png;base64,iVBORw0KGgo="],"max_tokens":32000}`},
		{"/v1/embeddings", `{"model":"openai/text-embedding-3-small","input":"hi"}`},
		{"/v1/audio/speech", `{"model":"openai/tts-1","input":"hi","voice":"alloy"}`},
		{"/v1/audio/transcriptions", `{"model":"openai/whisper-1"}`},
		{"/v1/videos/generations", `{"model":"openai/sora","prompt":"a cat"}`},
		{"/v1/search", `{"model":"openai/search","query":"hi"}`},
		{"/v1/web/fetch", `{"model":"openai/fetch","url":"https://example.com"}`},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			resp := h.post(t, tc.path, tc.body, h.apiKey)
			defer resp.Body.Close()
			_, _ = io.ReadAll(resp.Body)
			require.Equal(t, http.StatusForbidden, resp.StatusCode)
		})
	}
	require.Equal(t, int32(0), upstream.Load(), "no upstream call for a refused route")
}
