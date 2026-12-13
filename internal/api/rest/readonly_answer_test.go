package rest_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/eleboucher/memini/internal/api/rest"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store"
)

func answerKeys(t *testing.T, deny bool) http.Handler {
	t.Helper()
	h, ks := newServerWithAuth(t, "env-key", func(c *rest.AuthConfig) { c.ReadOnlyDenyAnswer = deny },
		service.WithAnswerer(answerStub{resp: "an answer"}))
	putKeys(t, ks,
		store.APIKey{Name: "ci", Hash: hashOf("tok-ci"), ReadOnly: true},
		store.APIKey{Name: "bot", Hash: hashOf("tok-bot")})
	return h
}

func TestReadOnlyKeyReachesAnswerByDefault(t *testing.T) {
	h := answerKeys(t, false)
	ro := do(t, h, http.MethodPost, "/v1/answer", "proj", "tok-ci", map[string]any{"query": "x"})
	rw := do(t, h, http.MethodPost, "/v1/answer", "proj", "tok-bot", map[string]any{"query": "x"})
	if ro.Code != http.StatusOK {
		t.Fatalf("read-only key on /v1/answer with the setting unset: want 200, got %d (%s)", ro.Code, ro.Body)
	}
	if ro.Code != rw.Code || ro.Body.String() != rw.Body.String() {
		t.Fatalf("read-only and read-write keys must get the same answer response by default: %d %q vs %d %q",
			ro.Code, ro.Body, rw.Code, rw.Body)
	}
}

func TestReadOnlyDenyAnswer(t *testing.T) {
	h := answerKeys(t, true)
	for _, path := range []string{"/v1/answer", "/v1/answer/"} {
		rec := do(t, h, http.MethodPost, path, "proj", "tok-ci", map[string]any{"query": "x"})
		if rec.Code == http.StatusNotFound {
			continue // the trailing-slash form is not routed at all
		}
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "read-only") {
			t.Errorf("read-only key on %s: want 403 naming the read-only credential, got %d (%s)", path, rec.Code, rec.Body)
		}
	}
	// Everything else a read-only key could do before still works.
	if rec := do(t, h, http.MethodPost, "/v1/search", "proj", "tok-ci", map[string]any{"query": "x"}); rec.Code != http.StatusOK {
		t.Errorf("read-only key on /v1/search: want 200, got %d (%s)", rec.Code, rec.Body)
	}
	// Keys that are not read-only are untouched.
	for _, tok := range []string{"tok-bot", "env-key"} {
		if rec := do(t, h, http.MethodPost, "/v1/answer", "proj", tok, map[string]any{"query": "x"}); rec.Code != http.StatusOK {
			t.Errorf("%s on /v1/answer: want 200, got %d (%s)", tok, rec.Code, rec.Body)
		}
	}
}
