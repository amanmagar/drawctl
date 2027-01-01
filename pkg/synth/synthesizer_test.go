package synth_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/amanmagar/drawctl/pkg/extract"
	"github.com/amanmagar/drawctl/pkg/facts"
	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/render"
	"github.com/amanmagar/drawctl/pkg/synth"
)

type scriptedCompleter struct {
	mu       sync.Mutex
	requests []synth.CompletionRequest
	replies  []func(req synth.CompletionRequest) (synth.CompletionResponse, error)
}

func (s *scriptedCompleter) Complete(_ context.Context, req synth.CompletionRequest) (synth.CompletionResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := len(s.requests)
	// Defensive copy of messages for later assertions.
	reqCopy := req
	reqCopy.Messages = append([]synth.Message(nil), req.Messages...)
	s.requests = append(s.requests, reqCopy)
	if idx >= len(s.replies) {
		return synth.CompletionResponse{}, errors.New("unexpected extra Complete call")
	}
	return s.replies[idx](req)
}

func (s *scriptedCompleter) Calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.requests)
}

func (s *scriptedCompleter) Requests() []synth.CompletionRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]synth.CompletionRequest, len(s.requests))
	copy(out, s.requests)
	return out
}

func createSampleGoRepo(t *testing.T) string {
	t.Helper()
	root := t.TempDir()

	files := map[string]string{
		"go.mod": "module github.com/acme/ordersvc\n\ngo 1.23\n",
		"cmd/api/main.go": `package main

import (
	"net/http"
	"github.com/acme/ordersvc/internal/service"
)

func main() {
	svc := service.New()
	http.HandleFunc("/orders", svc.Handle)
	_ = http.ListenAndServe(":8080", nil)
}
`,
		"internal/service/order.go": `package service

import "net/http"

type OrderService struct{}

func New() *OrderService { return &OrderService{} }
func (s *OrderService) Handle(w http.ResponseWriter, r *http.Request) {}
`,
		"internal/service/service_test.go": `package service_test

import "testing"

func TestOrderBlackBox(t *testing.T) {}
`,
		"internal/mock/mock_store.go": `package mock

type MockStore struct{}
`,
	}

	for rel, content := range files {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	return root
}

func validContainersIRJSON(t *testing.T, extraNode bool) string {
	t.Helper()
	nodes := []ir.Node{
		{
			ID:    "client",
			Label: "External Client",
			Role:  "external",
			Plane: ir.PlaneExternal,
		},
		{
			ID:         "api_gateway",
			Label:      "API Gateway",
			Sublabel:   "HTTP :8080",
			Role:       "gateway",
			Plane:      ir.PlaneEdge,
			Provenance: []string{"cmd/api/main.go"},
		},
		{
			ID:         "order_svc",
			Label:      "Order Service",
			Sublabel:   "Go Handler",
			Role:       "service",
			Plane:      ir.PlaneControl,
			Provenance: []string{"internal/service/order.go"},
		},
	}
	edges := []ir.Edge{
		{ID: "e_client_api", Source: "client", Target: "api_gateway", Label: "HTTPS", Protocol: "https", Kind: ir.KindData},
		{ID: "e_api_order", Source: "api_gateway", Target: "order_svc", Label: "Dispatch", Protocol: "http", Kind: ir.KindControl},
	}
	if extraNode {
		nodes = append(nodes, ir.Node{
			ID:         "order_worker",
			Label:      "Order Worker",
			Sublabel:   "Async Queue",
			Role:       "worker",
			Plane:      ir.PlaneData,
			Provenance: []string{"internal/service/order.go"},
		})
		edges = append(edges, ir.Edge{
			ID: "e_order_worker", Source: "order_svc", Target: "order_worker", Label: "Enqueue", Protocol: "async", Kind: ir.KindAsync,
		})
	}

	doc := ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title: "Order Service Architecture",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Containers",
				Nodes: nodes,
				Edges: edges,
			},
		},
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal IR: %v", err)
	}
	return string(raw)
}

type handlerRoundTripper struct {
	handler http.Handler
}

func (rt handlerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	rt.handler.ServeHTTP(rec, req)
	resp := rec.Result()
	resp.Request = req
	return resp, nil
}

func newOfflineHTTPClient(h http.Handler) *http.Client {
	return &http.Client{Transport: handlerRoundTripper{handler: h}}
}

