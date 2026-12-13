package rest_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/eleboucher/memini/internal/api/rest"
	"github.com/eleboucher/memini/internal/apiauth"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store"
)

const (
	envTok   = "env-key"
	teamTok  = "tok-team"  // limited to acme/team
	boundTok = "tok-bound" // limited to acme/team, home bound to people/alice
	openTok  = "tok-open"  // no allowlist
)

// allowlistSeed is one durable fact per namespace, each carrying the word the
// tests search for. Only acme/team and what is below it is inside the
// restricted keys' allowlist.
var allowlistSeed = []string{
	"acme", "acme/team", "acme/team/app", "acme/team/app/sub",
	"acme/other", "acme-evil", "acme/teammate", "other", "default",
	"people", "people/alice", "people/alice/notes", "people/bob", "shared/lib",
}

// newAllowlistServer seeds allowlistSeed and a link acme/team/app -> shared/lib
// with the env key, and creates the keys named by the token constants.
func newAllowlistServer(t *testing.T) http.Handler {
	t.Helper()
	return newAllowlistServerStrict(t, false)
}

// newAllowlistServerStrict is newAllowlistServer with MEMINI_KEY_NAMESPACES_STRICT
// set to strict.
func newAllowlistServerStrict(t *testing.T, strict bool) http.Handler {
	t.Helper()
	mutate := func(c *rest.AuthConfig) {
		k := apiauth.New(c.APIKey, c.APIKeyStore).WithStrictNamespaces(strict)
		c.KeyAuth = &k
	}
	h, ks := newServerWithAuth(t, envTok, mutate, service.WithAnswerer(answerStub{resp: "an answer"}))
	putKeys(t, ks,
		store.APIKey{Name: "team", Hash: hashOf(teamTok), Namespaces: []string{"acme/team"}},
		store.APIKey{Name: "bound", Hash: hashOf(boundTok), Namespaces: []string{"acme/team"}, HomeNS: "people/alice"},
		store.APIKey{Name: "open", Hash: hashOf(openTok)})
	for _, ns := range allowlistSeed {
		rec := do(t, h, http.MethodPost, "/v1/memories", ns, envTok, map[string]any{
			"content": "zebra fact stored in " + ns, "tier": "semantic",
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("seed %s: %d (%s)", ns, rec.Code, rec.Body)
		}
	}
	if rec := do(t, h, http.MethodPost, "/v1/links", "acme/team/app", envTok, map[string]any{"dst": "shared/lib"}); rec.Code != http.StatusOK {
		t.Fatalf("seed link: %d (%s)", rec.Code, rec.Body)
	}
	return h
}

// namespacesIn collects every "namespace" value found anywhere in a JSON
// response body, so a test can state which namespaces a response drew on
// without knowing each endpoint's shape.
func namespacesIn(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	var v any
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
	seen := map[string]bool{}
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				if s, ok := val.(string); ok && k == "namespace" {
					seen[s] = true
				}
				walk(val)
			}
		case []any:
			for _, val := range x {
				walk(val)
			}
		}
	}
	walk(v)
	out := make([]string, 0, len(seen))
	for ns := range seen {
		out = append(out, ns)
	}
	sort.Strings(out)
	return out
}

func want403(t *testing.T, rec *httptest.ResponseRecorder, what string) {
	t.Helper()
	if rec.Code != http.StatusForbidden {
		t.Errorf("%s: want 403, got %d (%s)", what, rec.Code, strings.TrimSpace(rec.Body.String()))
	}
}

func wantCode(t *testing.T, rec *httptest.ResponseRecorder, code int, what string) {
	t.Helper()
	if rec.Code != code {
		t.Errorf("%s: want %d, got %d (%s)", what, code, rec.Code, strings.TrimSpace(rec.Body.String()))
	}
}

