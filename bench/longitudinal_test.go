//go:build bench

package bench_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/embed/embedtest"
	"github.com/eleboucher/memini/internal/maintenance"
	"github.com/eleboucher/memini/internal/memory"
	"github.com/eleboucher/memini/internal/search"
	"github.com/eleboucher/memini/internal/service"
	"github.com/eleboucher/memini/internal/store"
	"github.com/eleboucher/memini/internal/store/sqlitevec"
)

// TestLongitudinalLifecycle replays ninety simulated days of one project's
// sessions and asks, at fixed checkpoints, whether the memory lifecycle earns
// its keep. Every other harness scores one recall over a store frozen at a
// single instant; none lets writes, recalls, and maintenance interleave over
// time, which is the only regime where reinforcement, decay, promotion,
// demotion, and dedup can change an outcome.
//
// Each simulated day: facts are introduced or updated, turn captures pile up
// chatter and restatements, the user recalls the topics they are working on,
// and the nightly maintenance runs. Both arms replay the identical script
// through the production no-LLM write and recall stack. They differ only in
// the lifecycle:
//
//	on  — shipped behaviour: recalls reinforce, tier TTLs apply and expired
//	      rows are purged (decay, MEMINI_STABILITY_K=1), the promoter and the
//	      stale-durable demoter run nightly, write-time dedup, fingerprint
//	      dedup, corroboration and contradiction invalidation are on, and the
//	      nightly vector dedup pass runs.
//	off — an append-only store: recalls do not reinforce, nothing expires,
//	      nothing is promoted, demoted, merged, corroborated or invalidated.
//
// At each checkpoint every introduced topic is probed without reinforcement
// (so measuring does not perturb either arm):
//
//	recall@k    — probes whose top k holds a memory stating the topic's
//	              current value.
//	precision@3 — share of all returned memories that state the probed
//	              topic's current value (chatter and stale values count
//	              against it).
//	stale@3     — probes of updated topics whose top 3 holds a memory stating
//	              only the superseded value.
//
// Half the topics are hot (recalled every other day) and half cold (never
// recalled between checkpoints); half are updated around day 30. No direction
// is gated: the result is the measurement, whichever way it falls.
//
// Needs a live embedder (MEMINI_SWEEP_EMBEDDERS, as the other sweeps) to mean
// anything. With none reachable it runs on the deterministic fake embedder as
// a smoke test of the harness; those numbers say nothing about memini.
func TestLongitudinalLifecycle(t *testing.T) {
	ctx := context.Background()
	embedders := sweepEmbedders(t, ctx)
	smoke := len(embedders) == 0
	if smoke {
		const dims = 256
		embedders = []sweepEmbedder{{name: "embedtest", e: embedtest.New(dims), dims: dims}}
		t.Log("no sweep embedder reachable: FAKE-EMBEDDER SMOKE RUN, not a measurement")
	}

	origK := memory.StabilityK
	defer func() { memory.StabilityK = origK }()

	// The nightly dedup pass logs at info on every simulated night.
	origLog := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
	defer slog.SetDefault(origLog)

	topics := longTopics()
	for _, emb := range embedders {
		t.Run(emb.name, func(t *testing.T) {
			cached, err := embed.NewCached(emb.e, 16384)
			if err != nil {
				t.Fatalf("embed cache: %v", err)
			}
			report := longReport{
				Embedder: emb.name, Dims: emb.dims, FakeEmbedder: smoke,
				Days: longDays, Topics: len(topics),
			}
			for _, lifecycle := range []bool{true, false} {
				report.Checkpoints = append(report.Checkpoints,
					runLongitudinal(t, ctx, cached, emb.dims, topics, lifecycle)...)
			}

			t.Logf("longitudinal lifecycle — %d topics over %d days, embedder=%s%s",
				len(topics), longDays, emb.name, map[bool]string{true: " (FAKE-EMBEDDER SMOKE)", false: ""}[smoke])
			t.Logf("%-4s %4s %7s %5s | %6s %6s | %6s %6s | %6s %6s",
				"arm", "day", "writes", "live", "R@3", "R@10", "hot@3", "cold@3", "P@3", "stale@3")
			for _, c := range report.Checkpoints {
				t.Logf("%-4s %4d %7d %5d | %5.1f%% %5.1f%% | %5.1f%% %5.1f%% | %5.1f%% %5.1f%%",
					c.Arm, c.Day, c.Writes, c.Live, c.RecallAt3*100, c.RecallAt10*100,
					c.HotRecallAt3*100, c.ColdRecallAt3*100, c.PrecisionAt3*100, c.StaleAt3*100)
			}

			// A fake-embedder run must never land beside real results.
			dir := "results"
			if smoke {
				dir = t.TempDir()
			}
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatalf("mkdir %s: %v", dir, err)
			}
			path := filepath.Join(dir, "longitudinal-"+emb.name+".json")
			buf, _ := json.MarshalIndent(report, "", "  ")
			if err := os.WriteFile(path, append(buf, '\n'), 0o644); err != nil {
				t.Fatalf("write %s: %v", path, err)
			}
			t.Logf("wrote %s", path)

			// Harness sanity only: the append-only arm can never lose a row.
			var prevLive int
			for _, c := range report.Checkpoints {
				if c.Arm != "off" {
					continue
				}
				if c.Live < prevLive {
					t.Errorf("off arm lost rows between checkpoints (%d -> %d): the arm is not append-only", prevLive, c.Live)
				}
				prevLive = c.Live
			}
		})
	}
}

