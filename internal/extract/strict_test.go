package extract

import (
	"slices"
	"strings"
	"testing"
)

// TestTypedModes pins what each mode keeps. The loose column is today's
// behaviour and must not move; the strict column is the opt-in mode.
func TestTypedModes(t *testing.T) {
	narration := "I looked through the importer and the service packages to see how records flow from the " +
		"command line into the store. The reader walks every file, groups lines by session, and hands each " +
		"exchange to the writer, which stamps a namespace and a tier before it is embedded. There was one " +
		"error in the log from an earlier run, but nothing else stood out."
	for _, tc := range []struct {
		name   string
		text   string
		loose  []Kind
		strict []Kind
	}{
		{"decision with rationale",
			"We decided to use Postgres instead of SQLite because we need concurrent writes from multiple replicas.",
			[]Kind{KindDecision}, []Kind{KindDecision}},
		{"stated preference",
			"My convention is: always use snake_case for table columns. Please never use camelCase here.",
			[]Kind{KindPreference}, []Kind{KindPreference}},
		{"problem and fix",
			"The bug was a nil deref in the auth middleware. The fix was to guard the token lookup before dereferencing it.",
			[]Kind{KindProblem}, []Kind{KindProblem}},
		{"configuration fact",
			"By default the server listens on :8080, but you can override it with the MEMINI_HTTP_ADDR environment variable.",
			[]Kind{KindFact}, []Kind{KindFact}},
		{"how-to",
			"To configure the echo guard, you need to set MEMINI_TURN_ECHO_WINDOW to a duration like 5m.",
			[]Kind{KindHowTo}, []Kind{KindHowTo}},
		{"user turn keeps its fact and loses its label",
			"User: we always use pnpm in this repo, please never run npm install here.",
			[]Kind{KindPreference}, []Kind{KindPreference}},

		{"long narration with one generic marker word",
			narration,
			[]Kind{KindProblem}, nil},
		{"one phrase that satisfies two patterns",
			"The problem is in how the session list gets rendered on the settings page of the dashboard.",
			[]Kind{KindProblem}, nil},
		{"hedged decision",
			"Maybe we should go with Postgres instead of MySQL, I think it could be the better option here.",
			[]Kind{KindDecision}, nil},
		{"exchange in one segment",
			"user: which database did we pick?\nassistant: we decided to use Postgres instead of MySQL for the store.",
			[]Kind{KindDecision}, []Kind{KindDecision}},
		{"exchange whose markers sit in different turns",
			"user: did the deploy fail again on the staging cluster?\nassistant: yes, the rollout was resolved after a retry.",
			[]Kind{KindProblem}, nil},
		{"two markers in an over-long segment",
			"We decided to use a queue instead of synchronous calls. " + strings.Repeat("The writers stay decoupled from the readers. ", 10),
			[]Kind{KindDecision}, nil},
		{"plain chatter",
			"Here is the file you asked about. Let me know what you think of it overall.",
			nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := kinds(TypedMode(tc.text, false)); !slices.Equal(got, tc.loose) {
				t.Errorf("loose = %v, want %v", got, tc.loose)
			}
			if got := kinds(TypedMode(tc.text, true)); !slices.Equal(got, tc.strict) {
				t.Errorf("strict = %v, want %v", got, tc.strict)
			}
		})
	}
}

// A loose result is the whole exchange, labels included; a strict one is the
// turn that carried the markers.
func TestTypedStrictSplitsTurns(t *testing.T) {
	const text = "User: why did the import stall?\nAssistant: The bug was a stale cache entry. The fix was to key it by namespace."
	if got := Typed(text); len(got) != 1 || got[0].Content != text {
		t.Fatalf("loose = %+v, want the whole exchange", got)
	}
	got := TypedStrict(text)
	if len(got) != 1 {
		t.Fatalf("got %d extractions, want 1: %+v", len(got), got)
	}
	if want := "The bug was a stale cache entry. The fix was to key it by namespace."; got[0].Content != want {
		t.Errorf("content = %q, want %q", got[0].Content, want)
	}
}

func TestTypedModeLooseIsTyped(t *testing.T) {
	text := "user: The bug was a nil deref.\nassistant: The fix was a guard.\n\nMaybe we should use a queue instead of polling."
	want, got := Typed(text), TypedMode(text, false)
	if len(got) != len(want) {
		t.Fatalf("TypedMode(false) = %+v, Typed = %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("result %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func kinds(rs []Result) []Kind {
	out := make([]Kind, 0, len(rs))
	for _, r := range rs {
		out = append(out, r.Kind)
	}
	return out
}
