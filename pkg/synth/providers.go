package synth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	defaultProviderTimeout = 120 * time.Second
	maxHTTPResponseBytes   = 16 << 20 // 16 MiB

	defaultGeminiBaseURL    = "https://generativelanguage.googleapis.com/v1beta"
	defaultGeminiModel      = "gemini-2.5-pro"
	defaultAnthropicBaseURL = "https://api.anthropic.com"
	defaultAnthropicModel   = "claude-sonnet-4-20250514"
	defaultOpenAIBaseURL    = "https://api.openai.com/v1"
	defaultOpenAIModel      = "gpt-4o"
	defaultOllamaBaseURL    = "http://localhost:11434/v1"
	defaultOllamaModel      = "llama3.2"
)

// NewCompleter constructs a pure-Go net/http Completer for the configured LLM provider.
func NewCompleter(cfg ProviderConfig) (Completer, error) {
	getenv := cfg.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultProviderTimeout}
	}

	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	if provider == "" {
		provider = "gemini"
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	model := strings.TrimSpace(cfg.Model)

	switch provider {
	case "gemini":
		apiKey := strings.TrimSpace(getenv("GEMINI_API_KEY"))
		if apiKey == "" {
			return nil, fmt.Errorf("%w: GEMINI_API_KEY must be set for provider %q", ErrMissingAPIKey, provider)
		}
		if baseURL == "" {
			baseURL = defaultGeminiBaseURL
		}
		if model == "" {
			model = defaultGeminiModel
		}
		return &geminiCompleter{
			apiKey:  apiKey,
			baseURL: baseURL,
			model:   model,
			client:  client,
		}, nil

	case "anthropic":
		apiKey := strings.TrimSpace(getenv("ANTHROPIC_API_KEY"))
		if apiKey == "" {
			return nil, fmt.Errorf("%w: ANTHROPIC_API_KEY must be set for provider %q", ErrMissingAPIKey, provider)
		}
		if baseURL == "" {
			baseURL = defaultAnthropicBaseURL
		}
		if model == "" {
			model = defaultAnthropicModel
		}
		return &anthropicCompleter{
			apiKey:  apiKey,
			baseURL: baseURL,
			model:   model,
			client:  client,
		}, nil

	case "openai", "openai-compatible", "ollama":
		apiKey := strings.TrimSpace(getenv("OPENAI_API_KEY"))
		customBase := baseURL != ""
		switch provider {
		case "openai":
			if !customBase {
				if apiKey == "" {
					return nil, fmt.Errorf("%w: OPENAI_API_KEY must be set for provider %q (or configure a custom base_url)", ErrMissingAPIKey, provider)
				}
				baseURL = defaultOpenAIBaseURL
			}
			if model == "" {
				model = defaultOpenAIModel
			}
		case "openai-compatible":
			if !customBase {
				return nil, fmt.Errorf("provider %q requires a non-empty base_url (DRAWCTL_BASE_URL or --base-url)", provider)
			}
			if model == "" {
				model = defaultOpenAIModel
			}
		case "ollama":
			if !customBase {
				baseURL = defaultOllamaBaseURL
			}
			if model == "" {
				model = defaultOllamaModel
			}
		}
		return &openAICompleter{
			provider: provider,
			apiKey:   apiKey,
			baseURL:  baseURL,
			model:    model,
			client:   client,
		}, nil

	default:
		return nil, fmt.Errorf(
			"%w: %q (supported: gemini, anthropic, openai, openai-compatible, ollama)",
			ErrUnsupportedProvider,
			cfg.Provider,
		)
	}
}

// DefaultModelForProvider returns the default model name for a supported provider.
func DefaultModelForProvider(provider string) string {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "anthropic":
		return defaultAnthropicModel
	case "openai", "openai-compatible":
		return defaultOpenAIModel
	case "ollama":
		return defaultOllamaModel
	default:
		return defaultGeminiModel
	}
}

type geminiCompleter struct {
	apiKey  string
	baseURL string
	model   string
	client  *http.Client
}

type geminiRequest struct {
	SystemInstruction *geminiContent         `json:"systemInstruction,omitempty"`
	Contents          []geminiContent        `json:"contents"`
	GenerationConfig  geminiGenerationConfig `json:"generationConfig"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text string `json:"text"`
}

type geminiGenerationConfig struct {
	Temperature      float64 `json:"temperature"`
	MaxOutputTokens  int     `json:"maxOutputTokens,omitempty"`
	ResponseMimeType string  `json:"responseMimeType,omitempty"`
}

type geminiResponse struct {
	Candidates []struct {
		Content geminiContent `json:"content"`
	} `json:"candidates"`
	UsageMetadata struct {
		PromptTokenCount     int `json:"promptTokenCount"`
		CandidatesTokenCount int `json:"candidatesTokenCount"`
	} `json:"usageMetadata"`
	Error *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error"`
}