const (
	longDays = 90
	longNS   = "longitudinal"
	// longUpdateDay is the first day a topic's value changes; updates spread
	// over the ten days after it.
	longUpdateDay = 30
)

var longCheckpointDays = []int{10, 20, 30, 45, 60, 90}

type longReport struct {
	Embedder     string           `json:"embedder"`
	Dims         int              `json:"dims"`
	FakeEmbedder bool             `json:"fake_embedder"`
	Days         int              `json:"days"`
	Topics       int              `json:"topics"`
	Checkpoints  []longCheckpoint `json:"checkpoints"`
}

type longCheckpoint struct {
	Arm    string `json:"arm"`
	Day    int    `json:"day"`
	Writes int    `json:"writes"`
	Live   int    `json:"live_memories"`
	Probes int    `json:"probes"`

	RecallAt3     float64 `json:"recall_at_3"`
	RecallAt10    float64 `json:"recall_at_10"`
	HotRecallAt3  float64 `json:"hot_recall_at_3"`
	ColdRecallAt3 float64 `json:"cold_recall_at_3"`
	PrecisionAt3  float64 `json:"precision_at_3"`
	StaleAt3      float64 `json:"stale_at_3"`
}

// longTopic is one decision the project makes: introduced on introDay, and for
// updated topics changed to newValue on updateDay. Hot topics are the ones the
// user keeps recalling.
type longTopic struct {
	subject, query  string
	value, newValue string
	introDay        int
	updateDay       int // 0 = never updated
	hot             bool
}

// current is the value in force on day.
func (tp longTopic) current(day int) string {
	if tp.updateDay > 0 && day >= tp.updateDay {
		return tp.newValue
	}
	return tp.value
}

// longUpdates are the replacement values for the updated (odd-indexed) topics
// of each reinforcement-corpus population, in order.
var longUpdates = [2][]string{
	{
		"SQLite with sqlite-vec", "three fixed retries with jitter", "a single Docker Compose host",
		"Kafka with one partition per tenant", "bcrypt with a cost of 12", "River on top of Postgres",
		"Meilisearch as a sidecar", "a single healthz endpoint", "WebSockets through the gateway",
		"an immutable S3 log bucket",
	},
	{
		"a hosted Unleash instance", "a date-based version header", "GitHub-hosted runners",
		"Jaeger with a Cassandra store", "Route 53 with weighted records",
		"a wildcard certificate from the corporate CA", "Opsgenie for every severity",
		"Dependabot with weekly batches", "Traefik with middleware chains",
		"a follow-the-sun rotation across three sites",
	},
}

// longTopics derives the script's topics from the reinforcement corpus (its
// subjects, decisions and probe queries), so both harnesses argue about the
// same facts.
func longTopics() []longTopic {
	corpus := buildReinforceCorpus()
	var out []longTopic
	for pi, pop := range [][]reinforceGold{corpus.upside, corpus.guardrail} {
		for i, g := range pop {
			subject, value, ok := strings.Cut(strings.TrimPrefix(g.texts[0], "Decision: for "), ", the team standardized on ")
			if !ok {
				panic("reinforcement corpus decision template changed: " + g.texts[0])
			}
			n := len(out)
			tp := longTopic{
				subject: subject, query: g.query, value: strings.TrimSuffix(value, "."),
				introDay: n % 20, hot: n%4 < 2,
			}
			if i%2 == 1 {
				tp.newValue = longUpdates[pi][i/2]
				tp.updateDay = longUpdateDay + n%10
			}
			out = append(out, tp)
		}
	}
	return out
}

