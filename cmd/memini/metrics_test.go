package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/eleboucher/memini/internal/embed"
	"github.com/eleboucher/memini/internal/embed/embedtest"

	"github.com/prometheus/client_golang/prometheus"
)

// gatheredCounter pulls one counter's value out of a registry gather by metric
// name and exact label set; ok is false when no such series was collected.
func gatheredCounter(t *testing.T, reg *prometheus.Registry, name string, labels map[string]string) (float64, bool) {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}
	for _, f := range families {
		if f.GetName() != name {
			continue
		}
		for _, m := range f.GetMetric() {
			got := map[string]string{}
			for _, lp := range m.GetLabel() {
				got[lp.GetName()] = lp.GetValue()
			}
			if len(got) != len(labels) {
				continue
			}
			match := true
			for k, v := range labels {
				if got[k] != v {
					match = false
					break
				}
			}
			if match {
				return m.GetCounter().GetValue(), true
			}
		}
	}
	return 0, false
}

// TestInjectedMetrics covers the injection-telemetry collectors: one report's
// buckets land on memini_injected_memories_total{surface,result} with the
// injected count and each suppressed_* count, and the client token estimate
// accumulates on memini_injected_tokens_total{surface}. Asserted through a
// registry gather, so registration is proven along with the values.
func TestInjectedMetrics(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := newConsolidateMetrics(reg)

	// One report: 3 injected, 2 suppressed by seen, 1 by score, 412 tokens.
	m.InjectedResult("prompt", "injected", 3)
	m.InjectedResult("prompt", "suppressed_seen", 2)
	m.InjectedResult("prompt", "suppressed_score", 1)
	m.InjectedTokens("prompt", 412)
	// A later briefing report accumulates independently per surface.
	m.InjectedResult("briefing", "injected", 5)
	m.InjectedTokens("briefing", 100)
	m.InjectedTokens("briefing", 50)

	for _, tc := range []struct {
		surface, result string
		want            float64
	}{
		{"prompt", "injected", 3},
		{"prompt", "suppressed_seen", 2},
		{"prompt", "suppressed_score", 1},
		{"briefing", "injected", 5},
	} {
		got, ok := gatheredCounter(t, reg, "memini_injected_memories_total",
			map[string]string{"surface": tc.surface, "result": tc.result})
		if !ok || got != tc.want {
			t.Errorf("memini_injected_memories_total{surface=%q,result=%q} = %v (found=%v), want %v",
				tc.surface, tc.result, got, ok, tc.want)
		}
	}
	if got, ok := gatheredCounter(t, reg, "memini_injected_tokens_total",
		map[string]string{"surface": "prompt"}); !ok || got != 412 {
		t.Errorf("memini_injected_tokens_total{surface=prompt} = %v (found=%v), want 412", got, ok)
	}
	if got, ok := gatheredCounter(t, reg, "memini_injected_tokens_total",
		map[string]string{"surface": "briefing"}); !ok || got != 150 {
		t.Errorf("memini_injected_tokens_total{surface=briefing} = %v (found=%v), want 150", got, ok)
	}
}

// TestEmbedCallMetricsExposed drives the embed gate the way buildEmbedder
// wires it and reads the result back through the /metrics handler: the
// per-class latency histogram, the per-kind error counter and the breaker
// gauge must all be in the exposition, next to the unchanged backend series.
func TestEmbedCallMetricsExposed(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := newConsolidateMetrics(reg)
	m.SetBreakerState(func(dependency string) int {
		if dependency == "embedder" {
			return 1
		}
		return 0
	})

	gate := embed.NewGate(embedtest.New(4), embed.GateConfig{Metrics: m})
	if _, err := embed.EmbedQueryOne(t.Context(), gate, "q"); err != nil {
		t.Fatal(err)
	}
	if _, err := gate.Embed(embed.WithBackground(t.Context()), []string{"doc"}); err != nil {
		t.Fatal(err)
	}
	m.ObserveCall(embed.ClassWrite, "error", 5*time.Second)
	m.CallError(embed.ClassWrite, embed.KindTimeout)
	m.Observe("openai", 1, 3, time.Millisecond)

	rec := httptest.NewRecorder()
	promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	for _, want := range []string{
		`memini_embed_call_duration_seconds_count{class="recall",result="ok"} 1`,
		`memini_embed_call_duration_seconds_count{class="background",result="ok"} 1`,
		`memini_embed_call_duration_seconds_count{class="write",result="error"} 1`,
		`memini_embed_call_errors_total{class="write",kind="timeout"} 1`,
		`memini_recall_breaker_state{dependency="embedder"} 1`,
		`memini_recall_breaker_state{dependency="reranker"} 0`,
		`memini_embed_duration_seconds_count{backend="openai"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("/metrics is missing %s", want)
		}
	}
}

func TestConsolidateGateMetric(t *testing.T) {
	reg := prometheus.NewRegistry()
	m := newConsolidateMetrics(reg)
	m.ConsolidateGate(true)
	m.ConsolidateGate(true)
	m.ConsolidateGate(false)
	for result, want := range map[string]float64{"pass": 2, "skip": 1} {
		got, ok := gatheredCounter(t, reg, "memini_consolidate_gate_total", map[string]string{"result": result})
		if !ok || got != want {
			t.Errorf("memini_consolidate_gate_total{result=%q} = %v (found %v), want %v", result, got, ok, want)
		}
	}
}
