package cli_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/amanmagar/drawctl/internal/cli"
	"github.com/amanmagar/drawctl/pkg/config"
	"github.com/amanmagar/drawctl/pkg/facts"
	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/render"
)

func repoRootFromCLI(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	return root
}

func TestPluginManifest_ValidAntigravitySchemaOnly(t *testing.T) {
	t.Parallel()

	manifestPath := filepath.Join(repoRootFromCLI(t), "plugin.json")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read plugin.json: %v", err)
	}

	var rawMap map[string]any
	if err := json.Unmarshal(raw, &rawMap); err != nil {
		t.Fatalf("unmarshal plugin.json: %v", err)
	}

	allowedKeys := map[string]bool{
		"name":             true,
		"displayName":      true,
		"description":      true,
		"author":           true,
		"homepage":         true,
		"repository":       true,
		"suggestedPrompts": true,
	}

	for k := range rawMap {
		if !allowedKeys[k] {
			t.Fatalf("plugin.json contains disallowed/extra key %q", k)
		}
	}
	for k := range allowedKeys {
		if _, ok := rawMap[k]; !ok {
			t.Fatalf("plugin.json missing required key %q", k)
		}
	}

	type pluginManifest struct {
		Name             string   `json:"name"`
		DisplayName      string   `json:"displayName"`
		Description      string   `json:"description"`
		Author           string   `json:"author"`
		Homepage         string   `json:"homepage"`
		Repository       string   `json:"repository"`
		SuggestedPrompts []string `json:"suggestedPrompts"`
	}
	var manifest pluginManifest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&manifest); err != nil {
		t.Fatalf("strict decode plugin.json: %v", err)
	}

	if strings.TrimSpace(manifest.Name) != "drawctl" {
		t.Fatalf("plugin.json name = %q, want %q", manifest.Name, "drawctl")
	}
	if strings.TrimSpace(manifest.DisplayName) == "" ||
		strings.TrimSpace(manifest.Description) == "" ||
		strings.TrimSpace(manifest.Author) == "" ||
		strings.TrimSpace(manifest.Homepage) == "" ||
		strings.TrimSpace(manifest.Repository) == "" {
		t.Fatalf("plugin.json has empty metadata field: %+v", manifest)
	}
	if len(manifest.SuggestedPrompts) == 0 {
		t.Fatal("plugin.json suggestedPrompts must not be empty")
	}
	for i, p := range manifest.SuggestedPrompts {
		if strings.TrimSpace(p) == "" {
			t.Fatalf("plugin.json suggestedPrompts[%d] is empty", i)
		}
	}
}

func TestStarterConfigAndSkillDocs_Valid(t *testing.T) {
	t.Parallel()

	root := repoRootFromCLI(t)
	cfgPath := filepath.Join(root, "drawctl.yaml")

	cfg, err := config.Load(config.LoadOptions{
		ConfigPath: cfgPath,
		WorkDir:    root,
		Getenv:     func(string) string { return "" },
	})
	if err != nil {
		t.Fatalf("config.Load(drawctl.yaml) failed: %v", err)
	}
	if cfg.Output != "docs/architecture" {
		t.Fatalf("cfg.Output = %q, want docs/architecture", cfg.Output)
	}
	wantTypes := []string{"context", "containers", "sequence", "deployment"}
	if !slices.Equal(cfg.Types, wantTypes) {
		t.Fatalf("cfg.Types = %v, want %v", cfg.Types, wantTypes)
	}
	if cfg.Extract.TerraformDetail != "compact" {
		t.Fatalf("cfg.Extract.TerraformDetail = %q, want compact", cfg.Extract.TerraformDetail)
	}
	if !cfg.Check.Strict {
		t.Fatal("cfg.Check.Strict = false, want true")
	}

	rawYAML, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read drawctl.yaml: %v", err)
	}
	if strings.Contains(strings.ToLower(string(rawYAML)), "api_key:") {
		t.Fatal("starter drawctl.yaml must not contain api_key")
	}

	skillPath := filepath.Join(root, "skills", "drawctl", "SKILL.md")
	skillBytes, err := os.ReadFile(skillPath)
	if err != nil {
		t.Fatalf("read skills/drawctl/SKILL.md: %v", err)
	}
	skill := string(skillBytes)
	for _, required := range []string{
		"name: drawctl",
		"drawctl extract",
		"drawctl/ir/v1",
		"drawctl render",
		"drawctl sync",
		"drawctl check",
	} {
		if !strings.Contains(skill, required) {
			t.Fatalf("SKILL.md missing expected section/command %q", required)
		}
	}
}