func longDecision(subject, value string) string {
	return fmt.Sprintf("Decision: for %s, the team standardized on %s.", subject, value)
}

// longChatter and longRestatement are turn captures in the plugin shape (user
// text, blank line, assistant text), well past the episodic low-signal gate.
// Chatter never states the value; a restatement states the value in force.
func longChatter(tp longTopic, day int) string {
	return fmt.Sprintf("Anything new on %s?\n\nIn standup #%d we kept going back and forth about %s. "+
		"Several people had strong opinions on %s and nobody fully agreed on the details yet.",
		tp.subject, day, tp.subject, tp.subject)
}

func longRestatement(tp longTopic, day int) string {
	return fmt.Sprintf("Remind me where we landed on %s?\n\nQuick recap from day %d: %s is settled. "+
		"The team uses %s, and nobody wants to reopen that discussion this quarter.",
		tp.subject, day, tp.subject, tp.current(day))
}

func runLongitudinal(
	t *testing.T, ctx context.Context, e embed.Embedder, dims int, topics []longTopic, lifecycle bool,
) []longCheckpoint {
	arm := "off"
	if lifecycle {
		arm = "on"
	}
	st, err := sqlitevec.Open(ctx, filepath.Join(t.TempDir(), "long-"+arm+".db"), dims)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	t0 := time.Unix(1_700_000_000, 0).UTC().Truncate(24 * time.Hour)
	cur := t0
	clk := func() time.Time { return cur }

	// The write and recall stack is the production no-LLM one in both arms
	// (cmd/memini/root.go); only the lifecycle options differ.
	opts := []service.Option{
		service.WithClock(clk), service.WithSyncReinforce(),
		service.WithShortTermCap(1000),
		service.WithScoreFusion(search.DefaultFusionAlpha),
		service.WithTemporalTargeting(0.40, search.RegexAnchorExtractor{}),
		service.WithRecallMinScore(0.1),
		service.WithRecallSemanticReserve(2),
		service.WithEpisodicMinChars(120),
		service.WithDistillOnWrite(true),
		service.WithExtractOnWrite(true),
	}
	if lifecycle {
		memory.StabilityK = 1
		opts = append(opts,
			service.WithWriteDedup(0.625, service.WriteDedupHint),
			service.WithCorroboration(0.70),
			service.WithContradictionDownrank(0.625),
		)
	} else {
		memory.StabilityK = 0
		opts = append(opts,
			service.WithWriteDedup(0, service.WriteDedupOff),
			service.WithFingerprintDedup(false),
		)
	}
	svc := service.New(st, e, opts...)

	writes := 0
	never := -time.Second
	remember := func(in service.RememberInput) {
		in.Namespace = longNS
		if !lifecycle {
			in.TTL = &never
		}
		if _, err := svc.Remember(ctx, in); err != nil {
			t.Fatalf("%s arm: remember: %v", arm, err)
		}
		writes++
		cur = cur.Add(time.Minute)
	}
	capture := func(content, session string) {
		remember(service.RememberInput{
			Content: content, Tier: memory.TierEpisodic,
			Tags: []string{"turn-capture", "memini"}, Metadata: turnMeta(session),
		})
	}

	var out []longCheckpoint
	for day := range longDays + 1 {
		session := fmt.Sprintf("sess-day-%02d", day)
		cur = t0.Add(time.Duration(day)*24*time.Hour + 9*time.Hour)

		// Morning: the day's writes.
		for i, tp := range topics {
			switch {
			case day < tp.introDay:
				continue
			case day == tp.introDay:
				// A decision the agent saves explicitly, tier left to the classifier.
				remember(service.RememberInput{Content: longDecision(tp.subject, tp.value)})
			case day == tp.updateDay:
				remember(service.RememberInput{Content: longDecision(tp.subject, tp.newValue)})
			}
			if (day+i)%5 == 0 {
				capture(longChatter(tp, day), session)
			}
			if tp.hot && (day+i)%6 == 3 {
				capture(longRestatement(tp, day), session)
			}
		}
		svc.WaitBackground()

		// Afternoon: the user works on the hot topics.
		cur = t0.Add(time.Duration(day)*24*time.Hour + 15*time.Hour)
		for i, tp := range topics {
			if !tp.hot || day < tp.introDay || (day+i)%2 != 0 {
				continue
			}
			if _, err := svc.Recall(ctx, service.RecallInput{
				Namespace: longNS, Query: tp.query, Limit: 3, NoReinforce: !lifecycle,
				ExcludeMetadata: map[string]string{"session_id": session},
			}); err != nil {
				t.Fatalf("%s arm: day %d recall: %v", arm, day, err)
			}
		}
		svc.WaitBackground()

		// Night: maintenance, as the server's sweeper, promoter and dedup job
		// would run it.
		cur = t0.Add(time.Duration(day)*24*time.Hour + 23*time.Hour)
		if lifecycle {
			longMaintenance(t, ctx, svc, st, cur)
		}

		for _, cp := range longCheckpointDays {
			if cp == day {
				cur = cur.Add(30 * time.Minute)
				out = append(out, longProbe(t, ctx, svc, st, topics, arm, day, writes, cur))
			}
		}
	}
	return out
}

