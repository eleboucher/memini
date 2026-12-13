package main

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/eleboucher/memini/internal/store"
)

func TestAddAPIKeyNamespaces(t *testing.T) {
	ks, err := keyStoreOf(openTestStore(t))
	if err != nil {
		t.Fatalf("keyStoreOf: %v", err)
	}
	ctx := context.Background()

	_, plain, err := addAPIKey(ctx, ks, "plain", keyAddOpts{})
	if err != nil || len(plain.Namespaces) != 0 {
		t.Fatalf("a key added without --namespaces must be unrestricted: %+v, %v", plain, err)
	}

	_, key, err := addAPIKey(ctx, ks, "team", keyAddOpts{Namespaces: &[]string{" /acme//team/ ", "shared"}})
	if err != nil || !slices.Equal(key.Namespaces, []string{"acme/team", "shared"}) {
		t.Fatalf("add with namespaces: %+v, %v", key, err)
	}
	// Rotation alone keeps the list.
	_, key, err = addAPIKey(ctx, ks, "team", keyAddOpts{})
	if err != nil || !slices.Equal(key.Namespaces, []string{"acme/team", "shared"}) {
		t.Fatalf("rotation must preserve the namespaces: %+v, %v", key, err)
	}
	// Combinations that would undo or strand it are refused and change nothing.
	if _, _, err := addAPIKey(ctx, ks, "team", keyAddOpts{Admin: new(true)}); err == nil {
		t.Error("granting admin to a restricted key must fail")
	}
	if _, _, err := addAPIKey(ctx, ks, "team", keyAddOpts{DefaultNS: new("other")}); err == nil {
		t.Error("a default namespace outside the list must fail")
	}
	if _, _, err := addAPIKey(ctx, ks, "bad", keyAddOpts{Namespaces: &[]string{"acme/*"}}); err == nil {
		t.Error("a wildcard entry must fail")
	}
	keys, err := ks.ListAPIKeys(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, k := range keys {
		if k.Name == "bad" || (k.Name == "team" && (k.Admin || k.DefaultNS != "" || !slices.Equal(k.Namespaces, []string{"acme/team", "shared"}))) {
			t.Fatalf("a refused change was stored: %+v", k)
		}
	}
	// An explicit empty list removes it.
	_, key, err = addAPIKey(ctx, ks, "team", keyAddOpts{Namespaces: &[]string{}})
	if err != nil || len(key.Namespaces) != 0 {
		t.Fatalf("an explicit empty list must remove the namespaces: %+v, %v", key, err)
	}
}

// The NAMESPACES column appears only when a key uses one, so the table is
// unchanged for everyone else.
func TestPrintAPIKeysNamespacesColumn(t *testing.T) {
	var buf bytes.Buffer
	printAPIKeys(&buf, []store.APIKey{{Name: "a"}, {Name: "b", ReadOnly: true}})
	if strings.Contains(buf.String(), "NAMESPACES") {
		t.Fatalf("no key is restricted, the table must not grow a column:\n%s", buf.String())
	}
	buf.Reset()
	printAPIKeys(&buf, []store.APIKey{{Name: "a"}, {Name: "b", Namespaces: []string{"acme/team", "shared"}}})
	if out := buf.String(); !strings.Contains(out, "NAMESPACES") || !strings.Contains(out, "acme/team,shared") {
		t.Fatalf("a restricted key must be shown with its namespaces:\n%s", out)
	}
}