func (g *geminiCompleter) Complete(ctx context.Context, req CompletionRequest) (CompletionResponse, error) {
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = g.model
	}

	var sysParts []geminiPart
	contents := make([]geminiContent, 0, len(req.Messages))
	for _, m := range req.Messages {
		switch strings.ToLower(strings.TrimSpace(m.Role)) {
		case "system":
			if strings.TrimSpace(m.Content) != "" {
				sysParts = append(sysParts, geminiPart{Text: m.Content})
			}
		case "assistant", "model":
			contents = append(contents, geminiContent{
				Role:  "model",
				Parts: []geminiPart{{Text: m.Content}},
			})
		default:
			contents = append(contents, geminiContent{
				Role:  "user",
				Parts: []geminiPart{{Text: m.Content}},
			})
		}
	}

	payload := geminiRequest{
		Contents: contents,
		GenerationConfig: geminiGenerationConfig{
			Temperature:      req.Temperature,
			MaxOutputTokens:  req.MaxTokens,
			ResponseMimeType: "application/json",
		},
	}
	if len(sysParts) > 0 {
		payload.SystemInstruction = &geminiContent{Parts: sysParts}
	}

	endpoint := fmt.Sprintf("%s/models/%s:generateContent", g.baseURL, url.PathEscape(model))
	headers := map[string]string{
		"Content-Type":   "application/json",
		"x-goog-api-key": g.apiKey,
	}

	raw, status, err := doJSONPost(ctx, g.client, endpoint, headers, payload)
	if err != nil {
		return CompletionResponse{}, fmt.Errorf("gemini request: %w", err)
	}

	var resp geminiResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		if status >= 400 {
			return CompletionResponse{}, fmt.Errorf("gemini HTTP %d: %s", status, truncateBody(raw))
		}
		return CompletionResponse{}, fmt.Errorf("decode gemini response: %w", err)
	}
	if resp.Error != nil && resp.Error.Message != "" {
		return CompletionResponse{}, fmt.Errorf("gemini API error (%d %s): %s", resp.Error.Code, resp.Error.Status, resp.Error.Message)
	}
	if status >= 400 {
		return CompletionResponse{}, fmt.Errorf("gemini HTTP %d: %s", status, truncateBody(raw))
	}
	if len(resp.Candidates) == 0 {
		return CompletionResponse{}, fmt.Errorf("gemini returned no candidates")
	}

	var text strings.Builder
	for _, p := range resp.Candidates[0].Content.Parts {
		text.WriteString(p.Text)
	}
	if strings.TrimSpace(text.String()) == "" {
		return CompletionResponse{}, fmt.Errorf("gemini returned empty candidate content")
	}

	return CompletionResponse{
		Content: text.String(),
		Model:   model,
		Usage: TokenUsage{
			InputTokens:  resp.UsageMetadata.PromptTokenCount,
			OutputTokens: resp.UsageMetadata.CandidatesTokenCount,
		},
	}, nil
}

type anthropicCompleter struct {
	apiKey  string
	baseURL string
	model   string
	client  *http.Client
}

