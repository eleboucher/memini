package bench

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

// ReportVersion is the schema version of a written Report. ReadReport refuses
// any other version rather than comparing numbers of unknown meaning.
const ReportVersion = 1

// ReportConfig snapshots everything that shaped a run, so a report stays
// self-describing and two reports can be checked for comparability.
type ReportConfig struct {
	Suite        string  `json:"suite"`
	Dataset      string  `json:"dataset"`
	DatasetHash  string  `json:"dataset_hash,omitempty"`
	Holdout      string  `json:"holdout,omitempty"`
	SessionDoc   string  `json:"session_doc,omitempty"`
	IngestMode   string  `json:"ingest_mode"`
	Dated        bool    `json:"dated,omitempty"`
	Distill      bool    `json:"distill,omitempty"`
	Ks           []int   `json:"ks"`
	Limit        int     `json:"limit,omitempty"`
	Concurrency  int     `json:"concurrency"`
	FusionAlpha  float64 `json:"fusion_alpha"`
	PoolFactor   int     `json:"pool_factor,omitempty"`
	PoolFloor    int     `json:"pool_floor,omitempty"`
	Embedder     string  `json:"embedder,omitempty"`     // "fake" or "openai-compatible"
	EmbedFamily  string  `json:"embed_family,omitempty"` // "bag-of-words", or a public model family
	EmbedBaseURL string  `json:"embed_base_url,omitempty"`
	EmbedModel   string  `json:"embed_model,omitempty"`
	EmbedDims    int     `json:"embed_dims"`
	QueryPrefix  string  `json:"query_prefix,omitempty"`
	DocPrefix    string  `json:"doc_prefix,omitempty"`
	GitCommit    string  `json:"git_commit,omitempty"`
}

// QuestionOutcome is what each system returned for one question, kept so a
// regression can name the questions that got worse.
type QuestionOutcome struct {
	Query      string         `json:"query"`
	Category   string         `json:"category,omitempty"`
	Answerable bool           `json:"answerable"`
	Ranks      map[string]int `json:"ranks"` // system name -> first-gold rank within max K, -1 for none
	Plugin     *PluginOutcome `json:"plugin,omitempty"`
}

// Report is one benchmark run: its config, aggregate results and per-question
// outcomes.
type Report struct {
	Version   int               `json:"version"`
	Config    ReportConfig      `json:"config"`
	Results   []Result          `json:"results"`
	Plugin    *PluginResult     `json:"plugin,omitempty"`
	Stored    map[string]int    `json:"stored,omitempty"`
	Questions []QuestionOutcome `json:"questions,omitempty"`
}