func TestProviderAdapters_OfflineHTTP(t *testing.T) {
	t.Parallel()

	t.Run("gemini adapter headers, request format, and response parsing", func(t *testing.T) {
		t.Parallel()
		var gotPath, gotKey string
		var gotBody map[string]any

		client := newOfflineHTTPClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotKey = r.Header.Get("x-goog-api-key")
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				t.Fatalf("decode gemini req: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"candidates": [{"content": {"role": "model", "parts": [{"text": "{\"schema\":\"drawctl/ir/v1\"}"}]}}],
				"usageMetadata": {"promptTokenCount": 42, "candidatesTokenCount": 17}
			}`))
		}))

		c, err := synth.NewCompleter(synth.ProviderConfig{
			Provider:   "gemini",
			Model:      "gemini-2.5-pro",
			BaseURL:    "https://gemini.local/v1beta",
			HTTPClient: client,
			Getenv: func(k string) string {
				if k == "GEMINI_API_KEY" {
					return "test-gemini-key"
				}
				return ""
			},
		})
		if err != nil {
			t.Fatalf("NewCompleter: %v", err)
		}

		resp, err := c.Complete(context.Background(), synth.CompletionRequest{
			Messages: []synth.Message{
				{Role: "system", Content: "sys prompt"},
				{Role: "user", Content: "user prompt"},
				{Role: "assistant", Content: "bad json"},
				{Role: "user", Content: "fix json"},
			},
			Temperature: 0.1,
		})
		if err != nil {
			t.Fatalf("Complete: %v", err)
		}
		if gotPath != "/v1beta/models/gemini-2.5-pro:generateContent" {
			t.Fatalf("path = %q", gotPath)
		}
		if gotKey != "test-gemini-key" {
			t.Fatalf("x-goog-api-key = %q", gotKey)
		}
		if gotBody["systemInstruction"] == nil {
			t.Fatalf("expected systemInstruction in Gemini request")
		}
		contents, _ := gotBody["contents"].([]any)
		if len(contents) != 3 {
			t.Fatalf("len(contents) = %d, want 3", len(contents))
		}
		if resp.Content != `{"schema":"drawctl/ir/v1"}` {
			t.Fatalf("resp.Content = %q", resp.Content)
		}
		if resp.Usage.InputTokens != 42 || resp.Usage.OutputTokens != 17 {
			t.Fatalf("usage = %+v", resp.Usage)
		}
	})

	t.Run("anthropic adapter headers and response parsing", func(t *testing.T) {
		t.Parallel()
		var gotPath, gotKey, gotVer string
		var gotBody map[string]any

		client := newOfflineHTTPClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotKey = r.Header.Get("x-api-key")
			gotVer = r.Header.Get("anthropic-version")
			if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
				t.Fatalf("decode anthropic req: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"model": "claude-sonnet-4-20250514",
				"content": [{"type": "text", "text": "{\"ok\":true}"}],
				"usage": {"input_tokens": 100, "output_tokens": 25}
			}`))
		}))

		c, err := synth.NewCompleter(synth.ProviderConfig{
			Provider:   "anthropic",
			Model:      "claude-sonnet-4-20250514",
			BaseURL:    "https://anthropic.local",
			HTTPClient: client,
			Getenv: func(k string) string {
				if k == "ANTHROPIC_API_KEY" {
					return "test-anthropic-key"
				}
				return ""
			},
		})
		if err != nil {
			t.Fatalf("NewCompleter: %v", err)
		}

		resp, err := c.Complete(context.Background(), synth.CompletionRequest{
			Messages: []synth.Message{
				{Role: "system", Content: "be strict"},
				{Role: "user", Content: "generate"},
			},
		})
		if err != nil {
			t.Fatalf("Complete: %v", err)
		}
		if gotPath != "/v1/messages" {
			t.Fatalf("path = %q, want /v1/messages", gotPath)
		}
		if gotKey != "test-anthropic-key" || gotVer != "2023-06-01" {
			t.Fatalf("headers key=%q version=%q", gotKey, gotVer)
		}
		if gotBody["system"] != "be strict" {
			t.Fatalf("system = %v", gotBody["system"])
		}
		if resp.Content != `{"ok":true}` || resp.Usage.InputTokens != 100 || resp.Usage.OutputTokens != 25 {
			t.Fatalf("resp = %+v", resp)
		}
	})

	t.Run("openai-compatible and ollama allow empty OPENAI_API_KEY with custom base_url", func(t *testing.T) {
		t.Parallel()
		for _, provider := range []string{"openai", "openai-compatible", "ollama"} {
			var gotAuth string
			var gotPath string
			client := newOfflineHTTPClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				gotAuth = r.Header.Get("Authorization")
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{
					"model": "qwen2.5-coder",
					"choices": [{"message": {"role": "assistant", "content": "{\"schema\":\"drawctl/ir/v1\"}"}}],
					"usage": {"prompt_tokens": 10, "completion_tokens": 5}
				}`))
			}))

			c, err := synth.NewCompleter(synth.ProviderConfig{
				Provider:   provider,
				Model:      "qwen2.5-coder",
				BaseURL:    "http://localhost:11434/v1",
				HTTPClient: client,
				Getenv:     func(string) string { return "" },
			})
			if err != nil {
				t.Fatalf("provider %s with custom BaseURL & empty key failed: %v", provider, err)
			}

			resp, err := c.Complete(context.Background(), synth.CompletionRequest{
				Messages: []synth.Message{{Role: "user", Content: "hi"}},
			})
			if err != nil {
				t.Fatalf("provider %s Complete failed: %v", provider, err)
			}
			if gotPath != "/v1/chat/completions" {
				t.Fatalf("provider %s path = %q", provider, gotPath)
			}
			if gotAuth != "" {
				t.Fatalf("provider %s unexpectedly sent Authorization=%q with empty key", provider, gotAuth)
			}
			if resp.Content != `{"schema":"drawctl/ir/v1"}` {
				t.Fatalf("provider %s content = %q", provider, resp.Content)
			}
		}
	})

	t.Run("missing api keys and unsupported provider errors", func(t *testing.T) {
		t.Parallel()
		emptyEnv := func(string) string { return "" }

		if _, err := synth.NewCompleter(synth.ProviderConfig{Provider: "gemini", Getenv: emptyEnv}); !errors.Is(err, synth.ErrMissingAPIKey) {
			t.Fatalf("gemini err = %v, want ErrMissingAPIKey", err)
		}
		if _, err := synth.NewCompleter(synth.ProviderConfig{Provider: "anthropic", Getenv: emptyEnv}); !errors.Is(err, synth.ErrMissingAPIKey) {
			t.Fatalf("anthropic err = %v, want ErrMissingAPIKey", err)
		}
		if _, err := synth.NewCompleter(synth.ProviderConfig{Provider: "openai", Getenv: emptyEnv}); !errors.Is(err, synth.ErrMissingAPIKey) {
			t.Fatalf("openai without base_url err = %v, want ErrMissingAPIKey", err)
		}
		if _, err := synth.NewCompleter(synth.ProviderConfig{Provider: "openai-compatible", Getenv: emptyEnv}); err == nil {
			t.Fatalf("openai-compatible without base_url expected error")
		}
		if _, err := synth.NewCompleter(synth.ProviderConfig{Provider: "unknown-llm", Getenv: emptyEnv}); !errors.Is(err, synth.ErrUnsupportedProvider) {
			t.Fatalf("unknown provider err = %v, want ErrUnsupportedProvider", err)
		}
	})

	t.Run("http error responses return actionable error", func(t *testing.T) {
		t.Parallel()
		client := newOfflineHTTPClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"type":"rate_limit_error","message":"slow down"}}`))
		}))

		c, err := synth.NewCompleter(synth.ProviderConfig{
			Provider:   "anthropic",
			BaseURL:    "https://anthropic.local/v1",
			HTTPClient: client,
			Getenv:     func(string) string { return "sk-ant-test" },
		})
		if err != nil {
			t.Fatalf("NewCompleter: %v", err)
		}
		_, err = c.Complete(context.Background(), synth.CompletionRequest{
			Messages: []synth.Message{{Role: "user", Content: "hi"}},
		})
		if err == nil || !strings.Contains(err.Error(), "slow down") {
			t.Fatalf("expected rate limit error message, got: %v", err)
		}
	})
}

