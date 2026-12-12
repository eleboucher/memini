package llm_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eleboucher/memini/internal/llm"
)

// A reply cut off at the token budget is half a JSON document. Distill must
// report that as its own error rather than a JSON decode failure, while a
// free-text completion keeps the partial text.
func TestTruncatedReplyIsADistinctError(t *testing.T) {
	const openAIReply = `{"choices":[{"message":{"content":"{\"facts\":[{\"content\":\"half a fa"},"finish_reason":"length"}]}`
	const anthropicReply = `{"id":"msg_1","type":"message","role":"assistant","model":"m",
		"content":[{"type":"text","text":"{\"facts\":[{\"content\":\"half a fa"}],
		"stop_reason":"max_tokens","usage":{"input_tokens":1,"output_tokens":1}}`

	serve := func(body string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(body))
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	oa, _ := llm.NewOpenAI(llm.OpenAIConfig{BaseURL: serve(openAIReply), Model: "m"})
	an, _ := llm.NewAnthropic(llm.Config{BaseURL: serve(anthropicReply), Model: "m"})

	for name, c := range map[string]llm.Client{"openai": oa, "anthropic": an} {
		t.Run(name, func(t *testing.T) {
			_, err := c.Distill(context.Background(), llm.DistillInput{Episodes: []llm.Episode{{Content: "x"}}})
			if !errors.Is(err, llm.ErrTruncated) {
				t.Errorf("Distill error = %v, want ErrTruncated", err)
			}
			got, err := c.Complete(context.Background(), "sys", "user")
			if err != nil || got == "" {
				t.Errorf("Complete = %q, %v; a truncated free-text answer is still an answer", got, err)
			}
		})
	}
}