// DatasetHash fingerprints a dataset and its supersession links: the hex
// SHA-256 of newline-terminated records with 0x00-separated fields.
func DatasetHash(ds *Dataset, superseded map[string]string) string {
	h := sha256.New()
	rec := func(fields ...string) {
		h.Write([]byte(strings.Join(fields, "\x00")))
		h.Write([]byte("\n"))
	}
	ts := func(t time.Time) string { return t.UTC().Format(time.RFC3339) }
	for _, it := range ds.Items {
		rec("i", it.ID, it.Group, ts(it.Time), it.Session, it.Content)
	}
	for _, q := range ds.Questions {
		rec("q", q.Query, q.Group, q.Category, ts(q.Now), strings.Join(q.Gold, ","), strings.Join(q.GoldAll, ","))
	}
	for _, k := range slices.Sorted(maps.Keys(superseded)) {
		rec("s", k, superseded[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// WriteReport writes r as indented JSON with a trailing newline, creating the
// parent directory.
func WriteReport(path string, r *Report) error {
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return fmt.Errorf("bench: encode report: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("bench: create report dir: %w", err)
	}
	if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
		return fmt.Errorf("bench: write report: %w", err)
	}
	return nil
}

// ReadReport reads a report, refusing any version this build does not write.
func ReadReport(path string) (*Report, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("bench: read report: %w", err)
	}
	var r Report
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("bench: parse report %s: %w", path, err)
	}
	if r.Version != ReportVersion {
		return nil, fmt.Errorf("bench: report %s is version %d, this build reads version %d", path, r.Version, ReportVersion)
	}
	return &r, nil
}

// Redacted returns the form that is committed: a deep copy with the endpoint,
// model name and git commit cleared and every timing zeroed, so regenerating
// a baseline without a behaviour change produces no diff. The receiver is
// not changed.
func (r *Report) Redacted() *Report {
	raw, err := json.Marshal(r)
	if err != nil {
		panic(fmt.Sprintf("bench: copy report: %v", err))
	}
	var c Report
	if err := json.Unmarshal(raw, &c); err != nil {
		panic(fmt.Sprintf("bench: copy report: %v", err))
	}
	c.Config.EmbedBaseURL, c.Config.EmbedModel, c.Config.GitCommit = "", "", ""
	for i := range c.Results {
		c.Results[i].P50Millis, c.Results[i].P95Millis, c.Results[i].IngestMs = 0, 0, 0
	}
	return &c
}

// Tolerance is how far a value may move before a comparison calls it a
// regression.
type Tolerance struct {
	Recall    float64 // allowed absolute drop in any recall or coverage value
	MRR       float64 // allowed absolute drop in MRR
	TokensRel float64 // allowed relative rise in tokens injected
	Harm      int     // allowed rise in any harm count
}

var (
	// GateTolerance is for the deterministic offline run, which has no noise.
	GateTolerance = Tolerance{Recall: 0, MRR: 0.005, TokensRel: 0.10, Harm: 0}
	// RealTolerance is for a real embedder, whose scores vary run to run.
	RealTolerance = Tolerance{Recall: 0.02, MRR: 0.02, TokensRel: 0.10, Harm: 2}
)

// ToleranceFor picks the tolerance matching the baseline's embedder.
func ToleranceFor(base *Report) Tolerance {
	if base.Config.Embedder == EmbedderFake {
		return GateTolerance
	}
	return RealTolerance
}

// Change is one value that differs between two reports.
type Change struct {
	Metric    string
	System    string // empty for plugin and stored metrics
	K         int    // 0 for plugin and stored metrics
	Base      float64
	Current   float64
	Regressed bool
	Questions []string // queries that got worse; filled only when Regressed
}

// Diff is the comparison of two reports.
type Diff struct {
	ConfigMismatch []string // JSON names of config fields that differ, plus "version"
	Changes        []Change // every value that differs, in report order
}

// Failed reports whether the reports are not comparable or anything regressed.
func (d Diff) Failed() bool {
	if len(d.ConfigMismatch) > 0 {
		return true
	}
	for _, c := range d.Changes {
		if c.Regressed {
			return true
		}
	}
	return false
}

// String renders one line per mismatch and per change.
func (d Diff) String() string {
	if len(d.ConfigMismatch) == 0 && len(d.Changes) == 0 {
		return "no changes"
	}
	var b strings.Builder
	for _, m := range d.ConfigMismatch {
		fmt.Fprintf(&b, "MISMATCH %s\n", m)
	}
	for _, c := range d.Changes {
		tag := "changed  "
		if c.Regressed {
			tag = "REGRESSED"
		}
		fmt.Fprintf(&b, "%s %s", tag, c.Metric)
		if c.System != "" {
			fmt.Fprintf(&b, " system=%s k=%d", c.System, c.K)
		}
		fmt.Fprintf(&b, " %.4f -> %.4f", c.Base, c.Current)
		if c.Regressed && len(c.Questions) > 0 {
			fmt.Fprintf(&b, " questions: %s", strings.Join(c.Questions, "; "))
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

const epsilon = 1e-9

// Compare diffs two reports on parsed values. Latency, ingest time, git
// commit, concurrency and the embedder endpoint and model name are ignored.
func Compare(base, cur *Report, tol Tolerance) Diff {
	var d Diff
	d.ConfigMismatch = configMismatch(base, cur)

	curRes := map[resKey]Result{}
	for _, r := range cur.Results {
		curRes[resKey{r.System, r.K}] = r
	}
	seen := map[resKey]bool{}
	missing := false
	for _, b := range base.Results {
		k := resKey{b.System, b.K}
		c, ok := curRes[k]
		if !ok {
			missing = true
			continue
		}
		seen[k] = true
		d.compareResult(base, cur, b, c, tol)
	}
	for k := range curRes {
		if !seen[k] {
			missing = true
		}
	}
	if missing {
		d.ConfigMismatch = append(d.ConfigMismatch, "results")
	}

	if base.Plugin != nil && cur.Plugin != nil {
		d.comparePlugin(base, cur, tol)
	}
	for _, tier := range sortedUnion(base.Stored, cur.Stored) {
		d.add(Change{Metric: "stored." + tier, Base: float64(base.Stored[tier]), Current: float64(cur.Stored[tier])})
	}
	return d
}

type resKey struct {
	system string
	k      int
}

func configMismatch(base, cur *Report) []string {
	var out []string
	check := func(name string, a, b any) {
		if !reflect.DeepEqual(a, b) {
			out = append(out, name)
		}
	}
	a, b := base.Config, cur.Config
	check("version", base.Version, cur.Version)
	check("suite", a.Suite, b.Suite)
	check("dataset", a.Dataset, b.Dataset)
	check("dataset_hash", a.DatasetHash, b.DatasetHash)
	check("holdout", a.Holdout, b.Holdout)
	check("session_doc", a.SessionDoc, b.SessionDoc)
	check("ingest_mode", a.IngestMode, b.IngestMode)
	check("dated", a.Dated, b.Dated)
	check("distill", a.Distill, b.Distill)
	check("ks", a.Ks, b.Ks)
	check("limit", a.Limit, b.Limit)
	check("fusion_alpha", a.FusionAlpha, b.FusionAlpha)
	check("pool_factor", a.PoolFactor, b.PoolFactor)
	check("pool_floor", a.PoolFloor, b.PoolFloor)
	check("embedder", a.Embedder, b.Embedder)
	check("embed_family", a.EmbedFamily, b.EmbedFamily)
	check("embed_dims", a.EmbedDims, b.EmbedDims)
	check("query_prefix", a.QueryPrefix, b.QueryPrefix)
	check("doc_prefix", a.DocPrefix, b.DocPrefix)
	switch {
	case (base.Plugin == nil) != (cur.Plugin == nil):
		out = append(out, "plugin")
	case base.Plugin != nil && base.Plugin.Request != cur.Plugin.Request:
		out = append(out, "plugin.request")
	}
	return out
}

func (d *Diff) add(c Change) {
	if c.Regressed || differs(c.Base, c.Current) {
		d.Changes = append(d.Changes, c)
	}
}

func differs(a, b float64) bool {
	diff := a - b
	return diff > epsilon || diff < -epsilon
}

func dropped(base, cur, tol float64) bool { return base-cur > tol+epsilon }

func (d *Diff) compareResult(base, cur *Report, b, c Result, tol Tolerance) {
	sys, k := b.System, b.K
	rank := func(r *Report, qi int) (int, bool) {
		if qi >= len(r.Questions) {
			return 0, false
		}
		v, ok := r.Questions[qi].Ranks[sys]
		return v, ok
	}
	forQuestions := func(worse func(br, cr int) bool) []string {
		var qs []string
		for qi := 0; qi < len(base.Questions) && qi < len(cur.Questions); qi++ {
			br, ok1 := rank(base, qi)
			cr, ok2 := rank(cur, qi)
			if ok1 && ok2 && worse(br, cr) {
				qs = append(qs, base.Questions[qi].Query)
			}
		}
		return qs
	}
	reg := func(m string, bv, cv float64, tolerance float64, worse func(br, cr int) bool) Change {
		ch := Change{Metric: m, System: sys, K: k, Base: bv, Current: cv, Regressed: dropped(bv, cv, tolerance)}
		if ch.Regressed && worse != nil {
			ch.Questions = forQuestions(worse)
		}
		return ch
	}
	d.add(reg("recall_at_k", b.RecallAtK, c.RecallAtK, tol.Recall, func(br, cr int) bool {
		return br >= 0 && br < k && (cr < 0 || cr >= k)
	}))
	// recall_all_at_k is gated like recall. A question's rank records only its
	// first gold hit, so a drop here cannot name the questions that lost one.
	d.add(reg("recall_all_at_k", b.RecallAllAtK, c.RecallAllAtK, tol.Recall, nil))
	d.add(reg("mrr", b.MRR, c.MRR, tol.MRR, func(br, cr int) bool {
		return br >= 0 && br < k && (cr < 0 || cr > br)
	}))
	d.add(reg("synthesis_coverage", b.SynthesisCoverage, c.SynthesisCoverage, tol.Recall, nil))
	d.add(Change{Metric: "tokens_injected_mean", System: sys, K: k, Base: b.TokensInjectedMean, Current: c.TokensInjectedMean})
	d.add(Change{Metric: "token_efficiency", System: sys, K: k, Base: b.TokenEfficiency, Current: c.TokenEfficiency})
	for _, cat := range sortedUnion(b.PerCategory, c.PerCategory) {
		d.add(Change{Metric: "per_category." + cat, System: sys, K: k, Base: b.PerCategory[cat], Current: c.PerCategory[cat]})
	}
	for _, cat := range sortedUnion(b.PerCategoryMRR, c.PerCategoryMRR) {
		d.add(Change{Metric: "per_category_mrr." + cat, System: sys, K: k, Base: b.PerCategoryMRR[cat], Current: c.PerCategoryMRR[cat]})
	}
}

func (d *Diff) comparePlugin(base, cur *Report, tol Tolerance) {
	bp, cp := base.Plugin, cur.Plugin
	forQuestions := func(worse func(bq, cq QuestionOutcome, bo, co *PluginOutcome) bool) []string {
		var qs []string
		for qi := 0; qi < len(base.Questions) && qi < len(cur.Questions); qi++ {
			bq, cq := base.Questions[qi], cur.Questions[qi]
			if bq.Plugin != nil && cq.Plugin != nil && worse(bq, cq, bq.Plugin, cq.Plugin) {
				qs = append(qs, bq.Query)
			}
		}
		return qs
	}
	named := func(ch Change, worse func(bq, cq QuestionOutcome, bo, co *PluginOutcome) bool) {
		if ch.Regressed {
			ch.Questions = forQuestions(worse)
		}
		d.add(ch)
	}
	count := func(m string, bv, cv int, worse func(bq, cq QuestionOutcome, bo, co *PluginOutcome) bool) {
		named(Change{Metric: m, Base: float64(bv), Current: float64(cv), Regressed: cv-bv > tol.Harm}, worse)
	}

	named(Change{Metric: "plugin.recall_at_limit", Base: bp.RecallAtLimit, Current: cp.RecallAtLimit,
		Regressed: dropped(bp.RecallAtLimit, cp.RecallAtLimit, tol.Recall)},
		func(_, _ QuestionOutcome, bo, co *PluginOutcome) bool { return bo.Hit && !co.Hit })
	named(Change{Metric: "plugin.tokens_injected_mean", Base: bp.TokensInjectedMean, Current: cp.TokensInjectedMean,
		Regressed: cp.TokensInjectedMean > bp.TokensInjectedMean*(1+tol.TokensRel)+epsilon},
		func(_, _ QuestionOutcome, bo, co *PluginOutcome) bool { return co.Tokens > bo.Tokens })
	d.add(Change{Metric: "plugin.hits_returned", Base: float64(bp.HitsReturned), Current: float64(cp.HitsReturned)})
	count("plugin.empty_answerable", bp.EmptyAnswerable, cp.EmptyAnswerable,
		func(bq, _ QuestionOutcome, bo, co *PluginOutcome) bool {
			return bq.Answerable && len(bo.IDs) > 0 && len(co.IDs) == 0
		})
	count("plugin.stale_questions", bp.StaleQuestions, cp.StaleQuestions,
		func(_, _ QuestionOutcome, bo, co *PluginOutcome) bool { return !bo.Stale && co.Stale })
	count("plugin.abstention_returned", bp.AbstentionReturned, cp.AbstentionReturned,
		func(bq, _ QuestionOutcome, bo, co *PluginOutcome) bool {
			return !bq.Answerable && len(bo.IDs) == 0 && len(co.IDs) > 0
		})
	count("plugin.abstention_hits", bp.AbstentionHits, cp.AbstentionHits,
		func(bq, _ QuestionOutcome, bo, co *PluginOutcome) bool {
			return !bq.Answerable && len(co.IDs) > len(bo.IDs)
		})
}

// sortedUnion returns the sorted union of the keys of two maps.
func sortedUnion[V any](a, b map[string]V) []string {
	set := map[string]bool{}
	for k := range a {
		set[k] = true
	}
	for k := range b {
		set[k] = true
	}
	return slices.Sorted(maps.Keys(set))
}
