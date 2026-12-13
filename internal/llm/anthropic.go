package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

// AnthropicClient is a Client backed by an Anthropic Messages endpoint. It
// works against the real Anthropic API and against Anthropic-compatible
// providers (e.g. MiniMax) via a BaseURL override. The static system prompt is
// marked for prompt caching, but the mark only takes effect when the prompt
// reaches the model's minimum cacheable length — 512 to 4096 tokens depending
// on the Claude model. The built-in prompts are short. By character count the
// consolidation and distill prompts come to several hundred tokens, enough for
// a 512-token minimum at best and not for 1024 or more; the merge and assess
// prompts are around two hundred, under every minimum. So expect little or no
// cache saving from them. A prompt under the minimum is processed uncached
// without error, so the mark is harmless.
type AnthropicClient struct {
	client       anthropic.Client
	extra        []option.RequestOption
	model        string
	distillModel string
	maxTokens    int64
}

// NewAnthropic builds an Anthropic Messages client. Model is required; BaseURL
// is optional (defaults to the Anthropic API, override it for compatible
// providers).
func NewAnthropic(cfg Config) (*AnthropicClient, error) {
	if cfg.Model == "" {
		return nil, errors.New("llm: Model is required")
	}
	opts := []option.RequestOption{
		option.WithAPIKey(apiKeyOr(cfg.APIKey)),
		option.WithMaxRetries(maxRetries),
		option.WithHTTPClient(httpClientOr(cfg.HTTPClient, cfg.Timeout)),
	}
	if cfg.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(strings.TrimRight(cfg.BaseURL, "/")))
	}
	var extra []option.RequestOption
	for key, raw := range cfg.ExtraBody {
		extra = append(extra, option.WithJSONSet(key, raw))
	}
	for key, value := range cfg.ExtraHeaders {
		extra = append(extra, option.WithHeader(key, value))
	}
	return &AnthropicClient{
		client:       anthropic.NewClient(opts...),
		extra:        extra,
		model:        cfg.Model,
		distillModel: cfg.DistillModel,
		maxTokens:    maxTokensOr(cfg.MaxTokens),
	}, nil
}

// Consolidate asks the model how the new memory relates to the candidates.
func (c *AnthropicClient) Consolidate(ctx context.Context, in Input) (Decision, error) {
	payload, err := json.Marshal(in)
	if err != nil {
		return Decision{}, err
	}
	content, err := c.chat(ctx, systemPrompt, string(payload), true)
	if err != nil {
		return Decision{}, err
	}
	return decodeDecision(content)
}

// Distill compresses episodic memories into durable semantic facts.
func (c *AnthropicClient) Distill(ctx context.Context, in DistillInput) ([]Fact, error) {
	// Use a local copy so concurrent answer/consolidation calls keep Model.
	distiller := *c
	if c.distillModel != "" {
		distiller.model = c.distillModel
	}
	payload, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	content, err := distiller.chat(ctx, distillPromptFor(in), string(payload), true)
	if err != nil {
		return nil, err
	}
	return decodeFacts(content)
}

// Complete is a single-turn message returning the concatenated text blocks.
func (c *AnthropicClient) Complete(ctx context.Context, system, user string) (string, error) {
	return c.chat(ctx, system, user, false)
}

// MergeMemories merges a cluster of near-duplicate memory texts into one
// comprehensive memory via LLM, using the mergePrompt.
func (c *AnthropicClient) MergeMemories(ctx context.Context, contents []string) (string, error) {
	if len(contents) < 2 {
		if len(contents) == 1 {
			return contents[0], nil
		}
		return "", nil
	}
	input, err := json.Marshal(contents)
	if err != nil {
		return "", err
	}
	content, err := c.chat(ctx, mergePrompt, string(input), true)
	if err != nil {
		return "", err
	}
	var out struct {
		Content string `json:"content"`
	}
	if err := unmarshalLoose(content, &out); err != nil {
		return "", err
	}
	return out.Content, nil
}

// AssessImportance rates each memory text for intrinsic importance via LLM,
// using the assessPrompt. The result is positional — one entry per input, nil
// where the model declined — and a reply that does not line up is an error, so
// a caller never persists a score against the wrong memory.
func (c *AnthropicClient) AssessImportance(ctx context.Context, contents []string) ([]*float64, error) {
	if len(contents) == 0 {
		return nil, nil
	}
	input, err := json.Marshal(contents)
	if err != nil {
		return nil, err
	}
	content, err := c.chat(ctx, assessPrompt, string(input), true)
	if err != nil {
		return nil, err
	}
	return decodeScores(content, len(contents))
}

