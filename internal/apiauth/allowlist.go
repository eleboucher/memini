package apiauth

import (
	"fmt"
	"strings"

	"github.com/eleboucher/memini/internal/httputil"
)

// NormalizeNamespaceAllowlist canonicalizes a key's namespace allowlist: each
// entry is normalized like a request namespace, must be a valid namespace with
// no "*", and duplicates are dropped. An entry that is empty after
// normalization is an error rather than a silent "allow everything". A nil or
// empty list stays nil, which means the key is not restricted.
func NormalizeNamespaceAllowlist(in []string) ([]string, error) {
	var out []string
	for _, raw := range in {
		ns := httputil.NormalizeNamespace(raw)
		if err := httputil.ValidateNamespace(ns); err != nil {
			return nil, fmt.Errorf("namespaces entry %q: %w", raw, err)
		}
		if strings.Contains(ns, "*") {
			return nil, fmt.Errorf("namespaces entry %q: \"*\" is not supported; an entry already covers everything under it", raw)
		}
		dup := false
		for _, have := range out {
			dup = dup || have == ns
		}
		if !dup {
			out = append(out, ns)
		}
	}
	return out, nil
}

// ValidateKeyNamespaces checks that a key's other fields are consistent with
// its (already normalized) allowlist. An admin key cannot carry one, because it
// could lift it through the key API. The default namespace must be inside it,
// or every request that names no namespace would be refused. The bound home is
// not checked: it is allowed in addition to the list (see AllowsNamespace).
func ValidateKeyNamespaces(allow []string, admin bool, defaultNS string) error {
	if len(allow) == 0 {
		return nil
	}
	if admin {
		return fmt.Errorf("an admin key cannot have a namespace allowlist: it could remove it through the key API")
	}
	if defaultNS != "" && !namespaceUnder(allow, defaultNS) {
		return fmt.Errorf("default_namespace %q is outside the key's namespaces %v", defaultNS, allow)
	}
	return nil
}

// namespaceUnder reports whether ns equals one of prefixes or sits below one,
// matching on whole path segments: "acme" covers "acme" and "acme/x", never
// "acme-evil".
func namespaceUnder(prefixes []string, ns string) bool {
	for _, p := range prefixes {
		if ns == p || strings.HasPrefix(ns, p+"/") {
			return true
		}
	}
	return false
}

// Restricted reports whether the key carries a namespace allowlist.
func (p Principal) Restricted() bool { return len(p.Namespaces) > 0 }

// AllowsNamespace reports whether the key may address ns. An unrestricted key
// may address anything. A restricted key may address a namespace equal to or
// below one of its allowlist entries, plus exactly its bound home namespace,
// which whoever created the key chose for it.
func (p Principal) AllowsNamespace(ns string) bool {
	if !p.Restricted() {
		return true
	}
	return namespaceUnder(p.Namespaces, ns) || (p.HomeNS != "" && ns == p.HomeNS)
}

// AllowsReadPattern is AllowsNamespace for an explicit read-set entry, which
// may end in "/*" to include everything below it.
func (p Principal) AllowsReadPattern(entry string) bool {
	ns, _ := strings.CutSuffix(strings.TrimSpace(entry), "/*")
	return p.AllowsNamespace(httputil.NormalizeNamespace(ns))
}

// AllowsVisibility reports whether the key may write from namespace ns with the
// given visibility. "project" and "personal" target ns and the home namespace,
// which are checked where they enter. Any other value names an ancestor of ns,
// by full path or by last segment; every ancestor it could name must be
// allowed.
func (p Principal) AllowsVisibility(ns, visibility string) bool {
	v := strings.TrimSpace(visibility)
	if !p.Restricted() || v == "" || v == "project" || v == "personal" {
		return true
	}
	for i := strings.LastIndexByte(ns, '/'); i > 0; i = strings.LastIndexByte(ns[:i], '/') {
		a := ns[:i]
		if (a == v || a[strings.LastIndexByte(a, '/')+1:] == v) && !p.AllowsNamespace(a) {
			return false
		}
	}
	return true
}

// NamespaceDenied is the message for a namespace the key may not address.
func (p Principal) NamespaceDenied(ns string) string {
	return fmt.Sprintf("namespace %q is outside the namespaces API key %q is limited to (%s)",
		ns, p.Name, strings.Join(p.Namespaces, ", "))
}

// HomeDenied is the warning for a home-namespace header that was dropped
// because it is outside the key's namespaces.
func (p Principal) HomeDenied(home string) string {
	return fmt.Sprintf("home namespace %q ignored: it is outside the namespaces API key %q is limited to", home, p.Name)
}