func TestCLIEndToEnd_MultiStackPipelineAndSecretRedline(t *testing.T) {
	tmpRoot := t.TempDir()
	repoDir := filepath.Join(tmpRoot, "polyglot-repo")
	workOut := filepath.Join(tmpRoot, "artifacts")
	if err := os.MkdirAll(workOut, 0o755); err != nil {
		t.Fatalf("mkdir workOut: %v", err)
	}

	createPolyglotFixtureRepo(t, repoDir)
	commitSHA := initAndCommitGitRepo(t, repoDir)

	// 1. Extract RepoFacts via CLI (`drawctl extract`).
	factsPath := filepath.Join(workOut, "facts.json")
	var stdout, stderr bytes.Buffer
	code := cli.Main([]string{"extract", repoDir, "-o", factsPath}, &stdout, &stderr)
	if code != cli.ExitOK {
		t.Fatalf("extract failed (exit %d): %s", code, stderr.String())
	}

	factsBytes, err := os.ReadFile(factsPath)
	if err != nil {
		t.Fatalf("read facts.json: %v", err)
	}
	var rf facts.RepoFacts
	if err := json.Unmarshal(factsBytes, &rf); err != nil {
		t.Fatalf("decode facts.json: %v", err)
	}
	if rf.Commit != commitSHA {
		t.Fatalf("RepoFacts.Commit = %q, want %q", rf.Commit, commitSHA)
	}
	for _, lang := range []string{"go", "typescript"} {
		if !slices.Contains(rf.Languages, lang) {
			t.Fatalf("expected language %q in RepoFacts.Languages (%v)", lang, rf.Languages)
		}
	}
	if rf.Summary.DemotedTestPackages == 0 || rf.Summary.DemotedMockPackages == 0 {
		t.Fatalf("expected demoted test and mock counts > 0, got %+v", rf.Summary)
	}
	if rf.Terraform == nil || len(rf.Terraform.Resources) == 0 {
		t.Fatalf("expected extracted Terraform resources, got %+v", rf.Terraform)
	}
	if !slices.ContainsFunc(rf.Secrets, func(s facts.SecretRef) bool {
		return s.Name == "app-db-secret" && s.Kind == "k8s_secret" && s.Sensitive && slices.Contains(s.Keys, "db_password")
	}) {
		t.Fatalf("expected k8s secret metadata in RepoFacts.Secrets, got %+v", rf.Secrets)
	}
	if !slices.ContainsFunc(rf.Secrets, func(s facts.SecretRef) bool {
		return s.Name == "db_master_password" && s.Kind == "tf_sensitive_var" && s.Sensitive
	}) {
		t.Fatalf("expected tf sensitive variable metadata in RepoFacts.Secrets, got %+v", rf.Secrets)
	}

	// 2. Render 4-tab architecture workbook (`context,containers,sequence,deployment`).
	irDoc := buildPolyglotFixtureIR(rf.Repo, rf.Commit, false)
	irPath := filepath.Join(workOut, "arch.ir.json")
	irRaw, err := json.MarshalIndent(irDoc, "", "  ")
	if err != nil {
		t.Fatalf("marshal IR: %v", err)
	}
	if err := os.WriteFile(irPath, irRaw, 0o644); err != nil {
		t.Fatalf("write IR: %v", err)
	}

	diagPrefix := filepath.Join(workOut, "architecture")
	stdout.Reset()
	stderr.Reset()
	code = cli.Main([]string{
		"render", irPath,
		"-o", diagPrefix,
		"--types", "context,containers,sequence,deployment",
	}, &stdout, &stderr)
	if code != cli.ExitOK {
		t.Fatalf("render failed (exit %d): %s", code, stderr.String())
	}

	drawioPath := diagPrefix + ".drawio"
	svgPath := diagPrefix + ".drawio.svg"
	for _, p := range []string{drawioPath, svgPath} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected rendered artifact %s: %v", p, err)
		}
	}

	// 3. Round-trip both .drawio and .drawio.svg via render.ReadDiagramFile.
	for _, p := range []string{drawioPath, svgPath} {
		dw, err := render.ReadDiagramFile(p)
		if err != nil {
			t.Fatalf("ReadDiagramFile(%s): %v", p, err)
		}
		if len(dw.Diagrams) != 4 {
			t.Fatalf("%s decoded %d diagrams, want 4", p, len(dw.Diagrams))
		}
		for _, diag := range dw.Diagrams {
			for _, cell := range diag.Cells {
				if provRaw := cell.DataAttrs["data-provenance"]; provRaw != "" {
					var paths []string
					if err := json.Unmarshal([]byte(provRaw), &paths); err != nil {
						t.Fatalf("%s cell %q invalid data-provenance %q: %v", p, cell.ID, provRaw, err)
					}
					for _, prov := range paths {
						if _, err := facts.NormalizeRelPath(facts.StripLineSuffix(prov)); err != nil {
							t.Fatalf("%s cell %q leaked non-repo-relative provenance %q: %v", p, cell.ID, prov, err)
						}
					}
				}
			}
		}
	}

	// 4. Secret-Leakage Redline check across RepoFacts, DiagramIR, .drawio, and .drawio.svg.
	assertNoCanaryLeaks(t, repoDir, map[string]string{
		"RepoFacts":   string(factsBytes),
		"DiagramIR":   string(irRaw),
		".drawio":     mustReadString(t, drawioPath),
		".drawio.svg": mustReadString(t, svgPath),
	})

	// 5. `drawctl check` clean (exit 0) on both .drawio and .drawio.svg.
	for _, p := range []string{drawioPath, svgPath} {
		stdout.Reset()
		stderr.Reset()
		code = cli.Main([]string{"check", p, "--repo", repoDir, "--strict"}, &stdout, &stderr)
		if code != cli.ExitOK {
			t.Fatalf("clean check --strict on %s failed (exit %d): stdout=%s stderr=%s", p, code, stdout.String(), stderr.String())
		}
	}

	// 6. `drawctl sync` preserves manual geometry/styles & reports label conflicts.
	editedDW, err := render.ReadDiagramFile(drawioPath)
	if err != nil {
		t.Fatal(err)
	}
	var origGatewayX float64
	var editedFlag bool
	for di := range editedDW.Diagrams {
		if editedDW.Diagrams[di].ID != "containers_2" {
			continue
		}
		for ci := range editedDW.Diagrams[di].Cells {
			c := &editedDW.Diagrams[di].Cells[ci]
			if c.DataAttrs["data-model-id"] == "api_gateway" {
				origGatewayX = c.Geometry.X
				c.Geometry.X += 20
				c.Value = "Manual Gateway Title"
				c.Style += "strokeWidth=3;"
				editedFlag = true
			}
		}
	}
	if !editedFlag {
		t.Fatal("expected api_gateway cell in containers_2 diagram")
	}
	editedBytes, err := render.WriteDrawioFromDecoded(editedDW)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(drawioPath, editedBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	updatedIR := buildPolyglotFixtureIR(rf.Repo, rf.Commit, true)
	updatedIRPath := filepath.Join(workOut, "updated.ir.json")
	updatedRaw, err := json.MarshalIndent(updatedIR, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(updatedIRPath, updatedRaw, 0o644); err != nil {
		t.Fatal(err)
	}

	syncedPrefix := filepath.Join(workOut, "synced")
	stdout.Reset()
	stderr.Reset()
	code = cli.Main([]string{"sync", drawioPath, updatedIRPath, "-o", syncedPrefix}, &stdout, &stderr)
	if code != cli.ExitOK {
		t.Fatalf("sync failed (exit %d): %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), `conflict:`) || !strings.Contains(stderr.String(), `Manual Gateway Title`) {
		t.Fatalf("expected manual label conflict diagnostic on stderr, got: %s", stderr.String())
	}

	syncedDW, err := render.ReadDiagramFile(syncedPrefix + ".drawio.svg")
	if err != nil {
		t.Fatalf("ReadDiagramFile(synced.drawio.svg): %v", err)
	}
	var foundManualPreserved, foundNewStaged bool
	for _, diag := range syncedDW.Diagrams {
		for _, c := range diag.Cells {
			if c.DataAttrs["data-model-id"] == "api_gateway" {
				if c.Value != "Manual Gateway Title" {
					t.Fatalf("manual label clobbered: got %q", c.Value)
				}
				if c.Geometry == nil || c.Geometry.X != origGatewayX+20 {
					t.Fatalf("manual geometry X not preserved: got %+v, want %v", c.Geometry, origGatewayX+20)
				}
				if !strings.Contains(c.Style, "strokeWidth=3;") {
					t.Fatalf("manual custom style not preserved: %q", c.Style)
				}
				if !strings.Contains(c.DataAttrs["data-source-label"], "Edge API Gateway") {
					t.Fatalf("expected data-source-label updated to new IR label, got %q", c.DataAttrs["data-source-label"])
				}
				foundManualPreserved = true
			}
			if c.DataAttrs["data-model-id"] == "audit_worker" {
				foundNewStaged = true
			}
		}
	}
	if !foundManualPreserved || !foundNewStaged {
		t.Fatalf("sync check failed: foundManualPreserved=%t foundNewStaged=%t", foundManualPreserved, foundNewStaged)
	}

	// 7. `drawctl check` exit codes: 1 on drift/broken provenance, 2 on malformed diagram.
	// 7a. Add an uncovered entrypoint -> non-strict passes (0), --strict fails (1).
	extraMain := filepath.Join(repoDir, "cmd", "cronjob", "main.go")
	if err := os.MkdirAll(filepath.Dir(extraMain), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(extraMain, []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	stdout.Reset()
	stderr.Reset()
	code = cli.Main([]string{"check", drawioPath, "--repo", repoDir}, &stdout, &stderr)
	if code != cli.ExitOK {
		t.Fatalf("non-strict check with uncovered entrypoint returned %d, want 0 (stderr=%s)", code, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = cli.Main([]string{"check", drawioPath, "--repo", repoDir, "--strict"}, &stdout, &stderr)
	if code != cli.ExitRuntime {
		t.Fatalf("strict check with uncovered entrypoint returned %d, want 1", code)
	}

	// 7b. Delete a referenced file -> broken provenance returns exit code 1 even without --strict.
	if err := os.Remove(filepath.Join(repoDir, "proto", "orders.proto")); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	code = cli.Main([]string{"check", svgPath, "--repo", repoDir}, &stdout, &stderr)
	if code != cli.ExitRuntime {
		t.Fatalf("check with broken provenance returned %d, want 1", code)
	}

	// 7c. Malformed diagram returns exit code 2.
	malformedPath := filepath.Join(workOut, "broken.drawio")
	if err := os.WriteFile(malformedPath, []byte("<not-valid-drawio"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	code = cli.Main([]string{"check", malformedPath, "--repo", repoDir}, &stdout, &stderr)
	if code != cli.ExitUsage {
		t.Fatalf("check on malformed diagram returned %d, want 2", code)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestCLIGenerate_OfflineHTTPTestTwoTurnRepairAndExhaustion(t *testing.T) {
	tmpRoot := t.TempDir()
	repoDir := filepath.Join(tmpRoot, "repo")
	createPolyglotFixtureRepo(t, repoDir)
	commitSHA := initAndCommitGitRepo(t, repoDir)

	var callCount atomic.Int32
	var sawRepairDiag atomic.Bool

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		turn := callCount.Add(1)

		var payload map[string]any
		if turn == 1 {
			// Turn 1: hallucinated provenance path to trigger structured repair feedback.
			badIR := buildPolyglotFixtureIR("polyglot-repo", commitSHA, false)
			badIR.Views[0].Nodes[1].Provenance = []string{"nonexistent/hallucinated.go"}
			raw, _ := json.Marshal(badIR)
			payload = map[string]any{
				"model": "mock-model",
				"choices": []map[string]any{
					{"message": map[string]any{"role": "assistant", "content": string(raw)}},
				},
			}
		} else {
			if strings.Contains(string(body), "nonexistent/hallucinated.go") {
				sawRepairDiag.Store(true)
			}
			goodIR := buildPolyglotFixtureIR("polyglot-repo", commitSHA, false)
			raw, _ := json.Marshal(goodIR)
			payload = map[string]any{
				"model": "mock-model",
				"choices": []map[string]any{
					{"message": map[string]any{"role": "assistant", "content": string(raw)}},
				},
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(payload)
	})

	origTransport := http.DefaultTransport
	defer func() { http.DefaultTransport = origTransport }()
	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Result(), nil
	})

	t.Setenv("OPENAI_API_KEY", "test-key-offline")
	outPrefix := filepath.Join(tmpRoot, "gen", "arch")

	var stdout, stderr bytes.Buffer
	code := cli.Main([]string{
		"generate", repoDir,
		"-o", outPrefix,
		"--types", "context,containers,sequence,deployment",
		"--provider", "openai-compatible",
		"--model", "mock-model",
		"--base-url", "http://offline-llm.local/v1",
	}, &stdout, &stderr)
	if code != cli.ExitOK {
		t.Fatalf("generate with 2-turn repair failed (exit %d): stderr=%s", code, stderr.String())
	}
	if callCount.Load() != 2 {
		t.Fatalf("expected 2 LLM calls (1 fail + 1 repair), got %d", callCount.Load())
	}
	if !sawRepairDiag.Load() {
		t.Fatal("expected repair turn to include exact hallucinated provenance diagnostic")
	}
	for _, p := range []string{outPrefix + ".drawio", outPrefix + ".drawio.svg"} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected generated file %s: %v", p, err)
		}
	}

	// Exhausted repair attempts return exit code 1.
	badHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "mock-model",
			"choices": []map[string]any{
				{"message": map[string]any{"role": "assistant", "content": "not valid json"}},
			},
		})
	})
	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		badHandler.ServeHTTP(rec, req)
		return rec.Result(), nil
	})

	stdout.Reset()
	stderr.Reset()
	code = cli.Main([]string{
		"generate", repoDir,
		"-o", filepath.Join(tmpRoot, "gen", "fail"),
		"--types", "containers",
		"--provider", "openai-compatible",
		"--model", "mock-model",
		"--base-url", "http://offline-llm.local/v1",
	}, &stdout, &stderr)
	if code != cli.ExitRuntime {
		t.Fatalf("exhausted repair returned exit %d, want 1", code)
	}
}