// With MEMINI_KEY_NAMESPACES_STRICT a limited key's reads draw only on its
// allowlist and its bound home: the parent and the link target of the
// non-strict exceptions are gone, on every read endpoint.
func TestAllowlistStrictReadSet(t *testing.T) {
	h := newAllowlistServerStrict(t, true)
	documented := map[string][]string{
		teamTok:  nil,
		boundTok: {"people/alice"},
	}
	for tok, extra := range documented {
		for name, call := range readVariants("acme/team/app") {
			rec := call(t, h, tok, "people/bob")
			if rec.Code != http.StatusOK {
				t.Errorf("%s %s: want 200, got %d (%s)", tok, name, rec.Code, rec.Body)
				continue
			}
			for _, ns := range namespacesIn(t, rec) {
				inside := ns == "acme/team" || strings.HasPrefix(ns, "acme/team/")
				if !inside && !slices.Contains(extra, ns) {
					t.Errorf("%s %s: strict response draws on %q", tok, name, ns)
				}
			}
		}
	}
	rec := do(t, h, http.MethodPost, "/v1/search", "acme/team/app", teamTok, map[string]any{"query": "zebra", "limit": 50})
	got := namespacesIn(t, rec)
	if !slices.Contains(got, "acme/team") || slices.Contains(got, "acme") || slices.Contains(got, "shared/lib") {
		t.Errorf("strict search from acme/team/app: got %v, want the parent inside the allowlist and not acme or shared/lib", got)
	}
	rec = do(t, h, http.MethodPost, "/v1/search", "acme/team/app", boundTok, map[string]any{"query": "zebra", "limit": 50})
	if got := namespacesIn(t, rec); !slices.Contains(got, "people/alice") {
		t.Errorf("strict search with a bound home: got %v, want the home people/alice", got)
	}
	// An unrestricted key is not affected by the setting.
	rec = do(t, h, http.MethodPost, "/v1/search", "acme/team/app", openTok, map[string]any{"query": "zebra", "limit": 50})
	if got := namespacesIn(t, rec); !slices.Contains(got, "acme") || !slices.Contains(got, "shared/lib") {
		t.Errorf("strict mode, unrestricted key: got %v, want the parent and the link as before", got)
	}
}

// A key with no allowlist may use any namespace and any cross-namespace read.
func TestKeyWithoutAllowlistIsUnrestricted(t *testing.T) {
	h := newAllowlistServer(t)
	for _, tok := range []string{openTok, envTok} {
		for _, ns := range []string{"other", "acme", "people/bob"} {
			wantCode(t, do(t, h, http.MethodGet, "/v1/memories", ns, tok, nil), http.StatusOK, tok+" list "+ns)
		}
		wantCode(t, do(t, h, http.MethodGet, "/v1/memories?all_namespaces=true", "", tok, nil), http.StatusOK, tok+" list all")
		wantCode(t, do(t, h, http.MethodGet, "/v1/stats?all_namespaces=true", "", tok, nil), http.StatusOK, tok+" stats all")
		rec := do(t, h, http.MethodGet, "/v1/namespaces", "", tok, nil)
		var got struct{ Namespaces []string }
		mustJSON(t, rec, &got)
		if len(got.Namespaces) != len(allowlistSeed) {
			t.Errorf("%s lists %d namespaces, want all %d", tok, len(got.Namespaces), len(allowlistSeed))
		}
		rec = doHome(t, h, http.MethodPost, "/v1/search", "acme/team/app", "people/bob", tok, map[string]any{"query": "zebra", "limit": 50})
		if got := namespacesIn(t, rec); !slices.Contains(got, "people/bob") || rec.Header().Get("X-Memini-Warning") != "" {
			t.Errorf("%s search with a home header: got %v, warning %q; want the home leg and no warning", tok, got, rec.Header().Get("X-Memini-Warning"))
		}
	}
}

func TestAllowlistOnNamespaceHeader(t *testing.T) {
	h := newAllowlistServer(t)
	for _, ns := range []string{
		"acme", "acme/other", "acme-evil", "acme/teammate", "other", "people/alice", "shared/lib",
		"ACME/team", "acme/Team", "team", "acme/tea", "*", "acme/*",
		"", // no header: the server default namespace
	} {
		want403(t, do(t, h, http.MethodGet, "/v1/memories", ns, teamTok, nil), "list with namespace "+ns)
		want403(t, do(t, h, http.MethodPost, "/v1/memories", ns, teamTok, map[string]any{"content": "x", "tier": "semantic"}),
			"write with namespace "+ns)
	}
	for _, ns := range []string{"acme/team", "acme/team/app", "acme/team/app/sub", " /acme//team/ ", "acme/team/new"} {
		wantCode(t, do(t, h, http.MethodGet, "/v1/memories", ns, teamTok, nil), http.StatusOK, "list with namespace "+ns)
	}
	rec := do(t, h, http.MethodGet, "/v1/memories", "other", teamTok, nil)
	if body := rec.Body.String(); !strings.Contains(body, "team") || !strings.Contains(body, "acme/team") {
		t.Errorf("the 403 must name the key and its namespaces, got %s", body)
	}
}

