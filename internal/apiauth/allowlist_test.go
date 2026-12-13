package apiauth_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/eleboucher/memini/internal/apiauth"
)

func TestAllowsNamespaceMatchesWholeSegments(t *testing.T) {
	p := apiauth.Principal{Name: "k", Namespaces: []string{"acme", "teams/a b"}}
	for ns, want := range map[string]bool{
		"acme":            true,
		"acme/x":          true,
		"acme/x/y":        true,
		"acme-evil":       false,
		"acmeevil":        false,
		"acm":             false,
		"ACME":            false,
		"other/acme":      false,
		"other":           false,
		"":                false,
		"teams":           false,
		"teams/a b":       true,
		"teams/a b/c":     true,
		"teams/a":         false,
		"teams/a bc":      false,
		"acme/../other":   true, // a literal namespace under acme/, not a path
		"/acme":           false,
		"acme/":           true,
		"default":         false,
		"acme\x00":        false,
		"acme /x":         false,
		"teams/a b/../..": true,
	} {
		if got := p.AllowsNamespace(ns); got != want {
			t.Errorf("AllowsNamespace(%q) = %v, want %v", ns, got, want)
		}
	}
}

func TestUnrestrictedPrincipalAllowsEverything(t *testing.T) {
	for _, p := range []apiauth.Principal{{}, {Name: "k"}, {Name: "k", Namespaces: []string{}}} {
		if p.Restricted() {
			t.Errorf("%+v: Restricted() = true, want false", p)
		}
		for _, ns := range []string{"", "anything", "a/b/c"} {
			if !p.AllowsNamespace(ns) || !p.AllowsReadPattern(ns+"/*") || !p.AllowsVisibility(ns, "org") {
				t.Errorf("%+v must allow %q in every form", p, ns)
			}
		}
	}
}

// The bound home is a read leg the transports add, never an addressable
// namespace: addressing it would pull in its parents, links and subtree.
func TestBoundHomeIsNotAddressable(t *testing.T) {
	p := apiauth.Principal{Name: "k", HomeNS: "people/alice", Namespaces: []string{"acme"}}
	for _, ns := range []string{"people/alice", "people", "people/alice/notes", "people/bob"} {
		if p.AllowsNamespace(ns) || p.AllowsReadPattern(ns) || p.AllowsReadPattern(ns+"/*") {
			t.Errorf("%q must not be addressable by a key whose allowlist does not cover it", ns)
		}
	}
}

func TestAllowsReadPattern(t *testing.T) {
	p := apiauth.Principal{Name: "k", Namespaces: []string{"acme/team"}}
	for entry, want := range map[string]bool{
		"acme/team":      true,
		"acme/team/*":    true,
		" acme/team/* ":  true,
		"acme/team/x/*":  true,
		"/acme//team/":   true,
		"acme/*":         false,
		"acme":           false,
		"*":              false,
		"/*":             false,
		"other/*":        false,
		"acme/teammate":  false,
		"acme/team*":     false,
		"acme/teamx/*":   false,
		"acme/team/../*": true,
	} {
		if got := p.AllowsReadPattern(entry); got != want {
			t.Errorf("AllowsReadPattern(%q) = %v, want %v", entry, got, want)
		}
	}
}

func TestAllowsVisibility(t *testing.T) {
	p := apiauth.Principal{Name: "k", Namespaces: []string{"acme/team"}}
	const ns = "acme/team/proj/sub"
	for vis, want := range map[string]bool{
		"":               true,
		"project":        true,
		"personal":       true,
		"proj":           true, // acme/team/proj
		"acme/team/proj": true, // full path
		"team":           true, // acme/team, the allowlist entry itself
		"acme/team":      true,
		"acme":           false, // above the allowlist
		" acme ":         false,
		"nonsense":       true, // names no ancestor: the service rejects it
	} {
		if got := p.AllowsVisibility(ns, vis); got != want {
			t.Errorf("AllowsVisibility(%q, %q) = %v, want %v", ns, vis, got, want)
		}
	}
	// A segment name shared by an allowed and a disallowed ancestor is refused:
	// the write could land on either.
	q := apiauth.Principal{Name: "k", Namespaces: []string{"x/shared/y"}}
	if q.AllowsVisibility("x/shared/y/shared/z", "shared") {
		t.Error("an ambiguous ancestor name with one candidate outside the allowlist must be refused")
	}
}

