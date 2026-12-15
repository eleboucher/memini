package embed

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"

	"github.com/openai/openai-go/v4"
)

// Error kinds reported by ErrorKind.
const (
	KindTimeout    = "timeout"
	KindCanceled   = "canceled"
	KindConnect    = "connect"
	KindRateLimit  = "rate_limit"
	KindHTTPStatus = "http_status"
	KindDims       = "dims"
	KindOther      = "other"
)

// ErrorKind sorts an Embed error into the small fixed set an operator can
// alert on: the endpoint answered with the wrong width (dims), refused for
// rate (rate_limit) or with another status (http_status), the call ran out of
// time (timeout), the caller went away (canceled), the connection could not be
// made or broke (connect), or anything else (other).
func ErrorKind(err error) string {
	var mismatch *DimensionMismatchError
	var limited *RateLimitError
	var apiErr *openai.Error
	var netErr net.Error
	switch {
	case errors.As(err, &mismatch):
		return KindDims
	case errors.As(err, &limited):
		return KindRateLimit
	case errors.As(err, &apiErr):
		if apiErr.StatusCode == http.StatusTooManyRequests {
			return KindRateLimit
		}
		return KindHTTPStatus
	case errors.Is(err, context.DeadlineExceeded):
		return KindTimeout
	case errors.Is(err, context.Canceled):
		return KindCanceled
	case errors.As(err, &netErr):
		if netErr.Timeout() {
			return KindTimeout
		}
		return KindConnect
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return KindConnect
	default:
		return KindOther
	}
}
