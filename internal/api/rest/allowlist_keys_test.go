package rest_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/eleboucher/memini/internal/store"
)

type keyOut struct {
	Name       string   `json:"name"`
	Admin      bool     `json:"admin"`
	Secret     string   `json:"secret"`
	Namespaces []string `json:"namespaces"`
}

// Creating a key with no namespaces is unchanged: no field on the response and
// an unrestricted key.
func TestCreateApiKeyWithoutNamespaces(t *testing.T) {
	h, ks := newKeysTestServer(t, "admin-secret", "")
	rec := do(t, h, http.MethodPost, "/v1/keys", "", "admin-secret", map[string]any{"name": "plain"})
	if rec.Code != http.StatusCreated || strings.Contains(rec.Body.String(), "namespaces") {
		t.Fatalf("create without namespaces: %d (%s); want 201 and no namespaces field", rec.Code, rec.Body)
	}
	if k := findKey(t, ks, "plain"); len(k.Namespaces) != 0 {
		t.Fatalf("stored Namespaces = %q, want none", k.Namespaces)
	}
	rec = do(t, h, http.MethodGet, "/v1/keys", "", "admin-secret", nil)
	if strings.Contains(rec.Body.String(), "namespaces") {
		t.Fatalf("listing an unrestricted key must not carry a namespaces field: %s", rec.Body)
	}
}

func TestCreateApiKeyWithNamespacesIsEnforced(t *testing.T) {
	h, ks := newKeysTestServer(t, "admin-secret", "")
	rec := do(t, h, http.MethodPost, "/v1/keys", "", "admin-secret", map[string]any{
		"name": "team", "default_namespace": "acme/team/app", "namespaces": []string{" /acme//team/ ", "acme/team"},
	})
	var out keyOut
	mustJSON(t, rec, &out)
	if rec.Code != http.StatusCreated || !slices.Equal(out.Namespaces, []string{"acme/team"}) {
		t.Fatalf("create: %d %+v; want 201 with the normalized, de-duplicated list", rec.Code, out)
	}
	if k := findKey(t, ks, "team"); !slices.Equal(k.Namespaces, []string{"acme/team"}) {
		t.Fatalf("stored Namespaces = %q", k.Namespaces)
	}
	// The key that came back is restricted from its first request.
	wantCode(t, do(t, h, http.MethodGet, "/v1/memories", "", out.Secret, nil), http.StatusOK, "new key, its default namespace")
	want403(t, do(t, h, http.MethodGet, "/v1/memories", "other", out.Secret, nil), "new key, outside its namespaces")

	// It is shown in the listing and reported to the key itself.
	rec = do(t, h, http.MethodGet, "/v1/keys", "", "admin-secret", nil)
	if !strings.Contains(rec.Body.String(), `"namespaces":["acme/team"]`) {
		t.Errorf("key listing must show the namespaces: %s", rec.Body)
	}
	rec = do(t, h, http.MethodGet, "/v1/self", "", out.Secret, nil)
	if !strings.Contains(rec.Body.String(), `"namespaces":["acme/team"]`) {
		t.Errorf("/v1/self must report the caller's namespaces: %s", rec.Body)
	}
	rec = do(t, h, http.MethodGet, "/v1/self", "", "admin-secret", nil)
	if strings.Contains(rec.Body.String(), "namespaces") {
		t.Errorf("/v1/self for an unrestricted caller must not carry namespaces: %s", rec.Body)
	}
}

func TestCreateApiKeyRejectsBadNamespaces(t *testing.T) {
	h, _ := newKeysTestServer(t, "admin-secret", "")
	for name, body := range map[string]map[string]any{
		"wildcard":        {"name": "k", "namespaces": []string{"acme/*"}},
		"empty entry":     {"name": "k", "namespaces": []string{""}},
		"admin":           {"name": "k", "admin": true, "namespaces": []string{"acme"}},
		"default outside": {"name": "k", "default_namespace": "other", "namespaces": []string{"acme"}},
	} {
		wantCode(t, do(t, h, http.MethodPost, "/v1/keys", "", "admin-secret", body), http.StatusBadRequest, "create with "+name)
	}
	rec := do(t, h, http.MethodGet, "/v1/keys", "", "admin-secret", nil)
	if strings.Contains(rec.Body.String(), `"name":"k"`) {
		t.Errorf("a refused create must not leave a key behind: %s", rec.Body)
	}
}