// allowlistRouteGuard states, for every operation in the spec, how a key with a
// namespace allowlist is kept inside it. "header" means the middleware checks
// the request namespace; the others are namespace-free routes whose handler
// does the check named here. A new operation must be added before CI passes,
// which is the prompt to decide how it is guarded.
var allowlistRouteGuard = map[string]string{
	"POST /v1/fsck":                    "header, and refused outright",
	"POST /v1/dedup":                   "header; all_namespaces refused",
	"POST /v1/memories":                "header; visibility checked",
	"GET /v1/memories":                 "header; all_namespaces needs allowed namespace filters",
	"DELETE /v1/memories":              "header",
	"GET /v1/stats":                    "header; all_namespaces refused",
	"GET /v1/namespaces":               "free: result filtered",
	"DELETE /v1/namespaces":            "header",
	"GET /v1/namespaces/briefing":      "header; namespaces checked",
	"GET /v1/namespaces/readset":       "header",
	"POST /v1/links":                   "header; dst checked",
	"GET /v1/links":                    "header",
	"DELETE /v1/links":                 "header",
	"POST /v1/namespaces/move":         "header; to checked",
	"POST /v1/namespaces/split":        "header, and refused outright",
	"POST /v1/memories/{id}/reassign":  "header; to checked",
	"GET /v1/memories/{id}":            "header",
	"PATCH /v1/memories/{id}":          "header",
	"DELETE /v1/memories/{id}":         "header",
	"GET /v1/memories/{id}/history":    "header",
	"POST /v1/memories/{id}/supersede": "header",
	"POST /v1/memories/{id}/validate":  "header",
	"POST /v1/memories/{id}/revert":    "header",
	"POST /v1/search":                  "header; namespaces checked",
	"POST /v1/answer":                  "header",
	"GET /v1/keys":                     "header (admin only, and an admin key cannot have an allowlist)",
	"POST /v1/keys":                    "header (admin only)",
	"PATCH /v1/keys/{name}":            "header (admin only)",
	"DELETE /v1/keys/{name}":           "header (admin only)",
	"POST /v1/keys/{name}/rotate":      "header (admin only)",
	"GET /v1/activity":                 "header; all_namespaces needs allowed namespace filters",
	"POST /v1/activity/injected":       "header",
	"POST /v1/handshake":               "free: resolved namespace checked",
	"GET /v1/self":                     "free: touches no namespace",
	"PUT /v1/self/settings":            "free: touches no namespace",
	"GET /v1/settings/defaults":        "header (admin only)",
	"PUT /v1/settings/defaults":        "header (admin only)",
	"GET /v1/pins":                     "free: result filtered",
	"PUT /v1/pins":                     "header, and refused outright",
	"DELETE /v1/pins":                  "header, and refused outright",
}

func TestAllowlistCoversEverySpecEndpoint(t *testing.T) {
	h := newAllowlistServer(t)
	spec := specEndpoints(t)
	for _, ep := range spec {
		guard, ok := allowlistRouteGuard[ep]
		if !ok {
			t.Errorf("%s is not in allowlistRouteGuard: decide how a key with a namespace allowlist is kept inside it", ep)
			continue
		}
		method, path, _ := strings.Cut(ep, " ")
		rec := do(t, h, method, concretePath(path), "other", teamTok, map[string]any{})
		refused := rec.Code == http.StatusForbidden && strings.Contains(rec.Body.String(), `namespace \"other\" is outside`)
		if strings.HasPrefix(guard, "header") && !refused {
			t.Errorf("%s with a namespace header outside the allowlist: want the allowlist 403, got %d (%s)",
				ep, rec.Code, strings.TrimSpace(rec.Body.String()))
		}
		if strings.HasPrefix(guard, "free") && refused {
			t.Errorf("%s is namespace-free but was refused for its namespace header", ep)
		}
	}
	for ep := range allowlistRouteGuard {
		if !slices.Contains(spec, ep) {
			t.Errorf("allowlistRouteGuard lists %s, which is not in the spec", ep)
		}
	}
}

