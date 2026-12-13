package llm

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDistillPromptAsksForScopeOnlyWhenSet(t *testing.T) {
	if strings.Contains(distillPromptFor(DistillInput{}), `"scope"`) {
		t.Error("the default prompt asks for a scope")
	}
	if !strings.Contains(distillPromptFor(DistillInput{PersonalScope: true}), `"scope":"personal|project"`) {
		t.Error("the scoped prompt does not ask for the scope field")
	}
	b, err := json.Marshal(DistillInput{Episodes: []Episode{{Content: "x"}}, PersonalScope: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "PersonalScope") || strings.Contains(string(b), "personal") {
		t.Errorf("PersonalScope leaked into the model input: %s", b)
	}
	facts, err := decodeFacts(`{"facts":[{"content":"prefers vim","category":"preference","scope":"personal"}]}`)
	if err != nil || len(facts) != 1 || facts[0].Scope != "personal" {
		t.Errorf("decoded %+v (%v), want the scope kept", facts, err)
	}
}