func TestGenerate_PrunesDemotedAndRepairsMalformedJSON(t *testing.T) {
	t.Parallel()
	repoDir := createSampleGoRepo(t)
	outPrefix := filepath.Join(t.TempDir(), "out", "arch")

	validJSON := validContainersIRJSON(t, false)
	fake := &scriptedCompleter{
		replies: []func(req synth.CompletionRequest) (synth.CompletionResponse, error){
			func(req synth.CompletionRequest) (synth.CompletionResponse, error) {
				// Turn 1: malformed JSON wrapped in fences.
				return synth.CompletionResponse{Content: "```json\n{\"schema\": \"drawctl/ir/v1\", broken\n```"}, nil
			},
			func(req synth.CompletionRequest) (synth.CompletionResponse, error) {
				// Turn 2: valid JSON inside markdown fences.
				return synth.CompletionResponse{Content: "```json\n" + validJSON + "\n```"}, nil
			},
		},
	}

	var stderr bytes.Buffer
	res, err := synth.Generate(context.Background(), synth.Options{
		Source:       repoDir,
		OutputPrefix: outPrefix,
		Types:        []string{ir.ViewContainers},
		Detail:       "compact",
		Completer:    fake,
		Stderr:       &stderr,
	})
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	if res.Attempts != 2 || res.Repairs != 1 || fake.Calls() != 2 {
		t.Fatalf("attempts=%d repairs=%d calls=%d, want 2/1/2", res.Attempts, res.Repairs, fake.Calls())
	}

	// Verify demoted test/mock entries were pruned from the prompt while Summary counts remain.
	if res.Facts.Summary.DemotedTestPackages == 0 || res.Facts.Summary.DemotedMockPackages == 0 {
		t.Fatalf("expected non-zero demoted test & mock summary counts in %+v", res.Facts.Summary)
	}
	if res.PrunedFacts.Summary != res.Facts.Summary {
		t.Fatalf("PrunedFacts.Summary = %+v, want %+v", res.PrunedFacts.Summary, res.Facts.Summary)
	}
	for _, f := range res.PrunedFacts.Files {
		if strings.Contains(f, "service_test.go") || strings.Contains(f, "mock_store.go") {
			t.Fatalf("demoted path %q leaked into PrunedFacts.Files", f)
		}
	}

	reqs := fake.Requests()
	initialPrompt := reqs[0].Messages[1].Content
	if strings.Contains(initialPrompt, "mock_store.go") || strings.Contains(initialPrompt, "service_test.go") {
		t.Fatalf("demoted test/mock paths leaked into LLM prompt:\n%s", initialPrompt)
	}

	// Verify turn 2 repair prompt carried the JSON decode diagnostic.
	repairMsgs := reqs[1].Messages
	if len(repairMsgs) != 4 {
		t.Fatalf("len(repairMsgs) = %d, want 4", len(repairMsgs))
	}
	if !strings.Contains(repairMsgs[3].Content, "JSON decode error") {
		t.Fatalf("expected JSON decode error in repair prompt, got:\n%s", repairMsgs[3].Content)
	}

	// Verify both .drawio and .drawio.svg were emitted.
	for _, suffix := range []string{".drawio", ".drawio.svg"} {
		p := outPrefix + suffix
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected output %s to exist: %v", p, err)
		}
	}
}

