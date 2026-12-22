package embed

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"

	"github.com/eleboucher/memini/internal/httputil"
)

// maxRetries bounds SDK retries on 5xx responses and connection errors, and on
// rate-limit (429) responses where failFastOnRateLimit leaves them to the SDK.
const maxRetries = 6

// queryMaxRetries is the retry bound for a recall query (EmbedQueryOne). A
// recall waits on the embed under a budget of a couple of seconds and degrades
// to keyword-only search past it, so retrying a failing endpoint six times
// with backoff only spends that budget; writes and background jobs keep
// maxRetries.
const queryMaxRetries = 1

// defaultHTTPTimeout bounds a single embeddings HTTP attempt so a hung endpoint
// cannot park a recall/import goroutine indefinitely. Each SDK retry gets a
// fresh attempt under this bound; callers also pass a request context.
const defaultHTTPTimeout = 60 * time.Second

// OpenAIConfig configures the OpenAI-compatible embeddings client.
type OpenAIConfig struct {
	BaseURL string // e.g. http://localhost:8081/v1
	APIKey  string // optional bearer token
	Model   string
	Dims    int
	// HTTPClient is optional; the SDK default is used when nil.
	HTTPClient *http.Client
}

// OpenAIClient calls an OpenAI-compatible /embeddings endpoint.
type OpenAIClient struct {
	client  openai.Client
	model   string
	dims    int
	metrics Metrics
}

// NewOpenAI builds an embeddings client. BaseURL and Model are required.
func NewOpenAI(cfg OpenAIConfig) (*OpenAIClient, error) {
	if cfg.BaseURL == "" {
		return nil, errors.New("embed: BaseURL is required")
	}
	if cfg.Model == "" {
		return nil, errors.New("embed: Model is required")
	}
	if cfg.Dims <= 0 {
		return nil, errors.New("embed: Dims must be positive")
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultHTTPTimeout, Transport: httputil.ReplayablePOST(httputil.NewBackendTransport())}
	}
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
		option.WithMiddleware(failFastOnRateLimit),
	}
	return &OpenAIClient{client: openai.NewClient(opts...), model: cfg.Model, dims: cfg.Dims}, nil
}

// SetMetrics installs an observability sink on this client. Reports real
// token usage from the API's Usage block. A nil m disables instrumentation.
func (c *OpenAIClient) SetMetrics(m Metrics) {
	if m == nil {
		c.metrics = nopMetrics{}
		return
	}
	c.metrics = m
}

// Dims returns the configured embedding dimensionality.
func (c *OpenAIClient) Dims() int { return c.dims }

// Embed returns one vector per text, preserving input order.
func (c *OpenAIClient) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	m := c.metrics
	if m == nil {
		m = nopMetrics{}
	}
	var opts []option.RequestOption
	if query, _ := ctx.Value(queryKey{}).(bool); query {
		opts = append(opts, option.WithMaxRetries(queryMaxRetries))
	}
	start := time.Now()
	resp, err := c.client.Embeddings.New(ctx, openai.EmbeddingNewParams{
		Model:          c.model,
		Input:          openai.EmbeddingNewParamsInputUnion{OfArrayOfStrings: texts},
		EncodingFormat: openai.EmbeddingNewParamsEncodingFormatFloat,
	}, opts...)
	if err != nil {
		m.Error("openai")
		return nil, fmt.Errorf("embed: %w", asRateLimit(err))
	}
	if len(resp.Data) != len(texts) {
		m.Error("openai")
		return nil, fmt.Errorf("embed: expected %d vectors, got %d", len(texts), len(resp.Data))
	}

	// Place by Index so order matches input even if the server reorders.
	vecs := make([][]float32, len(resp.Data))
	for _, d := range resp.Data {
		if d.Index < 0 || int(d.Index) >= len(vecs) || vecs[d.Index] != nil {
			m.Error("openai")
			return nil, fmt.Errorf("embed: vector index %d out of range or repeated", d.Index)
		}
		if len(d.Embedding.OfFloatArray) != c.dims {
			m.Error("openai")
			return nil, &DimensionMismatchError{Index: d.Index, Got: len(d.Embedding.OfFloatArray), Want: c.dims}
		}
		v := make([]float32, len(d.Embedding.OfFloatArray))
		for j, f := range d.Embedding.OfFloatArray {
			v[j] = float32(f)
		}
		vecs[d.Index] = v
	}
	tokens := 0
	if resp.Usage.TotalTokens > 0 {
		tokens = int(resp.Usage.TotalTokens)
	}
	m.Observe("openai", len(texts), tokens, time.Since(start))
	return vecs, nil
}

// DimensionMismatchError reports that the endpoint returned a vector whose
// width is not the configured one (MEMINI_EMBED_DIMS). Unlike an outage it does
// not clear on its own: every call fails the same way until the configuration
// or the model changes, so callers match it with errors.As to stop retrying.
type DimensionMismatchError struct {
	Index int64
	Got   int
	Want  int
}

func (e *DimensionMismatchError) Error() string {
	return fmt.Sprintf("embed: vector %d has %d dims, configured %d", e.Index, e.Got, e.Want)
}
