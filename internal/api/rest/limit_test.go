package rest_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/eleboucher/memini/internal/api/rest"
	"github.com/eleboucher/memini/internal/apiauth"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store"
)

var limitKeys = []store.APIKey{
	{Name: "a", Hash: hashOf("tok-a")},
	{Name: "b", Hash: hashOf("tok-b")},
}

func search(t *testing.T, h http.Handler, token string) *httptest.ResponseRecorder {
	t.Helper()
	return do(t, h, http.MethodPost, "/v1/search", "proj", token, map[string]any{"query": "x"})
}

func TestNoLimiterLeavesNoTrace(t *testing.T) {
	h, ks := newServerWithAuth(t, "env-key", nil)
	putKeys(t, ks, limitKeys...)
	for range 50 {
		rec := search(t, h, "tok-a")
		if rec.Code != http.StatusOK || rec.Header().Get("Retry-After") != "" {
			t.Fatalf("search with no limits set: got %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
		}
	}
}

func TestRateLimitPerKey(t *testing.T) {
	h, ks := newServerWithAuth(t, "env-key", func(c *rest.AuthConfig) { c.Limiter = apiauth.NewLimiter(0, 3) })
	putKeys(t, ks, limitKeys...)
	for i := range 3 {
		if rec := search(t, h, "tok-a"); rec.Code != http.StatusOK {
			t.Fatalf("request %d within the limit: want 200, got %d (%s)", i+1, rec.Code, rec.Body)
		}
	}
	rec := search(t, h, "tok-a")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("request over the limit: want 429, got %d (%s)", rec.Code, rec.Body)
	}
	if secs, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil || secs < 1 {
		t.Fatalf("429 must carry Retry-After in whole seconds, got %q", rec.Header().Get("Retry-After"))
	}
	// Answer counts against the same limit as search.
	if rec := do(t, h, http.MethodPost, "/v1/answer", "proj", "tok-a", map[string]any{"query": "x"}); rec.Code != http.StatusTooManyRequests {
		t.Errorf("answer after the key's limit is spent: want 429, got %d (%s)", rec.Code, rec.Body)
	}
	// Another key has its own limit.
	if rec := search(t, h, "tok-b"); rec.Code != http.StatusOK {
		t.Errorf("a different key: want 200, got %d (%s)", rec.Code, rec.Body)
	}
	// Endpoints other than recall and answer are not limited.
	for range 5 {
		if rec := do(t, h, http.MethodGet, "/v1/memories", "proj", "tok-a", nil); rec.Code != http.StatusOK {
			t.Fatalf("list is not limited: want 200, got %d (%s)", rec.Code, rec.Body)
		}
	}
}

// The env key and a server with no keys have no key name: they count as one key.
func TestRateLimitAnonymousIsOneKey(t *testing.T) {
	h, _ := newServerWithAuth(t, "", func(c *rest.AuthConfig) { c.Limiter = apiauth.NewLimiter(0, 2) })
	search(t, h, "")
	search(t, h, "")
	if rec := search(t, h, ""); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("third unauthenticated request: want 429, got %d (%s)", rec.Code, rec.Body)
	}
}

// A request refused for another reason must not count against the limit.
func TestRateLimitNotSpentByRefusedRequests(t *testing.T) {
	h, ks := newServerWithAuth(t, "env-key", func(c *rest.AuthConfig) { c.Limiter = apiauth.NewLimiter(0, 1) })
	putKeys(t, ks, limitKeys...)
	for range 3 {
		if rec := search(t, h, "wrong-token"); rec.Code != http.StatusUnauthorized {
			t.Fatalf("unknown token: want 401, got %d", rec.Code)
		}
	}
	if rec := search(t, h, "tok-a"); rec.Code != http.StatusOK {
		t.Fatalf("first real request: want 200, got %d (%s)", rec.Code, rec.Body)
	}
}

type blockingAnswerer struct {
	entered chan struct{}
	unblock chan struct{}
}

func (b blockingAnswerer) Complete(ctx context.Context, _, _ string) (string, error) {
	b.entered <- struct{}{}
	select {
	case <-b.unblock:
	case <-ctx.Done():
	}
	return "done", nil
}

func TestInFlightLimitPerKey(t *testing.T) {
	ans := blockingAnswerer{entered: make(chan struct{}, 4), unblock: make(chan struct{})}
	h, ks := newServerWithAuth(t, "env-key",
		func(c *rest.AuthConfig) { c.Limiter = apiauth.NewLimiter(1, 0) }, service.WithAnswerer(ans))
	putKeys(t, ks, limitKeys...)
	if rec := do(t, h, http.MethodPost, "/v1/memories", "proj", "tok-a", map[string]any{
		"content": "the deploy key is ed25519", "tier": "semantic",
	}); rec.Code != http.StatusCreated {
		t.Fatalf("seed: %d (%s)", rec.Code, rec.Body)
	}
	answer := func(token string) *httptest.ResponseRecorder {
		return do(t, h, http.MethodPost, "/v1/answer", "proj", token, map[string]any{"query": "which deploy key"})
	}
	first := make(chan int, 1)
	go func() { first <- answer("tok-a").Code }()
	<-ans.entered

	rec := search(t, h, "tok-a")
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("second concurrent request on the same key: want 429 with Retry-After, got %d (%s)", rec.Code, rec.Body)
	}
	if rec := search(t, h, "tok-b"); rec.Code != http.StatusOK {
		t.Fatalf("a different key while a is busy: want 200, got %d (%s)", rec.Code, rec.Body)
	}
	close(ans.unblock)
	if code := <-first; code != http.StatusOK {
		t.Fatalf("the admitted request: want 200, got %d", code)
	}
	if rec := search(t, h, "tok-a"); rec.Code != http.StatusOK {
		t.Fatalf("after the first request finished: want 200, got %d (%s)", rec.Code, rec.Body)
	}
}