func TestGenerate_RepairsHallucinatedProvenanceAndLayoutFailure(t *testing.T) {
	t.Parallel()
	repoDir := createSampleGoRepo(t)
	outPrefix := filepath.Join(t.TempDir(), "diagram")

	// Turn 1: Hallucinated provenance path + missing sequence step (fails both provenance and layout/sequence).
	turn1Doc := ir.DiagramIR{
		Schema: ir.SchemaV1,
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Containers",
				Nodes: []ir.Node{
					{ID: "gw", Label: "Gateway", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"does/not/exist.go"}},
				},
			},
			{
				Type:  ir.ViewSequence,
				Title: "Sequence",
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "gw", Label: "Gateway", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/api/main.go"}},
				},
				Steps: nil,
			},
		},
	}
	turn1Raw, _ := json.Marshal(turn1Doc)

	// Turn 2: Provenance fixed, but sequence view still has 0 steps (layout solver failure).
	turn2Doc := ir.DiagramIR{
		Schema: ir.SchemaV1,
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Containers",
				Nodes: []ir.Node{
					{ID: "gw", Label: "Gateway", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/api/main.go"}},
				},
			},
			{
				Type:  ir.ViewSequence,
				Title: "Sequence",
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "gw", Label: "Gateway", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/api/main.go"}},
				},
				Steps: nil,
			},
		},
	}
	turn2Raw, _ := json.Marshal(turn2Doc)

	// Turn 3 (2nd repair turn): Both provenance and sequence layout fixed!
	turn3Doc := ir.DiagramIR{
		Schema: ir.SchemaV1,
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Containers",
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "gw", Label: "Gateway", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/api/main.go"}},
				},
				Edges: []ir.Edge{
					{ID: "e1", Source: "client", Target: "gw", Label: "HTTPS", Kind: ir.KindData},
				},
			},
			{
				Type:  ir.ViewSequence,
				Title: "Sequence",
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "gw", Label: "Gateway", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/api/main.go"}},
				},
				Steps: []ir.Step{
					{Order: 1, Phase: "Request", From: "client", To: "gw", Label: "POST /orders", Protocol: "http", Kind: ir.KindSync},
				},
			},
		},
	}
	turn3Raw, _ := json.Marshal(turn3Doc)

	fake := &scriptedCompleter{
		replies: []func(req synth.CompletionRequest) (synth.CompletionResponse, error){
			func(_ synth.CompletionRequest) (synth.CompletionResponse, error) {
				return synth.CompletionResponse{Content: string(turn1Raw)}, nil
			},
			func(_ synth.CompletionRequest) (synth.CompletionResponse, error) {
				return synth.CompletionResponse{Content: string(turn2Raw)}, nil
			},
			func(_ synth.CompletionRequest) (synth.CompletionResponse, error) {
				return synth.CompletionResponse{Content: string(turn3Raw)}, nil
			},
		},
	}

	res, err := synth.Generate(context.Background(), synth.Options{
		Source:       repoDir,
		OutputPrefix: outPrefix,
		Types:        []string{ir.ViewContainers, ir.ViewSequence},
		Completer:    fake,
	})
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	if res.Attempts != 3 || res.Repairs != 2 {
		t.Fatalf("attempts=%d repairs=%d, want 3/2", res.Attempts, res.Repairs)
	}

	reqs := fake.Requests()
	if !strings.Contains(reqs[1].Messages[3].Content, "does/not/exist.go") {
		t.Fatalf("turn 2 repair prompt missing hallucinated path diagnostic:\n%s", reqs[1].Messages[3].Content)
	}
	if !strings.Contains(reqs[2].Messages[5].Content, "sequence view must contain at least one step") {
		t.Fatalf("turn 3 repair prompt missing layout/sequence diagnostic:\n%s", reqs[2].Messages[5].Content)
	}

	dw, err := render.ReadDiagramFile(outPrefix + ".drawio")
	if err != nil {
		t.Fatalf("ReadDiagramFile: %v", err)
	}
	if len(dw.Diagrams) != 2 {
		t.Fatalf("len(dw.Diagrams) = %d, want 2", len(dw.Diagrams))
	}
}

