package maintenance

import (
	"context"
	"sort"
	"strings"

	"github.com/eleboucher/memini/internal/httputil"
	"github.com/eleboucher/memini/internal/store"
)

// DefaultSplitKeys are the metadata keys, in priority order, that Split groups a
// namespace by. import_source_namespace is stamped by the importer when a merge
// discarded the source namespace, so it recovers a botched `--merge-into` import
// exactly; the rest cover the scope fields the mem0/agentmemory/mnemory adapters
// preserve (user_id/agent_id/run_id/project).
var DefaultSplitKeys = []string{"import_source_namespace", "user_id", "agent_id", "run_id", "project"}

// RenamespaceReport summarizes a Move or Split.
type RenamespaceReport struct {
	Moved   int            `json:"moved"`
	Targets map[string]int `json:"targets,omitempty"` // memories moved into each destination
	Skipped int            `json:"skipped"`           // left in place (no grouping key, or already in place)
	DryRun  bool           `json:"dry_run"`
}

// listAll returns every memory in a namespace, including superseded and expired
// ones, so a recovery move relocates the whole namespace (not just live rows).
func listAll(ctx context.Context, st store.Store, ns string) ([]string, []map[string]any, error) {
	mems, err := st.List(ctx, ns, store.Filter{IncludeSuperseded: true, IncludeExpired: true}, 0)
	if err != nil {
		return nil, nil, err
	}
	ids := make([]string, len(mems))
	metas := make([]map[string]any, len(mems))
	for i, m := range mems {
		ids[i] = m.ID
		metas[i] = m.Metadata
	}
	return ids, metas, nil
}

// reassignBatch bounds how many memories one Reassign transaction moves, so a
// large move never holds the write lock for the whole namespace.
const reassignBatch = 500

// Move relocates every memory in fromNS to toNS. A no-op when fromNS == toNS.
//
// The memories move in batches of reassignBatch, each its own transaction, so
// a move is not all-or-nothing: an error or interruption leaves the batches
// already committed in toNS and the rest in fromNS. Running the same move
// again finishes it. The link, API-key and pin renames run on every call, even
// when no memory is left to move, so a move interrupted after its last batch
// is completed by a re-run too.
func Move(ctx context.Context, st store.Store, fromNS, toNS string, dryRun bool) (RenamespaceReport, error) {
	rep := RenamespaceReport{DryRun: dryRun, Targets: map[string]int{}}
	if fromNS == toNS {
		return rep, nil
	}
	if dryRun {
		ids, _, err := listAll(ctx, st, fromNS)
		if err != nil {
			return rep, err
		}
		if len(ids) > 0 {
			rep.Moved = len(ids)
			rep.Targets[toNS] = len(ids)
		}
		return rep, nil
	}
	all := store.Filter{IncludeSuperseded: true, IncludeExpired: true}
	for {
		mems, err := st.List(ctx, fromNS, all, reassignBatch)
		if err != nil {
			return rep, err
		}
		if len(mems) == 0 {
			break
		}
		n, err := st.Reassign(ctx, fromNS, idsOf(mems), toNS)
		if err != nil {
			return rep, err
		}
		// Record each batch as it commits, so an error in a later batch or in
		// the renames below still reports what actually moved rather than a
		// misleading zero.
		rep.Moved += int(n)
		rep.Targets[toNS] += int(n)
		if n == 0 {
			break // the batch vanished under us; nothing left that can move
		}
	}
	// Namespace links are keyed by namespace, not by memory ID, so Reassign
	// never touches them: rewrite any link endpoint pointing at fromNS to
	// toNS too, on stores that support links at all (gap G5).
	if ls, ok := st.(store.LinkStore); ok {
		if err := ls.RenameLinkEndpoints(ctx, fromNS, toNS); err != nil {
			return rep, err
		}
	}
	// API keys' HomeNS/DefaultNS are keyed by namespace too, so Reassign never
	// touches them either: rewrite any key bound (home) or defaulted
	// (default) to fromNS, on stores that support the capability at all —
	// same not-atomic-with-Reassign, partial-progress-reporting convention as
	// the link rename above (rep.Moved is already recorded, so a failure here
	// still reports the true moved count rather than a misleading zero).
	if ks, ok := st.(store.APIKeyStore); ok {
		if err := ks.RenameAPIKeyNamespaces(ctx, fromNS, toNS); err != nil {
			return rep, err
		}
	}
	// Pins bind a project's identity (remote/toplevel) to a
	// namespace, keyed by that project — not by memory ID — so Reassign never
	// touches them either: rewrite any pin whose namespace is fromNS to toNS,
	// on stores that support the capability. Same not-atomic-with-Reassign,
	// partial-progress-reporting convention as the link and API-key renames
	// above (rep.Moved is already recorded), so a handshake for a moved project
	// keeps resolving to the memories rather than being orphaned at the old name.
	if pms, ok := st.(store.PinStore); ok {
		if err := pms.RenamePinNamespaces(ctx, fromNS, toNS); err != nil {
			return rep, err
		}
	}
	return rep, nil
}

// Split regroups a namespace by metadata, moving each record to the namespace
// named by the first of byKeys it carries. Records with no grouping key (or
// whose key equals fromNS) stay put and are counted as skipped. Pass nil byKeys
// to use DefaultSplitKeys. This is the recovery path for a store whose imports
// were collapsed into one pool.
func Split(ctx context.Context, st store.Store, fromNS string, byKeys []string, dryRun bool) (RenamespaceReport, error) {
	if len(byKeys) == 0 {
		byKeys = DefaultSplitKeys
	}
	rep := RenamespaceReport{DryRun: dryRun, Targets: map[string]int{}}

	ids, metas, err := listAll(ctx, st, fromNS)
	if err != nil {
		return rep, err
	}
	groups := map[string][]string{}
	for i, meta := range metas {
		// Targets come from stored metadata values, so normalize and validate
		// before minting a namespace from one: an oversized, NUL-bearing, or
		// "*"-bearing value would create a namespace the namespace header (or
		// read-set patterns) cannot address. Invalid targets stay put.
		target := httputil.NormalizeNamespace(firstMetaValue(meta, byKeys))
		if target == "" || target == fromNS ||
			httputil.ValidateNamespace(target) != nil || strings.Contains(target, "*") {
			rep.Skipped++
			continue
		}
		groups[target] = append(groups[target], ids[i])
	}

	// Deterministic order so dry-run and apply report the same way.
	for _, target := range sortedKeys(groups) {
		gids := groups[target]
		if dryRun {
			rep.Targets[target] = len(gids)
			rep.Moved += len(gids)
			continue
		}
		for start := 0; start < len(gids); start += reassignBatch {
			n, err := st.Reassign(ctx, fromNS, gids[start:min(start+reassignBatch, len(gids))], target)
			if err != nil {
				return rep, err
			}
			rep.Targets[target] += int(n)
			rep.Moved += int(n)
		}
	}
	return rep, nil
}

// firstMetaValue returns the first non-empty, trimmed string value among keys.
func firstMetaValue(meta map[string]any, keys []string) string {
	if meta == nil {
		return ""
	}
	for _, k := range keys {
		if s, ok := meta[k].(string); ok {
			if v := strings.TrimSpace(s); v != "" {
				return v
			}
		}
	}
	return ""
}

func sortedKeys(m map[string][]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