// ChatTools runs one round of a tool-calling conversation, translating the
// canonical tool/choice vocabulary to the Messages encoding: tool results
// become tool_result blocks in a user message (consecutive results coalesce
// into one), and ToolRequired maps to Anthropic's "any".
func (c *AnthropicClient) ChatTools(
	ctx context.Context, system string, turns []ChatTurn, tools []Tool, choice ToolChoice,
) (ChatResult, error) {
	var messages []anthropic.MessageParam
	for i := 0; i < len(turns); i++ {
		t := turns[i]
		switch t.Role {
		case RoleAssistant:
			blocks := []anthropic.ContentBlockParamUnion{}
			if t.Text != "" {
				blocks = append(blocks, anthropic.NewTextBlock(t.Text))
			}
			for _, call := range t.Calls {
				blocks = append(blocks, anthropic.NewToolUseBlock(call.ID, call.Args, call.Name))
			}
			messages = append(messages, anthropic.NewAssistantMessage(blocks...))
		case RoleTool:
			blocks := []anthropic.ContentBlockParamUnion{anthropic.NewToolResultBlock(t.CallID, t.Text, false)}
			for i+1 < len(turns) && turns[i+1].Role == RoleTool {
				i++
				blocks = append(blocks, anthropic.NewToolResultBlock(turns[i].CallID, turns[i].Text, false))
			}
			messages = append(messages, anthropic.NewUserMessage(blocks...))
		default:
			messages = append(messages, anthropic.NewUserMessage(anthropic.NewTextBlock(t.Text)))
		}
	}

	params := anthropic.MessageNewParams{
		Model:       c.model,
		MaxTokens:   c.maxTokens,
		Temperature: anthropic.Float(0),
		System: []anthropic.TextBlockParam{{
			Text:         system,
			CacheControl: anthropic.NewCacheControlEphemeralParam(),
		}},
		Messages: messages,
	}
	if len(tools) > 0 && choice != ToolNone {
		for _, tool := range tools {
			props, required := schemaProps(tool.Schema)
			params.Tools = append(params.Tools, anthropic.ToolUnionParam{OfTool: &anthropic.ToolParam{
				Name:        tool.Name,
				Description: anthropic.String(tool.Description),
				InputSchema: anthropic.ToolInputSchemaParam{Properties: props, Required: required},
			}})
		}
		switch choice {
		case ToolRequired:
			params.ToolChoice = anthropic.ToolChoiceUnionParam{OfAny: &anthropic.ToolChoiceAnyParam{}}
		default:
			params.ToolChoice = anthropic.ToolChoiceUnionParam{OfAuto: &anthropic.ToolChoiceAutoParam{}}
		}
	}

	msg, err := c.client.Messages.New(ctx, params, c.extra...)
	if err != nil {
		return ChatResult{}, fmt.Errorf("llm: anthropic chat tools: %w", err)
	}
	var out ChatResult
	var text strings.Builder
	for _, block := range msg.Content {
		switch block.Type {
		case "text":
			text.WriteString(block.Text)
		case "tool_use":
			out.Calls = append(out.Calls, ToolCall{ID: block.ID, Name: block.Name, Args: block.Input})
		}
	}
	out.Text = strings.TrimSpace(text.String())
	if out.Text == "" && len(out.Calls) == 0 {
		return ChatResult{}, fmt.Errorf("llm: anthropic: %w (stop_reason %q)", errEmptyResponse, msg.StopReason)
	}
	return out, nil
}

// chat sends a Messages request with the system prompt marked for caching, and
// concatenates the text blocks of the reply (skipping reasoning blocks, which
// some models — e.g. MiniMax M2 — always emit). jsonMode marks a reply that will
// be decoded as JSON: one cut off at the token budget is then ErrTruncated.
func (c *AnthropicClient) chat(ctx context.Context, system, user string, jsonMode bool) (string, error) {
	msg, err := c.client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:       c.model,
		MaxTokens:   c.maxTokens,
		Temperature: anthropic.Float(0),
		System: []anthropic.TextBlockParam{{
			Text:         system,
			CacheControl: anthropic.NewCacheControlEphemeralParam(),
		}},
		Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(anthropic.NewTextBlock(user)),
		},
	}, c.extra...)
	if err != nil {
		return "", fmt.Errorf("llm: anthropic: %w", err)
	}
	if jsonMode && msg.StopReason == anthropic.StopReasonMaxTokens {
		return "", fmt.Errorf("llm: anthropic: %w", ErrTruncated)
	}
	var b strings.Builder
	for _, block := range msg.Content {
		if block.Type == "text" {
			b.WriteString(block.Text)
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		// A reasoning-only reply (e.g. MiniMax M2 emitting only a thinking
		// block) has no text. Surface that distinctly so callers log
		// "no text" rather than a confusing downstream JSON decode error.
		return "", fmt.Errorf("llm: anthropic: %w (stop_reason %q)", errEmptyResponse, msg.StopReason)
	}
	return out, nil
}