// The request namespace also comes from the key's default and, failing that,
// the server's.
func TestAllowlistOnDefaultNamespaces(t *testing.T) {
	h, ks := newServerWithAuth(t, envTok, nil)
	putKeys(t, ks,
		store.APIKey{Name: "inside", Hash: hashOf("tok-inside"), Namespaces: []string{"acme"}, DefaultNS: "acme/app"},
		// Not creatable through the key API or a keys file; a row in this state
		// (written directly, or left by a namespace rename) must still be refused.
		store.APIKey{Name: "outside", Hash: hashOf("tok-outside"), Namespaces: []string{"acme"}, DefaultNS: "other"},
		store.APIKey{Name: "nodefault", Hash: hashOf("tok-nodefault"), Namespaces: []string{"acme"}})
	wantCode(t, do(t, h, http.MethodGet, "/v1/memories", "", "tok-inside", nil), http.StatusOK, "key default inside the allowlist")
	want403(t, do(t, h, http.MethodGet, "/v1/memories", "", "tok-outside", nil), "key default outside the allowlist")
	want403(t, do(t, h, http.MethodGet, "/v1/memories", "", "tok-nodefault", nil), "server default outside the allowlist")
}

// readVariants are the ways one request can read more than its own namespace.
func readVariants(ns string) map[string]func(*testing.T, http.Handler, string, string) *httptest.ResponseRecorder {
	search := func(body map[string]any) func(*testing.T, http.Handler, string, string) *httptest.ResponseRecorder {
		return func(t *testing.T, h http.Handler, tok, home string) *httptest.ResponseRecorder {
			body["query"], body["limit"] = "zebra", 50
			return doHome(t, h, http.MethodPost, "/v1/search", ns, home, tok, body)
		}
	}
	get := func(path string) func(*testing.T, http.Handler, string, string) *httptest.ResponseRecorder {
		return func(t *testing.T, h http.Handler, tok, home string) *httptest.ResponseRecorder {
			return doHome(t, h, http.MethodGet, path, ns, home, tok, nil)
		}
	}
	return map[string]func(*testing.T, http.Handler, string, string) *httptest.ResponseRecorder{
		"search":              search(map[string]any{}),
		"search project":      search(map[string]any{"scope": "project"}),
		"search full":         search(map[string]any{"scope": "full"}),
		"search everywhere":   search(map[string]any{"scope": "everywhere"}),
		"search subtree":      search(map[string]any{"scope": "subtree"}),
		"search explicit":     search(map[string]any{"namespaces": []string{"acme/team/*"}}),
		"briefing":            get("/v1/namespaces/briefing"),
		"briefing everywhere": get("/v1/namespaces/briefing?scope=everywhere"),
		"briefing explicit":   get("/v1/namespaces/briefing?namespaces=" + url.QueryEscape("acme/team/*")),
		"readset":             get("/v1/namespaces/readset"),
		"list":                get("/v1/memories"),
		"list named":          get("/v1/memories?all_namespaces=true&namespace=" + url.QueryEscape("acme/team/app")),
		"activity":            get("/v1/activity"),
		"activity named":      get("/v1/activity?all_namespaces=true&namespace=" + url.QueryEscape("acme/team/app")),
		"stats":               get("/v1/stats"),
		"links":               get("/v1/links"),
		"answer": func(t *testing.T, h http.Handler, tok, home string) *httptest.ResponseRecorder {
			return doHome(t, h, http.MethodPost, "/v1/answer", ns, home, tok, map[string]any{"query": "zebra", "limit": 50})
		},
	}
}

