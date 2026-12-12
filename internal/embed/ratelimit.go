package embed

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
)

// RateLimitError reports that the endpoint asked the caller to back off: a 429,
// or another retryable status carrying Retry-After. RetryAfter is the wait it
// advertised, 0 when it gave none.
type RateLimitError struct {
	RetryAfter time.Duration
	Err        error
}

func (e *RateLimitError) Error() string {
	if e.Err == nil {
		return fmt.Sprintf("embed: rate limited, retry in %s", e.RetryAfter.Round(time.Second))
	}
	if e.RetryAfter > 0 {
		return fmt.Sprintf("embed: rate limited (retry after %s): %v", e.RetryAfter.Round(time.Second), e.Err)
	}
	return fmt.Sprintf("embed: rate limited: %v", e.Err)
}

func (e *RateLimitError) Unwrap() error { return e.Err }

// retryAfter reads the wait a response advertises, from Retry-After-Ms or
// Retry-After (seconds or an HTTP date), the same headers the SDK honours.
func retryAfter(h http.Header, now time.Time) time.Duration {
	if ms, err := strconv.ParseFloat(h.Get("Retry-After-Ms"), 64); err == nil && ms > 0 {
		return time.Duration(ms * float64(time.Millisecond))
	}
	v := h.Get("Retry-After")
	if secs, err := strconv.ParseFloat(v, 64); err == nil && secs > 0 {
		return time.Duration(secs * float64(time.Second))
	}
	if at, err := http.ParseTime(v); err == nil && at.After(now) {
		return at.Sub(now)
	}
	return 0
}

// backsOff reports whether res asks the client to slow down.
func backsOff(res *http.Response) bool {
	return res.StatusCode == http.StatusTooManyRequests ||
		(res.StatusCode >= http.StatusInternalServerError && retryAfter(res.Header, time.Now()) > 0)
}

// failFastOnRateLimit is SDK middleware deciding when a back-off response ends
// the call instead of being retried. The SDK on its own sleeps for Retry-After
// (up to two minutes) inside the caller's context, so a recall with a 2 second
// budget spends all of it asleep and reports a timeout.
//
//   - A caller with a fallback (WithFallback: a budgeted recall query or
//     write) is not retried at all: it falls back now and the limit gets no
//     extra load.
//   - Background work with an advertised wait is not retried here either; the
//     Gate pauses all background calls for that long and retries after.
//   - An advertised wait longer than the time the caller has left is not
//     slept through: the call would only end as a timeout.
//   - Anything else keeps the SDK's backoff: background work with no
//     advertised wait, and callers for whom an embed error is fatal.
func failFastOnRateLimit(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	res, err := next(req)
	if err != nil || res == nil || !backsOff(res) {
		return res, err
	}
	ctx := req.Context()
	wait := retryAfter(res.Header, time.Now())
	deadline, bounded := ctx.Deadline()
	switch {
	case HasFallback(ctx),
		wait > 0 && ClassOf(ctx) == ClassBackground,
		bounded && wait > time.Until(deadline):
		res.Header.Set("x-should-retry", "false")
	}
	return res, err
}

// asRateLimit turns an SDK error for a back-off response into a RateLimitError.
func asRateLimit(err error) error {
	var apiErr *openai.Error
	if !errors.As(err, &apiErr) || apiErr.Response == nil || !backsOff(apiErr.Response) {
		return err
	}
	return &RateLimitError{RetryAfter: retryAfter(apiErr.Response.Header, time.Now()), Err: err}
}