func createPolyglotFixtureRepo(t *testing.T, root string) {
	t.Helper()
	files := map[string]string{
		"go.mod": "module github.com/acme/polyglot\n\ngo 1.23\n",
		"cmd/gateway/main.go": `package main

import (
	"net/http"
	"os"
	"github.com/acme/polyglot/internal/router"
)

func main() {
	_ = os.Getenv("GATEWAY_SIGNING_KEY")
	h := router.NewHandler()
	_ = http.ListenAndServe(":8080", h)
}
`,
		"internal/router/handler.go": `package router

import "net/http"

type Handler struct{}

func NewHandler() http.Handler { return http.NewServeMux() }
`,
		"internal/router/handler_test.go": `package router_test

import "testing"

func TestHandler(t *testing.T) {}
`,
		"internal/mock/mock_client.go": `package mock

type MockClient struct{}
`,
		"web/package.json": `{
  "name": "@acme/console-ui",
  "version": "1.0.0",
  "main": "src/index.ts"
}
`,
		"web/src/index.ts": `import { createClient } from "./client";
export function startServer() {
  return createClient(process.env.WEB_BACKEND_URL || "http://localhost:8080");
}
`,
		"web/src/client.ts": `export function createClient(url: string) {
  return { url };
}
`,
		"proto/orders.proto": `syntax = "proto3";
package orders.v1;

service OrderService {
  rpc CreateOrder (CreateOrderRequest) returns (CreateOrderResponse);
}
message CreateOrderRequest { string id = 1; }
message CreateOrderResponse { string status = 1; }
`,
		"Dockerfile": `FROM golang:1.23-alpine AS builder
WORKDIR /src
COPY . .
RUN go build -o /gateway ./cmd/gateway
FROM alpine:3.20
EXPOSE 8080
ENTRYPOINT ["/gateway"]
`,
		"docker-compose.yml": `services:
  gateway:
    build: .
    ports:
      - "8080:8080"
    depends_on:
      - postgres
    secrets:
      - compose_db_secret
  postgres:
    image: postgres:16-alpine
secrets:
  compose_db_secret:
    file: ./secrets/db_pass.txt
`,
		"k8s/app.yaml": `apiVersion: apps/v1
kind: Deployment
metadata:
  name: gateway
  namespace: prod
spec:
  template:
    spec:
      containers:
        - name: gateway
          image: acme/gateway:v1
          env:
            - name: DB_PASSWORD
              valueFrom:
                secretKeyRef:
                  name: app-db-secret
                  key: db_password
---
apiVersion: v1
kind: Secret
metadata:
  name: app-db-secret
  namespace: prod
type: Opaque
data:
  db_password: Q0FOQVJZX0s4U19EQVRBX1NFQ1JFVA==
stringData:
  api_token: CANARY_K8S_STRINGDATA_SECRET
`,
		"infra/main.tf": `terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 5.0"
    }
  }
}

variable "db_master_password" {
  type      = string
  sensitive = true
  default   = "CANARY_TF_SENSITIVE_VAR_DEFAULT"
}

resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
}

resource "aws_subnet" "private_app" {
  vpc_id     = aws_vpc.main.id
  cidr_block = "10.0.1.0/24"
}

resource "aws_security_group" "gateway_sg" {
  name   = "gateway-sg"
  vpc_id = aws_vpc.main.id
}

resource "aws_security_group_rule" "allow_https" {
  type              = "ingress"
  from_port         = 443
  to_port           = 443
  protocol          = "tcp"
  security_group_id = aws_security_group.gateway_sg.id
}

resource "aws_db_instance" "orders_db" {
  identifier = "orders-db"
  engine     = "postgres"
}
`,
		// Blocked secret files with unique canary values:
		".env":            "STRIPE_SECRET=CANARY_DOTENV_001\n",
		".env.production": "JWT_SECRET=CANARY_DOTENV_PROD_002\n",
		"infra/prod.tfvars": `db_master_password = "CANARY_TFVARS_003"
`,
		"infra/terraform.tfstate": `{"secret": "CANARY_TFSTATE_004"}`,
		"certs/server.pem":        "CANARY_PEM_005",
		"certs/server.key":        "CANARY_KEY_006",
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
}

func initAndCommitGitRepo(t *testing.T, dir string) string {
	t.Helper()
	run := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
		return strings.TrimSpace(string(out))
	}
	run("init")
	run("config", "user.email", "test@drawctl.local")
	run("config", "user.name", "drawctl-test")
	run("config", "commit.gpgsign", "false")
	run("add", ".")
	run("-c", "commit.gpgsign=false", "commit", "-m", "initial polyglot fixture")
	return run("rev-parse", "HEAD")
}