// What a restricted key can read, over every way a read widens. Inside its
// allowlist it reads everything. Outside it reads exactly what the docs promise
// and nothing else: the parents of the request namespace and the targets of
// links that already exist on it (durable tiers, as for any caller), and its
// own bound home.
func TestAllowlistReadSet(t *testing.T) {
	h := newAllowlistServer(t)
	documented := map[string][]string{
		teamTok:  {"acme", "shared/lib"},
		boundTok: {"acme", "shared/lib", "people/alice"},
	}
	for tok, extra := range documented {
		for name, call := range readVariants("acme/team/app") {
			// A home header naming someone else's namespace must not widen anything.
			rec := call(t, h, tok, "people/bob")
			if rec.Code != http.StatusOK {
				t.Errorf("%s %s: want 200, got %d (%s)", tok, name, rec.Code, rec.Body)
				continue
			}
			for _, ns := range namespacesIn(t, rec) {
				inside := ns == "acme/team" || strings.HasPrefix(ns, "acme/team/")
				if !inside && !slices.Contains(extra, ns) {
					t.Errorf("%s %s: response draws on %q, outside the allowlist and not a documented exception", tok, name, ns)
				}
			}
		}
	}
	// The exceptions are real, so the assertions above are not vacuous, and the
	// parent and the link target are what the docs say they are.
	rec := do(t, h, http.MethodPost, "/v1/search", "acme/team/app", teamTok, map[string]any{"query": "zebra", "limit": 50})
	got := namespacesIn(t, rec)
	for _, ns := range []string{"acme/team/app", "acme/team", "acme", "shared/lib"} {
		if !slices.Contains(got, ns) {
			t.Errorf("default search from acme/team/app: want a result from %q, got %v", ns, got)
		}
	}
	rec = do(t, h, http.MethodPost, "/v1/search", "acme/team/app", teamTok, map[string]any{"query": "zebra", "limit": 50, "scope": "project"})
	if got := namespacesIn(t, rec); !slices.Equal(got, []string{"acme/team/app"}) {
		t.Errorf("scope=project from acme/team/app: got %v, want only the request namespace", got)
	}
	rec = do(t, h, http.MethodPost, "/v1/search", "acme/team", teamTok, map[string]any{"query": "zebra", "limit": 50, "scope": "everywhere"})
	if got := namespacesIn(t, rec); !slices.Contains(got, "acme/team/app/sub") || slices.Contains(got, "acme/teammate") || slices.Contains(got, "acme/other") {
		t.Errorf("scope=everywhere from acme/team: got %v, want its subtree and no sibling", got)
	}
}