func TestGenerate_ExhaustedRepairsRefusesToEmitOutput(t *testing.T) {
	t.Parallel()
	repoDir := createSampleGoRepo(t)
	outPrefix := filepath.Join(t.TempDir(), "should-not-exist")

	hallucinatedDoc := ir.DiagramIR{
		Schema: ir.SchemaV1,
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Containers",
				Nodes: []ir.Node{
					{ID: "ghost", Label: "Ghost", Role: "service", Plane: ir.PlaneData, Provenance: []string{"fake/hallucinated/path.go"}},
				},
			},
		},
	}
	badPayload, _ := json.Marshal(hallucinatedDoc)

	fake := &scriptedCompleter{
		replies: []func(req synth.CompletionRequest) (synth.CompletionResponse, error){
			func(_ synth.CompletionRequest) (synth.CompletionResponse, error) {
				return synth.CompletionResponse{Content: string(badPayload)}, nil
			},
			func(_ synth.CompletionRequest) (synth.CompletionResponse, error) {
				return synth.CompletionResponse{Content: string(badPayload)}, nil
			},
			func(_ synth.CompletionRequest) (synth.CompletionResponse, error) {
				return synth.CompletionResponse{Content: string(badPayload)}, nil
			},
		},
	}

	_, err := synth.Generate(context.Background(), synth.Options{
		Source:       repoDir,
		OutputPrefix: outPrefix,
		Types:        []string{ir.ViewContainers},
		Completer:    fake,
	})
	if !errors.Is(err, synth.ErrRepairExhausted) {
		t.Fatalf("err = %v, want ErrRepairExhausted", err)
	}
	var irErr *ir.ValidationError
	if errors.As(err, &irErr) {
		t.Fatalf("ErrRepairExhausted must not unwrap to *ir.ValidationError (which maps to exit code 2)")
	}
	if fake.Calls() != 3 {
		t.Fatalf("calls = %d, want 3 (1 initial + 2 repairs)", fake.Calls())
	}

	for _, suffix := range []string{".drawio", ".drawio.svg"} {
		if _, statErr := os.Stat(outPrefix + suffix); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("expected %s not to exist after exhausted repair, statErr=%v", outPrefix+suffix, statErr)
		}
	}
}