func buildPolyglotFixtureIR(repo, commit string, updated bool) *ir.DiagramIR {
	gwLabel := "API Gateway"
	if updated {
		gwLabel = "Edge API Gateway"
	}

	containerNodes := []ir.Node{
		{ID: "client", Label: "External Client", Role: "external", Plane: ir.PlaneExternal},
		{ID: "api_gateway", Label: gwLabel, Sublabel: "Go HTTP :8080", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/gateway/main.go", "internal/router/handler.go", "Dockerfile"}},
		{ID: "console_ui", Label: "Console UI", Sublabel: "TypeScript Web", Role: "service", Plane: ir.PlaneEdge, Provenance: []string{"web/package.json", "web/src/index.ts"}},
		{ID: "order_grpc", Label: "OrderService", Sublabel: "Protobuf gRPC", Role: "service", Plane: ir.PlaneControl, Provenance: []string{"proto/orders.proto"}},
		{ID: "app_secret", Label: "app-db-secret", Sublabel: "K8s Secret", Role: "secret_store", Plane: ir.PlaneControl, Provenance: []string{"k8s/app.yaml"}},
		{ID: "postgres_db", Label: "Postgres", Sublabel: "RDS / Compose", Role: "database", Plane: ir.PlaneState, Provenance: []string{"docker-compose.yml", "infra/main.tf"}},
	}
	containerEdges := []ir.Edge{
		{ID: "edge_client_gw", Source: "client", Target: "api_gateway", Label: "HTTPS", Protocol: "https", Kind: ir.KindData},
		{ID: "edge_ui_gw", Source: "console_ui", Target: "api_gateway", Label: "API", Protocol: "https", Kind: ir.KindData},
		{ID: "edge_gw_order", Source: "api_gateway", Target: "order_grpc", Label: "CreateOrder", Protocol: "grpc", Kind: ir.KindControl},
		{ID: "edge_gw_secret", Source: "api_gateway", Target: "app_secret", Label: "secret_ref", Kind: ir.KindConfig},
		{ID: "edge_order_db", Source: "order_grpc", Target: "postgres_db", Label: "SQL", Protocol: "postgres", Kind: ir.KindData},
	}
	if updated {
		containerNodes = append(containerNodes, ir.Node{
			ID:         "audit_worker",
			Label:      "Audit Worker",
			Sublabel:   "Async Check",
			Role:       "worker",
			Plane:      ir.PlaneData,
			Provenance: []string{"web/src/client.ts"},
		})
		containerEdges = append(containerEdges, ir.Edge{
			ID:     "edge_order_audit",
			Source: "order_grpc",
			Target: "audit_worker",
			Label:  "Emit audit",
			Kind:   ir.KindAsync,
		})
	}

	return &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "Polyglot Architecture",
			Repo:   repo,
			Commit: commit,
		},
		Views: []ir.View{
			{
				Type:  ir.ViewContext,
				Title: "System Context",
				Nodes: []ir.Node{
					{ID: "user", Label: "Developer", Role: "external", Plane: ir.PlaneExternal},
					{ID: "polyglot_sys", Label: "Polyglot Gateway", Sublabel: "Go + TS + gRPC", Role: "service", Plane: ir.PlaneControl, Provenance: []string{"cmd/gateway/main.go", "web/src/index.ts", "proto/orders.proto"}},
					{ID: "cloud_db", Label: "Orders RDS", Role: "database", Plane: ir.PlaneState, Provenance: []string{"infra/main.tf"}},
				},
				Edges: []ir.Edge{
					{ID: "ctx_in", Source: "user", Target: "polyglot_sys", Label: "HTTPS", Protocol: "https", Kind: ir.KindData},
					{ID: "ctx_out", Source: "polyglot_sys", Target: "cloud_db", Label: "SQL", Protocol: "postgres", Kind: ir.KindData},
				},
			},
			{
				Type:  ir.ViewContainers,
				Title: "Containers",
				Nodes: containerNodes,
				Edges: containerEdges,
			},
			{
				Type:  ir.ViewSequence,
				Title: "Order Flow",
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "gateway", Label: "Gateway", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/gateway/main.go"}},
					{ID: "orders", Label: "OrderService", Role: "service", Plane: ir.PlaneControl, Provenance: []string{"proto/orders.proto"}},
					{ID: "db", Label: "Postgres", Role: "database", Plane: ir.PlaneState, Provenance: []string{"docker-compose.yml"}},
				},
				Steps: []ir.Step{
					{Order: 1, Phase: "Request", From: "client", To: "gateway", Label: "POST /orders", Protocol: "https", Kind: ir.KindSync},
					{Order: 2, Phase: "Request", From: "gateway", To: "orders", Label: "CreateOrder", Protocol: "grpc", Kind: ir.KindSync},
					{Order: 3, Phase: "Request", From: "orders", To: "db", Label: "INSERT order", Protocol: "sql", Kind: ir.KindData},
					{Order: 4, Phase: "Request", From: "gateway", To: "client", Label: "201 Created", Protocol: "https", Kind: ir.KindReturn},
				},
			},
			{
				Type:  ir.ViewDeployment,
				Title: "Deployment",
				Nodes: []ir.Node{
					{ID: "aws_vpc", Label: "AWS VPC", Role: "vpc", Plane: ir.PlaneControl, NetworkZone: "vpc", Provenance: []string{"infra/main.tf"}},
					{ID: "private_subnet", Label: "Private Subnet", Role: "subnet", Plane: ir.PlaneData, Parent: "aws_vpc", NetworkZone: "private", Provenance: []string{"infra/main.tf"}},
					{ID: "gateway_pod", Label: "Gateway Deployment", Sublabel: "k8s:prod", Role: "service", Plane: ir.PlaneEdge, Parent: "private_subnet", Provenance: []string{"k8s/app.yaml", "Dockerfile"}},
					{ID: "orders_rds", Label: "Orders DB", Sublabel: "PostgreSQL", Role: "database", Plane: ir.PlaneState, Parent: "private_subnet", Provenance: []string{"infra/main.tf", "docker-compose.yml"}},
				},
				Edges: []ir.Edge{
					{ID: "dep_gw_db", Source: "gateway_pod", Target: "orders_rds", Label: "5432/TCP", Protocol: "postgres", Kind: ir.KindData},
				},
			},
		},
	}
}

func assertNoCanaryLeaks(t *testing.T, repoDir string, artifacts map[string]string) {
	t.Helper()
	canaries := []string{
		"CANARY_DOTENV_001",
		"CANARY_DOTENV_PROD_002",
		"CANARY_TFVARS_003",
		"CANARY_TFSTATE_004",
		"CANARY_PEM_005",
		"CANARY_KEY_006",
		"CANARY_K8S_STRINGDATA_SECRET",
		"Q0FOQVJZX0s4U19EQVRBX1NFQ1JFVA==",
		"CANARY_TF_SENSITIVE_VAR_DEFAULT",
		repoDir,
		"/var/folders/",
		"/tmp/",
	}
	for name, body := range artifacts {
		for _, canary := range canaries {
			if strings.Contains(body, canary) {
				t.Fatalf("SECRET/PATH REDLINE FAILURE: %s leaked %q", name, canary)
			}
		}
	}
}

func mustReadString(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected file %s to exist", path)
		}
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}