func TestAllowlistOnHomeHeader(t *testing.T) {
	h := newAllowlistServer(t)
	search := func(tok, home string) *httptest.ResponseRecorder {
		return doHome(t, h, http.MethodPost, "/v1/search", "acme/team/app", home, tok, map[string]any{"query": "zebra", "limit": 50})
	}
	// Outside the allowlist: dropped with a warning, never an error.
	rec := search(teamTok, "people/bob")
	if rec.Code != http.StatusOK || slices.Contains(namespacesIn(t, rec), "people/bob") {
		t.Fatalf("home header outside the allowlist: got %d %v, want 200 without people/bob", rec.Code, namespacesIn(t, rec))
	}
	if w := rec.Header().Get("X-Memini-Warning"); !strings.Contains(w, "people/bob") {
		t.Errorf("a dropped home header must be reported in X-Memini-Warning, got %q", w)
	}
	// Inside the allowlist: honoured, no warning.
	rec = search(teamTok, "acme/team/app/sub")
	if !slices.Contains(namespacesIn(t, rec), "acme/team/app/sub") || rec.Header().Get("X-Memini-Warning") != "" {
		t.Errorf("home header inside the allowlist: got %v, warning %q", namespacesIn(t, rec), rec.Header().Get("X-Memini-Warning"))
	}
	// A write that asks for the dropped home has nowhere to go.
	rec = doHome(t, h, http.MethodPost, "/v1/memories", "acme/team/app", "people/bob", teamTok,
		map[string]any{"content": "a personal note", "tier": "semantic", "visibility": "personal"})
	if rec.Code == http.StatusCreated || rec.Code == http.StatusOK {
		t.Fatalf("visibility=personal with a home outside the allowlist: want a refusal, got %d (%s)", rec.Code, rec.Body)
	}
	// The bound home is the key's own: read as the home leg, and written with
	// visibility=personal, whatever the header says. It is not addressable: as a
	// request namespace it would bring its parents and subtree into reach.
	rec = search(boundTok, "people/bob")
	if got := namespacesIn(t, rec); !slices.Contains(got, "people/alice") || slices.Contains(got, "people/bob") {
		t.Errorf("bound key: got %v, want people/alice and not people/bob", got)
	}
	rec = doHome(t, h, http.MethodPost, "/v1/memories", "acme/team/app", "people/bob", boundTok,
		map[string]any{"content": "alice prefers tabs", "tier": "semantic", "visibility": "personal"})
	if got := namespacesIn(t, rec); rec.Code != http.StatusCreated || !slices.Equal(got, []string{"people/alice"}) {
		t.Errorf("bound key visibility=personal: got %d %v, want 201 in people/alice", rec.Code, got)
	}
	for name, call := range readVariants("people/alice") {
		want403(t, call(t, h, boundTok, ""), "bound key addressing its home, "+name)
	}
	want403(t, do(t, h, http.MethodGet, "/v1/memories", "people/alice/notes", boundTok, nil), "bound key addressing below its home")
	want403(t, do(t, h, http.MethodGet, "/v1/memories", "people", boundTok, nil), "bound key addressing above its home")
	for _, entry := range []string{"people/alice", "people/alice/*"} {
		want403(t, do(t, h, http.MethodPost, "/v1/search", "acme/team/app", boundTok, map[string]any{"query": "zebra", "namespaces": []string{entry}}),
			"bound key naming its home in a read set: "+entry)
	}
	want403(t, do(t, h, http.MethodPost, "/v1/links", "acme/team/app", boundTok, map[string]any{"dst": "people/alice"}), "bound key linking to its home")
	want403(t, do(t, h, http.MethodPost, "/v1/namespaces/move", "acme/team/app", boundTok, map[string]any{"to": "people/alice", "dry_run": true}),
		"bound key moving a namespace onto its home")
}

func TestAllowlistOnExplicitNamespaces(t *testing.T) {
	h := newAllowlistServer(t)
	const ns = "acme/team/app"
	for _, entry := range []string{"other", "acme", "acme/*", "*", "/*", "acme/other", "acme-evil/*", "people/alice", "shared/lib", "acme/teammate"} {
		want403(t, do(t, h, http.MethodPost, "/v1/search", ns, teamTok, map[string]any{"query": "zebra", "namespaces": []string{"acme/team", entry}}),
			"search namespaces "+entry)
		want403(t, do(t, h, http.MethodGet, "/v1/namespaces/briefing?namespaces="+url.QueryEscape(entry), ns, teamTok, nil),
			"briefing namespaces "+entry)
		want403(t, do(t, h, http.MethodGet, "/v1/memories?all_namespaces=true&namespace=acme/team&namespace="+url.QueryEscape(entry), ns, teamTok, nil),
			"list namespace "+entry)
		want403(t, do(t, h, http.MethodGet, "/v1/activity?all_namespaces=true&namespace="+url.QueryEscape(entry), ns, teamTok, nil),
			"activity namespace "+entry)
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"list all":     do(t, h, http.MethodGet, "/v1/memories?all_namespaces=true", ns, teamTok, nil),
		"stats all":    do(t, h, http.MethodGet, "/v1/stats?all_namespaces=true", ns, teamTok, nil),
		"activity all": do(t, h, http.MethodGet, "/v1/activity?all_namespaces=true", ns, teamTok, nil),
		"dedup all":    do(t, h, http.MethodPost, "/v1/dedup", ns, teamTok, map[string]any{"all_namespaces": true, "dry_run": true}),
		"fsck":         do(t, h, http.MethodPost, "/v1/fsck", ns, teamTok, nil),
		"split":        do(t, h, http.MethodPost, "/v1/namespaces/split", ns, teamTok, map[string]any{"dry_run": true}),
	} {
		want403(t, rec, name)
	}
	wantCode(t, do(t, h, http.MethodPost, "/v1/dedup", ns, teamTok, map[string]any{"dry_run": true}), http.StatusOK, "dedup of the request namespace")
}