func TestGenerate_SyncsExistingDiagramPreservingManualEdits(t *testing.T) {
	t.Parallel()
	repoDir := createSampleGoRepo(t)
	outPrefix := filepath.Join(t.TempDir(), "arch")

	// Initial generation with 3 nodes.
	initialCompleter := &scriptedCompleter{
		replies: []func(req synth.CompletionRequest) (synth.CompletionResponse, error){
			func(_ synth.CompletionRequest) (synth.CompletionResponse, error) {
				return synth.CompletionResponse{Content: validContainersIRJSON(t, false)}, nil
			},
		},
	}
	if _, err := synth.Generate(context.Background(), synth.Options{
		Source:       repoDir,
		OutputPrefix: outPrefix,
		Types:        []string{ir.ViewContainers},
		Completer:    initialCompleter,
	}); err != nil {
		t.Fatalf("initial Generate: %v", err)
	}

	// Simulate manual layout + label edit in existing .drawio file.
	drawioPath := outPrefix + ".drawio"
	dw, err := render.ReadDiagramFile(drawioPath)
	if err != nil {
		t.Fatalf("ReadDiagramFile: %v", err)
	}
	edited := false
	for ci := range dw.Diagrams[0].Cells {
		cell := &dw.Diagrams[0].Cells[ci]
		if cell.DataAttrs["data-model-id"] == "api_gateway" {
			cell.Value = "Custom Edge Gateway"
			cell.Geometry.X = 770
			cell.Geometry.Y = 330
			edited = true
		}
	}
	if !edited {
		t.Fatalf("did not find api_gateway cell in initial .drawio")
	}
	editedBytes, err := render.WriteDrawioFromDecoded(dw)
	if err != nil {
		t.Fatalf("WriteDrawioFromDecoded: %v", err)
	}
	if err := os.WriteFile(drawioPath, editedBytes, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	// Re-run Generate via offline OpenAI-compatible HTTP client returning updated IR (adds order_worker).
	client := newOfflineHTTPClient(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respBody, _ := json.Marshal(map[string]any{
			"model": "local-model",
			"choices": []map[string]any{
				{"message": map[string]any{"role": "assistant", "content": validContainersIRJSON(t, true)}},
			},
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(respBody)
	}))

	res, err := synth.Generate(context.Background(), synth.Options{
		Source:       repoDir,
		OutputPrefix: outPrefix,
		Types:        []string{ir.ViewContainers},
		ProviderConfig: synth.ProviderConfig{
			Provider:   "openai-compatible",
			Model:      "local-model",
			BaseURL:    "http://localhost:11434/v1",
			HTTPClient: client,
			Getenv:     func(string) string { return "" },
		},
	})
	if err != nil {
		t.Fatalf("re-generate sync failed: %v", err)
	}
	if res.SyncResult == nil {
		t.Fatalf("expected SyncResult != nil when existing diagram present")
	}
	if len(res.SyncResult.Conflicts) != 1 || res.SyncResult.Conflicts[0].ElementID != "api_gateway" {
		t.Fatalf("expected conflict for manually renamed api_gateway, got %+v", res.SyncResult.Conflicts)
	}

	// Verify both .drawio and .drawio.svg preserve manual coords + manual label and include new order_worker.
	for _, suffix := range []string{".drawio", ".drawio.svg"} {
		syncedDW, err := render.ReadDiagramFile(outPrefix + suffix)
		if err != nil {
			t.Fatalf("ReadDiagramFile(%s): %v", suffix, err)
		}
		var foundGateway, foundWorker bool
		for _, cell := range syncedDW.Diagrams[0].Cells {
			switch cell.DataAttrs["data-model-id"] {
			case "api_gateway":
				foundGateway = true
				if cell.Value != "Custom Edge Gateway" {
					t.Fatalf("%s: api_gateway label = %q, want Custom Edge Gateway", suffix, cell.Value)
				}
				if cell.Geometry == nil || cell.Geometry.X != 770 || cell.Geometry.Y != 330 {
					t.Fatalf("%s: api_gateway geometry = %+v, want X=770 Y=330", suffix, cell.Geometry)
				}
			case "order_worker":
				foundWorker = true
			}
		}
		if !foundGateway || !foundWorker {
			t.Fatalf("%s: foundGateway=%v foundWorker=%v", suffix, foundGateway, foundWorker)
		}
	}
}

func TestGenerate_RejectsInvalidRemoteURL(t *testing.T) {
	t.Parallel()
	_, err := synth.Generate(context.Background(), synth.Options{
		Source: "https://bitbucket.org/acme/repo",
		Types:  []string{ir.ViewContainers},
		ProviderConfig: synth.ProviderConfig{
			Provider: "gemini",
			Getenv:   func(string) string { return "" },
		},
	})
	if !errors.Is(err, extract.ErrInvalidRemoteURL) {
		t.Fatalf("err = %v, want ErrInvalidRemoteURL", err)
	}
}

func TestGenerate_RepairsMissingRequestedViewType(t *testing.T) {
	t.Parallel()
	repoDir := createSampleGoRepo(t)
	outPrefix := filepath.Join(t.TempDir(), "multi")

	turn1OnlyContainers := validContainersIRJSON(t, false)
	turn2Both := `{
		"schema": "drawctl/ir/v1",
		"metadata": {"title": "Orders"},
		"views": [
			{
				"type": "containers",
				"title": "Containers",
				"nodes": [
					{"id": "client", "label": "Client", "role": "external", "plane": "external"},
					{"id": "api", "label": "API", "role": "gateway", "plane": "edge", "provenance": ["cmd/api/main.go"]}
				],
				"edges": [
					{"id": "e1", "source": "client", "target": "api", "label": "HTTPS", "kind": "data"}
				]
			},
			{
				"type": "context",
				"title": "Context",
				"nodes": [
					{"id": "client", "label": "Client", "role": "external", "plane": "external"},
					{"id": "api", "label": "API", "role": "gateway", "plane": "edge", "provenance": ["cmd/api/main.go"]}
				],
				"edges": [
					{"id": "e1", "source": "client", "target": "api", "label": "HTTPS", "kind": "data"}
				]
			}
		]
	}`

	fake := &scriptedCompleter{
		replies: []func(req synth.CompletionRequest) (synth.CompletionResponse, error){
			func(_ synth.CompletionRequest) (synth.CompletionResponse, error) {
				return synth.CompletionResponse{Content: turn1OnlyContainers}, nil
			},
			func(_ synth.CompletionRequest) (synth.CompletionResponse, error) {
				return synth.CompletionResponse{Content: turn2Both}, nil
			},
		},
	}

	res, err := synth.Generate(context.Background(), synth.Options{
		Source:       repoDir,
		OutputPrefix: outPrefix,
		Types:        []string{ir.ViewContainers, ir.ViewContext},
		Completer:    fake,
	})
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	if res.Attempts != 2 || res.Repairs != 1 {
		t.Fatalf("attempts=%d repairs=%d, want 2/1", res.Attempts, res.Repairs)
	}
	reqs := fake.Requests()
	if !strings.Contains(reqs[1].Messages[3].Content, "missing requested view type(s): context") {
		t.Fatalf("expected missing view type diagnostic, got:\n%s", reqs[1].Messages[3].Content)
	}
}

func TestSynthesizeIR_RequiresNonNilFacts(t *testing.T) {
	t.Parallel()
	_, _, _, err := synth.SynthesizeIR(context.Background(), nil, synth.Options{})
	if err == nil {
		t.Fatal("expected error for nil RepoFacts")
	}

	rf := facts.NewRepoFacts("acme/app", "abc123", "2026-12-28T00:00:00Z")
	rf.Files = []string{"main.go"}
	fake := &scriptedCompleter{
		replies: []func(req synth.CompletionRequest) (synth.CompletionResponse, error){
			func(_ synth.CompletionRequest) (synth.CompletionResponse, error) {
				return synth.CompletionResponse{
					Content: `{"schema":"drawctl/ir/v1","views":[{"type":"containers","nodes":[{"id":"app","label":"App","role":"service","plane":"data","provenance":["main.go"]}],"edges":[]}]}`,
				}, nil
			},
		},
	}
	doc, wb, attempts, err := synth.SynthesizeIR(context.Background(), rf, synth.Options{
		Types:     []string{ir.ViewContainers},
		Completer: fake,
	})
	if err != nil {
		t.Fatalf("SynthesizeIR: %v", err)
	}
	if attempts != 1 || doc.Metadata.Repo != "acme/app" || doc.Metadata.Commit != "abc123" || len(wb.Views) != 1 {
		t.Fatalf("unexpected result: attempts=%d metadata=%+v views=%d", attempts, doc.Metadata, len(wb.Views))
	}
}

func TestSynthesizeIR_CompactsLargeRepoFactsPrompt(t *testing.T) {
	t.Parallel()

	rf := facts.NewRepoFacts("github.com/acme/megarepo", "12345678", "2026-12-30T00:00:00Z")
	rf.Entrypoints = []facts.EntrypointFact{
		{Name: "server", Kind: "cmd", Path: "cmd/server/main.go", Language: "go"},
	}
	rf.Files = make([]string, 0, 7001)
	rf.Files = append(rf.Files, "cmd/server/main.go")
	for i := 0; i < 7000; i++ {
		rf.Files = append(rf.Files, fmt.Sprintf("internal/pkg%04d/handler_%04d.go", i%600, i))
	}
	rf.Packages = make([]facts.PackageFact, 0, 600)
	for i := 0; i < 600; i++ {
		exports := make([]string, 0, 15)
		for j := 0; j < 15; j++ {
			exports = append(exports, fmt.Sprintf("ExportedSymbol%d_%d", i, j))
		}
		rf.Packages = append(rf.Packages, facts.PackageFact{
			Name:       fmt.Sprintf("pkg%04d", i),
			ImportPath: fmt.Sprintf("github.com/acme/megarepo/internal/pkg%04d", i),
			Path:       fmt.Sprintf("internal/pkg%04d", i),
			Language:   "go",
			Exports:    exports,
		})
	}
	rawFull, err := json.Marshal(rf)
	if err != nil {
		t.Fatalf("marshal full facts: %v", err)
	}
	if len(rawFull) <= 500_000 {
		t.Fatalf("expected synthetic facts > 500KB, got %d bytes", len(rawFull))
	}

	fake := &scriptedCompleter{
		replies: []func(req synth.CompletionRequest) (synth.CompletionResponse, error){
			func(_ synth.CompletionRequest) (synth.CompletionResponse, error) {
				// Grounded against a path present in full RepoFacts (even if trimmed from top 120 files).
				return synth.CompletionResponse{
					Content: `{"schema":"drawctl/ir/v1","views":[{"type":"containers","nodes":[{"id":"srv","label":"Server","role":"service","plane":"data","provenance":["cmd/server/main.go"]},{"id":"worker","label":"Worker","role":"worker","plane":"data","provenance":["internal/pkg0042/handler_0042.go"]}],"edges":[{"id":"e1","source":"srv","target":"worker","label":"Dispatch","kind":"async"}]}]}`,
				}, nil
			},
		},
	}

	_, wb, attempts, err := synth.SynthesizeIR(context.Background(), rf, synth.Options{
		Types:     []string{ir.ViewContainers},
		Completer: fake,
	})
	if err != nil {
		t.Fatalf("SynthesizeIR failed: %v", err)
	}
	if attempts != 1 || len(wb.Views) != 1 {
		t.Fatalf("unexpected attempts=%d views=%d", attempts, len(wb.Views))
	}

	reqs := fake.Requests()
	promptLen := len(reqs[0].Messages[1].Content)
	if promptLen >= 120_000 {
		t.Fatalf("expected compacted user prompt < 120KB, got %d bytes", promptLen)
	}
}
