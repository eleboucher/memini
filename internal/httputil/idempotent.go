package httputil

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
)

// idempotencyHeader is the header net/http looks for when deciding whether a
// request with a body may be sent again (Request.isReplayable).
const idempotencyHeader = "X-Idempotency-Key"

// ReplayablePOST wraps rt so that a POST whose body can be re-read carries an
// idempotency key. net/http then resends it on a fresh connection when the
// pooled one it picked turns out to have been closed by the peer before any
// response arrived, instead of failing the call. Use it only for calls that
// are safe to repeat, such as embeddings and reranking.
func ReplayablePOST(rt http.RoundTripper) http.RoundTripper {
	return replayable{rt}
}

type replayable struct{ next http.RoundTripper }

func (r replayable) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodPost || req.GetBody == nil ||
		req.Header.Get(idempotencyHeader) != "" || req.Header.Get("Idempotency-Key") != "" {
		return r.next.RoundTrip(req)
	}
	var key [16]byte
	if _, err := rand.Read(key[:]); err != nil {
		return r.next.RoundTrip(req)
	}
	// A RoundTripper must not modify the caller's request.
	clone := req.Clone(req.Context())
	clone.Header.Set(idempotencyHeader, hex.EncodeToString(key[:]))
	return r.next.RoundTrip(clone)
}