func TestAllowlistOnWriteTargets(t *testing.T) {
	h := newAllowlistServer(t)
	const ns = "acme/team/app"
	remember := func(vis string) *httptest.ResponseRecorder {
		return do(t, h, http.MethodPost, "/v1/memories", ns, teamTok, map[string]any{"content": "shared up as " + vis, "tier": "semantic", "visibility": vis})
	}
	want403(t, remember("acme"), "visibility naming a parent above the allowlist")
	rec := remember("team")
	if got := namespacesIn(t, rec); rec.Code != http.StatusCreated || !slices.Equal(got, []string{"acme/team"}) {
		t.Errorf("visibility naming a parent inside the allowlist: got %d %v, want 201 in acme/team", rec.Code, got)
	}
	// Nothing was written above the allowlist.
	list := do(t, h, http.MethodGet, "/v1/memories", "acme", envTok, nil)
	if strings.Contains(list.Body.String(), "shared up as") {
		t.Errorf("a refused visibility write still landed in acme: %s", list.Body)
	}

	for _, target := range []string{"other", "acme", "acme/other", "acme-evil", "people/alice", " /other/ "} {
		want403(t, do(t, h, http.MethodPost, "/v1/links", ns, teamTok, map[string]any{"dst": target}), "link to "+target)
		want403(t, do(t, h, http.MethodPost, "/v1/namespaces/move", ns, teamTok, map[string]any{"to": target, "dry_run": true}), "move to "+target)
		want403(t, do(t, h, http.MethodPost, "/v1/memories/some-id/reassign", ns, teamTok, map[string]any{"to": target}), "reassign to "+target)
	}
	wantCode(t, do(t, h, http.MethodPost, "/v1/links", ns, teamTok, map[string]any{"dst": "acme/team/lib"}), http.StatusOK, "link inside the allowlist")
	wantCode(t, do(t, h, http.MethodPost, "/v1/namespaces/move", ns, teamTok, map[string]any{"to": "acme/team/app2", "dry_run": true}),
		http.StatusOK, "move inside the allowlist")
	// The link the operator made is still the key's to remove, and its target
	// was never readable by name.
	wantCode(t, do(t, h, http.MethodDelete, "/v1/links?dst="+url.QueryEscape("shared/lib"), ns, teamTok, nil), http.StatusNoContent, "delete an existing link")
}

// A memory id is not a way around the namespace: reads miss, and an upsert onto
// another namespace's id is refused without touching it.
func TestAllowlistMemoryIDsStayNamespaced(t *testing.T) {
	h := newAllowlistServer(t)
	rec := do(t, h, http.MethodGet, "/v1/memories", "other", envTok, nil)
	var listed struct {
		Memories []struct{ ID, Content string }
	}
	mustJSON(t, rec, &listed)
	if len(listed.Memories) != 1 {
		t.Fatalf("seed: want one memory in other, got %+v", listed.Memories)
	}
	id := listed.Memories[0].ID
	// Give the memory a revision 1, so a refused revert is the allowlist's 404
	// and not a missing revision's.
	rec = do(t, h, http.MethodPatch, "/v1/memories/"+id, "other", envTok, map[string]any{"content": "revised zebra fact"})
	wantCode(t, rec, http.StatusOK, "seed a revision")
	rec = do(t, h, http.MethodGet, "/v1/memories/"+id, "other", envTok, nil)
	mustJSON(t, rec, &listed.Memories[0])
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/v1/memories/" + id, nil},
		{http.MethodGet, "/v1/memories/" + id + "/history", nil},
		{http.MethodPatch, "/v1/memories/" + id, map[string]any{"content": "overwritten"}},
		{http.MethodDelete, "/v1/memories/" + id, nil},
		{http.MethodPost, "/v1/memories/" + id + "/supersede", map[string]any{"by": id}},
		{http.MethodPost, "/v1/memories/" + id + "/validate", map[string]any{"verdict": "invalid", "reason": "refuted"}},
		{http.MethodPost, "/v1/memories/" + id + "/revert", map[string]any{"revision": 1}},
		{http.MethodPost, "/v1/memories/" + id + "/reassign", map[string]any{"to": "acme/team/stolen"}},
	} {
		wantCode(t, do(t, h, tc.method, tc.path, "acme/team/app", teamTok, tc.body), http.StatusNotFound, tc.method+" "+tc.path)
	}
	rec = do(t, h, http.MethodPost, "/v1/memories", "acme/team/app", teamTok, map[string]any{"id": id, "content": "overwritten", "tier": "semantic"})
	if rec.Code == http.StatusCreated || rec.Code == http.StatusOK {
		t.Errorf("upsert onto another namespace's id: want a refusal, got %d (%s)", rec.Code, rec.Body)
	}
	rec = do(t, h, http.MethodGet, "/v1/memories/"+id, "other", envTok, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), listed.Memories[0].Content) {
		t.Errorf("the other namespace's memory was changed or lost: %d (%s)", rec.Code, rec.Body)
	}
}

