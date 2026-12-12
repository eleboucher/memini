package httputil

import (
	"net"
	"net/http"
	"sync/atomic"
	"time"
)

// transportTimings are the connection-level timeouts of an outbound transport.
// A variable set rather than constants so tests can shrink them.
type transportTimings struct {
	// idleConn retires a pooled connection before the far side does. Local
	// model servers (llama-server, uvicorn-based ones) close idle sockets after
	// about 5 seconds, and a POST that lands on a socket the peer just closed
	// is not replayed by net/http. The default favours hosted APIs, which keep
	// connections far longer; MEMINI_BACKEND_IDLE_CONN_TIMEOUT lowers it for
	// those local servers.
	idleConn time.Duration
	// dial and tlsHandshake bound connection setup only. Neither limits how
	// long an established connection may take to answer.
	dial         time.Duration
	tlsHandshake time.Duration
	// keepAliveIdle, keepAliveInterval and keepAliveCount are the TCP
	// keep-alive probes: they keep NAT and proxy state alive and close a
	// connection whose peer vanished without a FIN.
	keepAliveIdle     time.Duration
	keepAliveInterval time.Duration
	keepAliveCount    int
	// h2Ping is how long an HTTP/2 connection may stay silent before a ping
	// checks it; h2PingTimeout is how long the ping may go unanswered. The
	// peer's HTTP/2 stack answers pings while a request is still being worked
	// on, so this closes dead connections without cutting off a slow model.
	h2Ping        time.Duration
	h2PingTimeout time.Duration
}

var defaultTransportTimings = transportTimings{
	idleConn:          30 * time.Second,
	dial:              5 * time.Second,
	tlsHandshake:      5 * time.Second,
	keepAliveIdle:     15 * time.Second,
	keepAliveInterval: 5 * time.Second,
	keepAliveCount:    3,
	h2Ping:            15 * time.Second,
	h2PingTimeout:     5 * time.Second,
}

// NewBackendTransport returns the transport for calls to a model backend
// (embeddings, rerank, chat). It reuses warm connections within a burst but
// does not keep an idle one long enough for the far side or a middlebox to
// drop it, and it notices dead connections on its own.
//
// It sets no response-header timeout on purpose: these endpoints send headers
// only once the work is done, so such a timeout cannot tell a dead connection
// from a slow or cold model. The caller's context bounds the call.
func NewBackendTransport() *http.Transport {
	tt := defaultTransportTimings
	if d := time.Duration(idleConnOverride.Load()); d > 0 {
		tt.idleConn = d
	}
	return newBackendTransport(tt)
}

// idleConnOverride replaces the default idle-connection lifetime for
// transports built after it is set; 0 keeps the default.
var idleConnOverride atomic.Int64

// SetBackendIdleConnTimeout sets how long transports built by
// NewBackendTransport from now on keep an idle connection. Call it once at
// startup, before the model clients are built.
func SetBackendIdleConnTimeout(d time.Duration) { idleConnOverride.Store(int64(d)) }

func newBackendTransport(tt transportTimings) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{
		Timeout: tt.dial,
		KeepAliveConfig: net.KeepAliveConfig{
			Enable:   true,
			Idle:     tt.keepAliveIdle,
			Interval: tt.keepAliveInterval,
			Count:    tt.keepAliveCount,
		},
	}).DialContext
	t.TLSHandshakeTimeout = tt.tlsHandshake
	// The stdlib default of 2 idle connections per host makes concurrent
	// recalls redial.
	t.MaxIdleConns = 100
	t.MaxIdleConnsPerHost = 100
	t.IdleConnTimeout = tt.idleConn
	t.HTTP2 = &http.HTTP2Config{SendPingTimeout: tt.h2Ping, PingTimeout: tt.h2PingTimeout}
	return t
}
