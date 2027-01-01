package synth

import (
	"context"
	"errors"
	"net/http"
)

var (
	// ErrMissingAPIKey indicates that the selected LLM provider requires an API key
	// environment variable that was not set.
	ErrMissingAPIKey = errors.New("missing LLM API key")

	// ErrUnsupportedProvider indicates an unknown or unsupported LLM provider name.
	ErrUnsupportedProvider = errors.New("unsupported LLM provider")

	// ErrRepairExhausted indicates that the LLM failed to produce valid drawctl/ir/v1
	// IR with valid provenance and geometry within the allowed repair turns.
	ErrRepairExhausted = errors.New("LLM synthesis repair attempts exhausted")
)

// Message represents a single conversational turn sent to or received from an LLM.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// CompletionRequest holds a multi-turn completion request for a Completer.
type CompletionRequest struct {
	Model       string
	Messages    []Message
	Temperature float64
	MaxTokens   int
}

// TokenUsage reports optional token accounting returned by an LLM provider.
type TokenUsage struct {
	InputTokens  int `json:"input_tokens,omitempty"`
	OutputTokens int `json:"output_tokens,omitempty"`
}

// CompletionResponse carries the assistant text and metadata from a Completer.
type CompletionResponse struct {
	Content string
	Model   string
	Usage   TokenUsage
}

// Completer abstracts single-shot and multi-turn LLM text completion.
type Completer interface {
	Complete(ctx context.Context, req CompletionRequest) (CompletionResponse, error)
}

// ProviderConfig configures construction of a pure-Go net/http Completer adapter.
type ProviderConfig struct {
	Provider   string
	Model      string
	BaseURL    string
	Getenv     func(string) string
	HTTPClient *http.Client
}