func TestNormalizeNamespaceAllowlist(t *testing.T) {
	got, err := apiauth.NormalizeNamespaceAllowlist([]string{" /acme//team/ ", "acme/team", "other"})
	if err != nil || !slices.Equal(got, []string{"acme/team", "other"}) {
		t.Fatalf("got %q, %v; want [acme/team other]", got, err)
	}
	if got, err := apiauth.NormalizeNamespaceAllowlist(nil); err != nil || got != nil {
		t.Fatalf("nil list: got %q, %v; want nil", got, err)
	}
	for _, bad := range [][]string{{""}, {"/"}, {"  "}, {"acme/*"}, {"*"}, {"ok", "bad\x00"}, {strings.Repeat("a", 300)}} {
		if got, err := apiauth.NormalizeNamespaceAllowlist(bad); err == nil {
			t.Errorf("NormalizeNamespaceAllowlist(%q) = %q, want an error", bad, got)
		}
	}
}

func TestValidateKeyNamespaces(t *testing.T) {
	allow := []string{"acme"}
	if err := apiauth.ValidateKeyNamespaces(nil, true, "anything"); err != nil {
		t.Errorf("no allowlist must validate: %v", err)
	}
	if err := apiauth.ValidateKeyNamespaces(allow, false, "acme/x"); err != nil {
		t.Errorf("default inside the allowlist must validate: %v", err)
	}
	if err := apiauth.ValidateKeyNamespaces(allow, false, ""); err != nil {
		t.Errorf("no default must validate: %v", err)
	}
	if err := apiauth.ValidateKeyNamespaces(allow, true, ""); err == nil {
		t.Error("admin with an allowlist must be refused")
	}
	if err := apiauth.ValidateKeyNamespaces(allow, false, "acme-evil"); err == nil {
		t.Error("a default namespace outside the allowlist must be refused")
	}
}

func TestLoadFileKeysParsesNamespaces(t *testing.T) {
	fk, err := apiauth.LoadFileKeys(writeKeysFile(t, `
keys:
  - name: team
    secret: "tok-team"
    default_namespace: acme/team/app
    namespaces: ["/acme//team/", "shared"]
  - name: open
    secret: "tok-open"
`))
	if err != nil {
		t.Fatalf("LoadFileKeys: %v", err)
	}
	cfg := apiauth.New("", nil).WithFileKeys(fk)
	p, ok, err := cfg.Authenticate(context.Background(), "tok-team")
	if err != nil || !ok || p == nil {
		t.Fatalf("authenticate team: %v %v %v", p, ok, err)
	}
	if !slices.Equal(p.Namespaces, []string{"acme/team", "shared"}) {
		t.Fatalf("file key Namespaces = %q, want the normalized list", p.Namespaces)
	}
	if p.AllowsNamespace("acme") || !p.AllowsNamespace("acme/team/app") {
		t.Fatalf("file key allowlist is not enforced by the principal: %+v", p)
	}
	p, ok, err = cfg.Authenticate(context.Background(), "tok-open")
	if err != nil || !ok || p == nil || p.Restricted() {
		t.Fatalf("a file key with no namespaces must be unrestricted: %+v %v %v", p, ok, err)
	}
}

func TestLoadFileKeysRejectsBadNamespaces(t *testing.T) {
	for name, entry := range map[string]string{
		"wildcard":        `namespaces: ["acme/*"]`,
		"empty entry":     `namespaces: [""]`,
		"admin":           "admin: true\n    namespaces: [acme]",
		"default outside": "default_namespace: other\n    namespaces: [acme]",
	} {
		_, err := apiauth.LoadFileKeys(writeKeysFile(t, "keys:\n  - name: k\n    secret: s\n    "+entry+"\n"))
		if err == nil || !strings.Contains(err.Error(), `"k"`) {
			t.Errorf("%s: want a load error naming the entry, got %v", name, err)
		}
	}
}