type anthropicRequest struct {
	Model       string             `json:"model"`
	MaxTokens   int                `json:"max_tokens"`
	Temperature *float64           `json:"temperature,omitempty"`
	System      string             `json:"system,omitempty"`
	Messages    []anthropicMessage `json:"messages"`
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type anthropicResponse struct {
	Model   string `json:"model"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Usage struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

func (a *anthropicCompleter) Complete(ctx context.Context, req CompletionRequest) (CompletionResponse, error) {
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = a.model
	}

	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 8192
	}

	var sysMsgs []string
	msgs := make([]anthropicMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		if role == "system" {
			if strings.TrimSpace(m.Content) != "" {
				sysMsgs = append(sysMsgs, m.Content)
			}
			continue
		}
		if role != "assistant" {
			role = "user"
		}
		msgs = append(msgs, anthropicMessage{
			Role:    role,
			Content: m.Content,
		})
	}

	temp := req.Temperature
	payload := anthropicRequest{
		Model:       model,
		MaxTokens:   maxTokens,
		Temperature: &temp,
		System:      strings.Join(sysMsgs, "\n\n"),
		Messages:    msgs,
	}

	endpoint := a.baseURL + "/v1/messages"
	if strings.HasSuffix(a.baseURL, "/v1") {
		endpoint = a.baseURL + "/messages"
	} else if strings.HasSuffix(a.baseURL, "/v1/messages") {
		endpoint = a.baseURL
	}

	headers := map[string]string{
		"Content-Type":      "application/json",
		"x-api-key":         a.apiKey,
		"anthropic-version": "2023-06-01",
	}

	raw, status, err := doJSONPost(ctx, a.client, endpoint, headers, payload)
	if err != nil {
		return CompletionResponse{}, fmt.Errorf("anthropic request: %w", err)
	}

	var resp anthropicResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		if status >= 400 {
			return CompletionResponse{}, fmt.Errorf("anthropic HTTP %d: %s", status, truncateBody(raw))
		}
		return CompletionResponse{}, fmt.Errorf("decode anthropic response: %w", err)
	}
	if resp.Error != nil && resp.Error.Message != "" {
		return CompletionResponse{}, fmt.Errorf("anthropic API error (%s): %s", resp.Error.Type, resp.Error.Message)
	}
	if status >= 400 {
		return CompletionResponse{}, fmt.Errorf("anthropic HTTP %d: %s", status, truncateBody(raw))
	}

	var text strings.Builder
	for _, block := range resp.Content {
		if block.Type == "" || block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	if strings.TrimSpace(text.String()) == "" {
		return CompletionResponse{}, fmt.Errorf("anthropic returned empty message content")
	}

	respModel := resp.Model
	if respModel == "" {
		respModel = model
	}
	return CompletionResponse{
		Content: text.String(),
		Model:   respModel,
		Usage: TokenUsage{
			InputTokens:  resp.Usage.InputTokens,
			OutputTokens: resp.Usage.OutputTokens,
		},
	}, nil
}

type openAICompleter struct {
	provider string
	apiKey   string
	baseURL  string
	model    string
	client   *http.Client
}

type openAIRequest struct {
	Model       string    `json:"model"`
	Messages    []Message `json:"messages"`
	Temperature float64   `json:"temperature"`
	MaxTokens   int       `json:"max_tokens,omitempty"`
}

type openAIResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message Message `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error"`
}

func (o *openAICompleter) Complete(ctx context.Context, req CompletionRequest) (CompletionResponse, error) {
	model := strings.TrimSpace(req.Model)
	if model == "" {
		model = o.model
	}

	msgs := make([]Message, 0, len(req.Messages))
	for _, m := range req.Messages {
		role := strings.ToLower(strings.TrimSpace(m.Role))
		switch role {
		case "system", "user", "assistant":
		default:
			role = "user"
		}
		msgs = append(msgs, Message{
			Role:    role,
			Content: m.Content,
		})
	}

	payload := openAIRequest{
		Model:       model,
		Messages:    msgs,
		Temperature: req.Temperature,
		MaxTokens:   req.MaxTokens,
	}

	endpoint := o.baseURL + "/chat/completions"
	if strings.HasSuffix(o.baseURL, "/chat/completions") {
		endpoint = o.baseURL
	}

	headers := map[string]string{
		"Content-Type": "application/json",
	}
	if o.apiKey != "" {
		headers["Authorization"] = "Bearer " + o.apiKey
	}

	raw, status, err := doJSONPost(ctx, o.client, endpoint, headers, payload)
	if err != nil {
		return CompletionResponse{}, fmt.Errorf("%s request: %w", o.provider, err)
	}

	var resp openAIResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		if status >= 400 {
			return CompletionResponse{}, fmt.Errorf("%s HTTP %d: %s", o.provider, status, truncateBody(raw))
		}
		return CompletionResponse{}, fmt.Errorf("decode %s response: %w", o.provider, err)
	}
	if resp.Error != nil && resp.Error.Message != "" {
		return CompletionResponse{}, fmt.Errorf("%s API error (%s): %s", o.provider, resp.Error.Type, resp.Error.Message)
	}
	if status >= 400 {
		return CompletionResponse{}, fmt.Errorf("%s HTTP %d: %s", o.provider, status, truncateBody(raw))
	}
	if len(resp.Choices) == 0 || strings.TrimSpace(resp.Choices[0].Message.Content) == "" {
		return CompletionResponse{}, fmt.Errorf("%s returned empty choices", o.provider)
	}

	respModel := resp.Model
	if respModel == "" {
		respModel = model
	}
	return CompletionResponse{
		Content: resp.Choices[0].Message.Content,
		Model:   respModel,
		Usage: TokenUsage{
			InputTokens:  resp.Usage.PromptTokens,
			OutputTokens: resp.Usage.CompletionTokens,
		},
	}, nil
}

func doJSONPost(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	headers map[string]string,
	payload any,
) ([]byte, int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, fmt.Errorf("marshal request body: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, 0, fmt.Errorf("create request: %w", err)
	}
	for k, v := range headers {
		httpReq.Header.Set(k, v)
	}

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxHTTPResponseBytes))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("read response body: %w", err)
	}
	return raw, resp.StatusCode, nil
}

func truncateBody(raw []byte) string {
	s := strings.TrimSpace(string(raw))
	if len(s) > 300 {
		return s[:300] + "..."
	}
	return s
}