func longMaintenance(t *testing.T, ctx context.Context, svc *service.Service, st store.Store, now time.Time) {
	t.Helper()
	if _, err := maintenance.PurgeExpired(ctx, st, now); err != nil {
		t.Fatalf("purge expired: %v", err)
	}
	if _, err := maintenance.EnforceShortTermCap(ctx, st, 1000, now); err != nil {
		t.Fatalf("short-term cap: %v", err)
	}
	if _, err := maintenance.DemoteStale(ctx, st, now.Add(-168*time.Hour), now, nil); err != nil {
		t.Fatalf("demote stale: %v", err)
	}
	if _, err := svc.Promote(ctx); err != nil {
		t.Fatalf("promote: %v", err)
	}
	if _, err := svc.Dedup(ctx, service.DedupInput{Namespaces: []string{longNS}}); err != nil {
		t.Fatalf("dedup: %v", err)
	}
	svc.WaitBackground()
}

// longProbe asks every introduced topic's question, without reinforcement, and
// scores what comes back against the value in force that day.
func longProbe(
	t *testing.T, ctx context.Context, svc *service.Service, st store.Store,
	topics []longTopic, arm string, day, writes int, now time.Time,
) longCheckpoint {
	t.Helper()
	live, err := st.List(ctx, longNS, store.Filter{Now: now}, 0)
	if err != nil {
		t.Fatalf("list live: %v", err)
	}
	cp := longCheckpoint{Arm: arm, Day: day, Writes: writes, Live: len(live)}

	var hit3, hit10, hot, hotHit, cold, coldHit, returned, relevant, updated, stale int
	for _, tp := range topics {
		if day < tp.introDay {
			continue
		}
		cp.Probes++
		states := func(content, value string) bool {
			return strings.Contains(content, tp.subject) && strings.Contains(content, value)
		}
		// k=3 is the window every shipped integration injects; it is recalled on
		// its own because the window size shapes what the durable reserve does.
		recall := func(k int) []store.Scored {
			res, err := svc.Recall(ctx, service.RecallInput{Namespace: longNS, Query: tp.query, Limit: k, NoReinforce: true})
			if err != nil {
				t.Fatalf("%s arm: day %d probe k=%d: %v", arm, day, k, err)
			}
			return res
		}
		var in3, in10, stale3 bool
		isUpdated := tp.updateDay > 0 && day >= tp.updateDay
		for _, r := range recall(3) {
			returned++
			if states(r.Memory.Content, tp.current(day)) {
				relevant++
				in3 = true
			} else if isUpdated && states(r.Memory.Content, tp.value) {
				stale3 = true
			}
		}
		for _, r := range recall(10) {
			in10 = in10 || states(r.Memory.Content, tp.current(day))
		}
		if in3 {
			hit3++
		}
		if in10 {
			hit10++
		}
		if tp.hot {
			hot++
			if in3 {
				hotHit++
			}
		} else {
			cold++
			if in3 {
				coldHit++
			}
		}
		if isUpdated {
			updated++
			if stale3 {
				stale++
			}
		}
	}
	ratio := func(a, b int) float64 {
		if b == 0 {
			return 0
		}
		return float64(a) / float64(b)
	}
	cp.RecallAt3, cp.RecallAt10 = ratio(hit3, cp.Probes), ratio(hit10, cp.Probes)
	cp.HotRecallAt3, cp.ColdRecallAt3 = ratio(hotHit, hot), ratio(coldHit, cold)
	cp.PrecisionAt3, cp.StaleAt3 = ratio(relevant, returned), ratio(stale, updated)
	return cp
}
