package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/shared"

	"github.com/eleboucher/memini/internal/httputil"
)

// OpenAIClient is a Client backed by an OpenAI-compatible /chat/completions
// endpoint.
type OpenAIClient struct {
	client       openai.Client
	model        string
	distillModel string
	maxTokens    int64
	extra        []option.RequestOption
}

// NewOpenAI builds a chat client. BaseURL and Model are required.
func NewOpenAI(cfg Config) (*OpenAIClient, error) {
	if cfg.BaseURL == "" {
		return nil, errors.New("llm: BaseURL is required")
	}
	if cfg.Model == "" {
		return nil, errors.New("llm: Model is required")
	}
	httpClient := httpClientOr(cfg.HTTPClient, cfg.Timeout)
	apiKey := cfg.APIKey
	if httputil.PlainHTTPBearer(cfg.BaseURL, apiKey) {
		httpClient = httputil.WithBearer(httpClient, apiKey)
		apiKey = ""
	}
	opts := []option.RequestOption{
		option.WithBaseURL(strings.TrimRight(cfg.BaseURL, "/")),
		option.WithAPIKey(apiKey),
		option.WithMaxRetries(maxRetries),
		option.WithHTTPClient(httpClient),
	}
	var extra []option.RequestOption
	for key, raw := range cfg.ExtraBody {
		extra = append(extra, option.WithJSONSet(key, raw))
	}
	for key, value := range cfg.ExtraHeaders {
		extra = append(extra, option.WithHeader(key, value))
	}
	return &OpenAIClient{
		client:       openai.NewClient(opts...),
		model:        cfg.Model,
		distillModel: cfg.DistillModel,
		maxTokens:    maxTokensOr(cfg.MaxTokens),
		extra:        extra,
	}, nil
}

// Consolidate asks the model how the new memory relates to the candidates.
func (c *OpenAIClient) Consolidate(ctx context.Context, in Input) (Decision, error) {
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
func (c *OpenAIClient) Distill(ctx context.Context, in DistillInput) ([]Fact, error) {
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

// Complete is a single-turn chat completion returning the assistant message text.
func (c *OpenAIClient) Complete(ctx context.Context, system, user string) (string, error) {
	return c.chat(ctx, system, user, false)
}

// MergeMemories merges a cluster of near-duplicate memory texts into one
// comprehensive memory via LLM, using the mergePrompt.
func (c *OpenAIClient) MergeMemories(ctx context.Context, contents []string) (string, error) {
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
func (c *OpenAIClient) AssessImportance(ctx context.Context, contents []string) ([]*float64, error) {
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
// canonical tool/choice vocabulary to the /chat/completions encoding.
func (c *OpenAIClient) ChatTools(
	ctx context.Context, system string, turns []ChatTurn, tools []Tool, choice ToolChoice,
) (ChatResult, error) {
	messages := make([]openai.ChatCompletionMessageParamUnion, 0, len(turns)+1)
	messages = append(messages, openai.SystemMessage(system))
	for _, t := range turns {
		switch t.Role {
		case RoleAssistant:
			a := openai.ChatCompletionAssistantMessageParam{}
			if t.Text != "" {
				a.Content.OfString = openai.String(t.Text)
			}
			for _, call := range t.Calls {
				a.ToolCalls = append(a.ToolCalls, openai.ChatCompletionMessageToolCallUnionParam{
					OfFunction: &openai.ChatCompletionMessageFunctionToolCallParam{
						ID: call.ID,
						Function: openai.ChatCompletionMessageFunctionToolCallFunctionParam{
							Name: call.Name, Arguments: string(call.Args),
						},
					},
				})
			}
			messages = append(messages, openai.ChatCompletionMessageParamUnion{OfAssistant: &a})
		case RoleTool:
			messages = append(messages, openai.ToolMessage(t.Text, t.CallID))
		default:
			messages = append(messages, openai.UserMessage(t.Text))
		}
	}

	params := openai.ChatCompletionNewParams{
		Model:       c.model,
		Messages:    messages,
		Temperature: openai.Float(0),
		MaxTokens:   openai.Int(c.maxTokens),
	}
	if len(tools) > 0 && choice != ToolNone {
		for _, tool := range tools {
			params.Tools = append(params.Tools, openai.ChatCompletionFunctionTool(shared.FunctionDefinitionParam{
				Name:        tool.Name,
				Description: openai.String(tool.Description),
				Parameters:  shared.FunctionParameters(tool.Schema),
			}))
		}
		params.ToolChoice = openai.ChatCompletionToolChoiceOptionUnionParam{OfAuto: openai.String(string(choice))}
	}

	resp, err := c.client.Chat.Completions.New(ctx, params, c.extra...)
	if err != nil {
		return ChatResult{}, fmt.Errorf("llm: chat tools: %w", err)
	}
	if len(resp.Choices) == 0 {
		return ChatResult{}, errors.New("llm: empty response")
	}
	msg := resp.Choices[0].Message
	out := ChatResult{Text: strings.TrimSpace(msg.Content)}
	for _, call := range msg.ToolCalls {
		if call.Type != "" && call.Type != "function" {
			continue
		}
		out.Calls = append(out.Calls, ToolCall{
			ID: call.ID, Name: call.Function.Name, Args: json.RawMessage(call.Function.Arguments),
		})
	}
	if out.Text == "" && len(out.Calls) == 0 {
		return ChatResult{}, fmt.Errorf("llm: openai: %w (finish_reason %q)", errEmptyResponse, resp.Choices[0].FinishReason)
	}
	return out, nil
}

func (c *OpenAIClient) chat(ctx context.Context, system, user string, jsonMode bool) (string, error) {
	params := openai.ChatCompletionNewParams{
		Model: c.model,
		Messages: []openai.ChatCompletionMessageParamUnion{
			openai.SystemMessage(system),
			openai.UserMessage(user),
		},
		Temperature: openai.Float(0),
		MaxTokens:   openai.Int(c.maxTokens),
	}
	if jsonMode {
		params.ResponseFormat = openai.ChatCompletionNewParamsResponseFormatUnion{
			OfJSONObject: &shared.ResponseFormatJSONObjectParam{},
		}
	}
	resp, err := c.client.Chat.Completions.New(ctx, params, c.extra...)
	if err != nil {
		return "", fmt.Errorf("llm: chat: %w", err)
	}
	if len(resp.Choices) == 0 {
		return "", errors.New("llm: empty response")
	}
	if jsonMode && resp.Choices[0].FinishReason == "length" {
		return "", fmt.Errorf("llm: openai: %w", ErrTruncated)
	}
	out := strings.TrimSpace(resp.Choices[0].Message.Content)
	if out == "" {
		// Reasoning models can return a choice whose content is empty (the
		// budget was spent on hidden reasoning). Surface it distinctly so
		// callers log "no text" rather than a confusing JSON decode error.
		return "", fmt.Errorf("llm: openai: %w (finish_reason %q)", errEmptyResponse, resp.Choices[0].FinishReason)
	}
	return out, nil
}
