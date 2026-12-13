package rest

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/eleboucher/memini/internal/apiauth"
	"github.com/eleboucher/memini/internal/httputil"
	"github.com/eleboucher/memini/internal/service"
)

// namespaceFreeRoutes are the operations that do not act on the request
// namespace, keyed "METHOD /path". allowlistMiddleware lets a key with a
// namespace allowlist through on these without checking the namespace header,
// because their clients send none (a handshake is how a client learns its
// namespace). Each one's handler applies the allowlist to whatever namespaces
// it does touch.
//
// Everything else is checked, including a route this map has never heard of:
// forgetting to classify a new endpoint over-restricts rather than opening a
// way around the allowlist. Entries are matched literally for the reason given
// on readShapedPaths.
var namespaceFreeRoutes = map[string]bool{
	"GET /v1/self":          true,
	"PUT /v1/self/settings": true,
	"POST /v1/handshake":    true,
	"GET /v1/namespaces":    true,
	"GET /v1/pins":          true,
}

// allowlistMiddleware enforces a key's namespace allowlist
// (apiauth.Principal.Namespaces) on the request namespace: the header, or the
// key or server default when there is none. A key without an allowlist, the env
// key and dev mode pass untouched.
//
// Must run after namespaceMiddleware, which resolves that namespace.
func (a AuthConfig) allowlistMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := restrictedPrincipal(r)
		if ok {
			if allow := p.ReadFilter(); allow != nil {
				r = r.WithContext(service.WithReadFilter(r.Context(), allow))
			}
		}
		if !ok || namespaceFreeRoutes[r.Method+" "+strings.TrimSuffix(r.URL.Path, "/")] {
			next.ServeHTTP(w, r)
			return
		}
		if !allowNamespaces(w, r, p, namespaceFromContext(r.Context())) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// restrictedPrincipal returns the request's key when it carries a namespace
// allowlist. ok is false for an unrestricted key, the env key and dev mode,
// which is the signal that no allowlist check applies.
func restrictedPrincipal(r *http.Request) (apiauth.Principal, bool) {
	p, ok := principalFromContext(r.Context())
	return p, ok && p.Restricted()
}

// allowNamespaces writes a 403 and returns false when any of namespaces is
// outside p's allowlist.
func allowNamespaces(w http.ResponseWriter, r *http.Request, p apiauth.Principal, namespaces ...string) bool {
	for _, ns := range namespaces {
		if !p.AllowsNamespace(ns) {
			denyAllowlist(w, r, p, p.NamespaceDenied(ns))
			return false
		}
	}
	return true
}

// allowReadPatterns is allowNamespaces for explicit read-set entries, which may
// end in "/*".
func allowReadPatterns(w http.ResponseWriter, r *http.Request, entries []string) bool {
	p, ok := restrictedPrincipal(r)
	if !ok {
		return true
	}
	for _, e := range entries {
		if !p.AllowsReadPattern(e) {
			denyAllowlist(w, r, p, p.NamespaceDenied(e))
			return false
		}
	}
	return true
}

// allowTarget checks a namespace named in a request body or query (a move or
// reassign target, a link destination). Unrestricted callers pass.
func allowTarget(w http.ResponseWriter, r *http.Request, namespaces ...string) bool {
	p, ok := restrictedPrincipal(r)
	return !ok || allowNamespaces(w, r, p, namespaces...)
}

// allowUnscoped refuses an operation that reaches across every namespace (or to
// namespaces chosen by stored data) for a key with an allowlist. what names the
// operation in the 403.
func allowUnscoped(w http.ResponseWriter, r *http.Request, what string) bool {
	p, ok := restrictedPrincipal(r)
	if !ok {
		return true
	}
	denyAllowlist(w, r, p, what+" is not available to API key \""+p.Name+
		"\": it is limited to namespaces "+strings.Join(p.Namespaces, ", "))
	return false
}

// allowAggregate checks an all_namespaces read. A key with an allowlist may run
// one only over namespaces it names, each inside the allowlist; with none named
// the read would span the whole store.
func allowAggregate(w http.ResponseWriter, r *http.Request, namespaces []string) bool {
	p, ok := restrictedPrincipal(r)
	if !ok {
		return true
	}
	if len(namespaces) == 0 {
		return allowUnscoped(w, r, "all_namespaces without a namespace filter")
	}
	return allowNamespaces(w, r, p, namespaces...)
}

func denyAllowlist(w http.ResponseWriter, r *http.Request, p apiauth.Principal, msg string) {
	slog.DebugContext(r.Context(), "namespace allowlist refused a request",
		"key", p.Name, "method", r.Method, "path", r.URL.Path, "reason", msg)
	httputil.Error(w, http.StatusForbidden, msg)
}