func TestAllowlistOnNamespaceFreeRoutes(t *testing.T) {
	h := newAllowlistServer(t)
	// No namespace header on any of these, as their real clients send none.
	rec := do(t, h, http.MethodGet, "/v1/namespaces", "", teamTok, nil)
	var got struct{ Namespaces []string }
	mustJSON(t, rec, &got)
	if !slices.Equal(got.Namespaces, []string{"acme/team", "acme/team/app", "acme/team/app/sub"}) {
		t.Errorf("namespace listing for a restricted key: got %v", got.Namespaces)
	}
	wantCode(t, do(t, h, http.MethodGet, "/v1/self", "", teamTok, nil), http.StatusOK, "self")
	wantCode(t, do(t, h, http.MethodPut, "/v1/self/settings", "", teamTok, map[string]any{}), http.StatusOK, "self settings")

	handshake := func(env string) *httptest.ResponseRecorder {
		return do(t, h, http.MethodPost, "/v1/handshake", "", teamTok,
			map[string]any{"project": map[string]any{"cwd_basename": "repo", "env_namespace": env}})
	}
	wantCode(t, handshake("acme/team/app"), http.StatusOK, "handshake resolving inside the allowlist")
	for _, env := range []string{"other", "acme", "acme/other", ""} {
		want403(t, handshake(env), "handshake resolving to "+env)
	}

	// Pins route every client of a project, so a restricted key reads the ones
	// that point inside its namespaces and changes none.
	pin := func(tok, method, ns, path string) *httptest.ResponseRecorder {
		body := map[string]any{"toplevel_path": path}
		if method == http.MethodPut {
			body["namespace"] = ns
		}
		return do(t, h, method, "/v1/pins", "acme/team/app", tok, body)
	}
	wantCode(t, pin(envTok, http.MethodPut, "other", "/src/theirs"), http.StatusOK, "seed a pin outside")
	wantCode(t, pin(envTok, http.MethodPut, "acme/team/app", "/src/ours"), http.StatusOK, "seed a pin inside")
	want403(t, pin(teamTok, http.MethodPut, "acme/team/app", "/src/new"), "creating a pin, even one pointing inside")
	want403(t, pin(teamTok, http.MethodPut, "other", "/src/new2"), "creating a pin pointing outside")
	want403(t, pin(teamTok, http.MethodPut, "acme/team/app", "/src/theirs"), "taking over a pin")
	want403(t, pin(teamTok, http.MethodDelete, "", "/src/theirs"), "deleting a pin that points outside")
	want403(t, pin(teamTok, http.MethodDelete, "", "/src/ours"), "deleting a pin that points inside")
	rec = do(t, h, http.MethodGet, "/v1/pins", "", teamTok, nil)
	if got := namespacesIn(t, rec); !slices.Equal(got, []string{"acme/team/app"}) {
		t.Errorf("pin listing for a restricted key: got %v, want only the one inside", got)
	}
	rec = do(t, h, http.MethodGet, "/v1/pins", "", envTok, nil)
	if got := namespacesIn(t, rec); !slices.Equal(got, []string{"acme/team/app", "other"}) || strings.Contains(rec.Body.String(), "/src/new") {
		t.Errorf("pins after the refused changes: %s; want the two seeded pins untouched", rec.Body)
	}
	wantCode(t, pin(openTok, http.MethodDelete, "", "/src/ours"), http.StatusNoContent, "an unrestricted key still manages pins")
}