func TestUpdateApiKeyNamespaces(t *testing.T) {
	h, ks := newKeysTestServer(t, "admin-secret", "")
	if err := ks.PutAPIKey(context.Background(), store.APIKey{
		Name: "team", Hash: hashOf("tok-team"), DefaultNS: "acme/team", Namespaces: []string{"acme/team"},
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	patch := func(body map[string]any) int {
		return do(t, h, http.MethodPatch, "/v1/keys/team", "", "admin-secret", body).Code
	}
	stored := func() []string { return findKey(t, ks, "team").Namespaces }

	// An update that does not mention the list keeps it.
	if code := patch(map[string]any{"disabled": false}); code != http.StatusOK || !slices.Equal(stored(), []string{"acme/team"}) {
		t.Fatalf("unrelated update: %d, stored %q; want the list preserved", code, stored())
	}
	// Combinations that would undo the restriction or strand the key are refused.
	for name, body := range map[string]map[string]any{
		"grant admin":           {"admin": true},
		"default outside":       {"default_namespace": "other"},
		"list excludes default": {"namespaces": []string{"elsewhere"}},
		"wildcard":              {"namespaces": []string{"*"}},
	} {
		if code := patch(body); code != http.StatusBadRequest {
			t.Errorf("update with %s: want 400, got %d", name, code)
		}
	}
	if k := findKey(t, ks, "team"); k.Admin || k.DefaultNS != "acme/team" || !slices.Equal(k.Namespaces, []string{"acme/team"}) {
		t.Fatalf("refused updates changed the key: %+v", k)
	}
	// Replace, then remove.
	if code := patch(map[string]any{"namespaces": []string{"acme"}}); code != http.StatusOK || !slices.Equal(stored(), []string{"acme"}) {
		t.Fatalf("replace: %d, stored %q", code, stored())
	}
	wantCode(t, do(t, h, http.MethodGet, "/v1/memories", "acme/other", "tok-team", nil), http.StatusOK, "after widening the list")
	want403(t, do(t, h, http.MethodGet, "/v1/memories", "other", "tok-team", nil), "still outside the list")
	if code := patch(map[string]any{"namespaces": []string{}}); code != http.StatusOK || len(stored()) != 0 {
		t.Fatalf("remove: %d, stored %q", code, stored())
	}
	wantCode(t, do(t, h, http.MethodGet, "/v1/memories", "other", "tok-team", nil), http.StatusOK, "after removing the list")
	// With no list, admin can be granted again.
	if code := patch(map[string]any{"admin": true}); code != http.StatusOK {
		t.Errorf("grant admin to an unrestricted key: want 200, got %d", code)
	}
}

// Rotation rewrites the secret and must not lift the restriction.
func TestRotateApiKeyPreservesNamespaces(t *testing.T) {
	h, ks := newKeysTestServer(t, "admin-secret", "")
	if err := ks.PutAPIKey(context.Background(), store.APIKey{
		Name: "team", Hash: hashOf("tok-team"), Namespaces: []string{"acme/team"},
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	rec := do(t, h, http.MethodPost, "/v1/keys/team/rotate", "", "admin-secret", nil)
	var out keyOut
	mustJSON(t, rec, &out)
	if rec.Code != http.StatusOK || out.Secret == "" || !slices.Equal(out.Namespaces, []string{"acme/team"}) {
		t.Fatalf("rotate: %d %+v", rec.Code, out)
	}
	if got := findKey(t, ks, "team").Namespaces; !slices.Equal(got, []string{"acme/team"}) {
		t.Fatalf("stored Namespaces after rotation = %q", got)
	}
	want403(t, do(t, h, http.MethodGet, "/v1/memories", "other", out.Secret, nil), "rotated key outside its namespaces")
	wantCode(t, do(t, h, http.MethodGet, "/v1/memories", "acme/team", out.Secret, nil), http.StatusOK, "rotated key inside its namespaces")
}

// A restricted key cannot reach the key API to change its own list.
func TestRestrictedKeyCannotEditKeys(t *testing.T) {
	h, ks := newKeysTestServer(t, "admin-secret", "")
	if err := ks.PutAPIKey(context.Background(), store.APIKey{
		Name: "team", Hash: hashOf("tok-team"), Namespaces: []string{"acme/team"},
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	for _, ns := range []string{"", "acme/team"} {
		want403(t, do(t, h, http.MethodPatch, "/v1/keys/team", ns, "tok-team", map[string]any{"namespaces": []string{}}), "self-edit with namespace "+ns)
		want403(t, do(t, h, http.MethodPost, "/v1/keys", ns, "tok-team", map[string]any{"name": "escape"}), "create a key with namespace "+ns)
	}
	if got := findKey(t, ks, "team").Namespaces; !slices.Equal(got, []string{"acme/team"}) {
		t.Fatalf("the key's list changed: %q", got)
	}
}
