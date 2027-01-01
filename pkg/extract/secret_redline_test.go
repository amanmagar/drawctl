package extract_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/amanmagar/drawctl/pkg/extract"
	"github.com/amanmagar/drawctl/pkg/facts"
	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/layout"
	"github.com/amanmagar/drawctl/pkg/render"
)

func TestSecretRedline_ZeroLeakageAcrossExtractIRLayoutAndRender(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	fixtureDir := filepath.Join("testdata", "redline")
	absFixture, err := filepath.Abs(fixtureDir)
	if err != nil {
		t.Fatalf("filepath.Abs: %v", err)
	}

	rf, err := extract.Extract(ctx, fixtureDir, extract.ExtractOptions{
		Exclude: []string{},
		Now:     "2026-12-28T14:00:00Z",
	})
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}

	// 1. Verify secret metadata, keys, and consumer edges ARE retained in RepoFacts.
	if !slices.ContainsFunc(rf.Secrets, func(sec facts.SecretRef) bool {
		return sec.Name == "app-db-secret" &&
			sec.Kind == "k8s_secret" &&
			sec.Sensitive &&
			slices.Contains(sec.Keys, "db_password") &&
			slices.Contains(sec.Keys, "api_token") &&
			slices.Contains(sec.Keys, "webhook_signing_key") &&
			slices.Contains(sec.Consumers, "checkout-api")
	}) {
		t.Fatalf("expected k8s secret app-db-secret with keys and checkout-api consumer, got %+v", rf.Secrets)
	}

	if !slices.ContainsFunc(rf.Secrets, func(sec facts.SecretRef) bool {
		return sec.Name == "compose_db_secret" &&
			sec.Kind == "compose_secret" &&
			sec.Sensitive &&
			slices.Contains(sec.Consumers, "checkout-api") &&
			slices.Contains(sec.Consumers, "postgres")
	}) {
		t.Fatalf("expected compose_db_secret with consumers, got %+v", rf.Secrets)
	}

	if !slices.ContainsFunc(rf.Secrets, func(sec facts.SecretRef) bool {
		return sec.Name == "compose_jwt_key" &&
			sec.Kind == "compose_secret" &&
			sec.Sensitive &&
			slices.Contains(sec.Consumers, "checkout-api")
	}) {
		t.Fatalf("expected compose_jwt_key with consumer checkout-api, got %+v", rf.Secrets)
	}

	if !slices.ContainsFunc(rf.Secrets, func(sec facts.SecretRef) bool {
		return sec.Name == "ext-stripe-secret" &&
			sec.Kind == "external_secret" &&
			sec.Provider == "aws-secrets-store" &&
			slices.Contains(sec.Keys, "stripe_api_key")
	}) {
		t.Fatalf("expected external secret ext-stripe-secret, got %+v", rf.Secrets)
	}

	if !slices.ContainsFunc(rf.Bindings, func(b facts.BindingFact) bool {
		return b.Kind == "secret_ref" && b.Source == "checkout-api" && b.Target == "app-db-secret"
	}) {
		t.Fatalf("expected secret_ref binding checkout-api -> app-db-secret, got %+v", rf.Bindings)
	}

	// 2. Construct DiagramIR from extracted RepoFacts, validate, solve layout, and render .drawio + .drawio.svg.
	doc := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:       "Redline Secret Flow Architecture",
			Repo:        rf.Repo,
			Commit:      rf.Commit,
			GeneratedAt: rf.GeneratedAt,
		},
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Containers & Secret Metadata",
				Nodes: []ir.Node{
					{
						ID:         "checkout_api",
						Label:      "Checkout API",
						Sublabel:   "k8s_deployment",
						Role:       "service",
						Plane:      ir.PlaneData,
						Provenance: []string{"k8s/secrets.yaml", "Dockerfile"},
					},
					{
						ID:         "postgres_db",
						Label:      "Postgres",
						Sublabel:   "compose_service",
						Role:       "database",
						Plane:      ir.PlaneState,
						Provenance: []string{"docker-compose.yml"},
					},
					{
						ID:         "app_db_secret",
						Label:      "app-db-secret",
						Sublabel:   "keys: api_token, db_password, webhook_signing_key",
						Role:       "secret_store",
						Plane:      ir.PlaneControl,
						Provenance: []string{"k8s/secrets.yaml"},
					},
					{
						ID:         "aws_secrets_store",
						Label:      "aws-secrets-store",
						Sublabel:   "SecretStore (aws)",
						Role:       "secret_store",
						Plane:      ir.PlaneControl,
						Provenance: []string{"k8s/secrets.yaml"},
					},
				},
				Edges: []ir.Edge{
					{
						ID:     "edge_api_db",
						Source: "checkout_api",
						Target: "postgres_db",
						Label:  "depends_on",
						Kind:   ir.KindData,
					},
					{
						ID:     "edge_api_secret",
						Source: "checkout_api",
						Target: "app_db_secret",
						Label:  "secret_ref: db_password",
						Kind:   ir.KindConfig,
					},
					{
						ID:     "edge_store_sync",
						Source: "aws_secrets_store",
						Target: "app_db_secret",
						Label:  "ext-stripe-secret",
						Kind:   ir.KindControl,
					},
				},
			},
		},
	}

	if err := ir.ValidateAgainstFacts(doc, rf, ir.ValidateOptions{}); err != nil {
		t.Fatalf("ir.ValidateAgainstFacts failed: %v", err)
	}

	wb, err := layout.SolveWorkbook(doc, nil, layout.Options{})
	if err != nil {
		t.Fatalf("layout.SolveWorkbook failed: %v", err)
	}

	renderOpts := render.RenderOptions{Repo: rf.Repo, Commit: rf.Commit}
	drawioBytes, err := render.WriteDrawio(wb, renderOpts)
	if err != nil {
		t.Fatalf("render.WriteDrawio failed: %v", err)
	}
	svgBytes, err := render.WriteDrawioSVG(wb, renderOpts)
	if err != nil {
		t.Fatalf("render.WriteDrawioSVG failed: %v", err)
	}

	factsJSON, err := json.MarshalIndent(rf, "", "  ")
	if err != nil {
		t.Fatalf("json.MarshalIndent RepoFacts: %v", err)
	}
	irJSON, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatalf("json.MarshalIndent DiagramIR: %v", err)
	}

	// 3. Assert ZERO occurrences of every canary string across all 4 outputs.
	canaries := []string{
		"REDLINE_CANARY_DOTENV_001",
		"REDLINE_CANARY_DOTENV_LOCAL_002",
		"REDLINE_CANARY_TFVARS_003",
		"REDLINE_CANARY_TFSTATE_004",
		"REDLINE_CANARY_PEM_005",
		"REDLINE_CANARY_KEY_006",
		"REDLINE_CANARY_K8S_DATA_007",
		"UkVETElORV9DQU5BUllfSzhTX0RBVEFfMDA3",
		"REDLINE_CANARY_K8S_DATA_TOKEN_008",
		"UkVETElORV9DQU5BUllfSzhTX0RBVEFfVE9LRU5fMDA4",
		"REDLINE_CANARY_K8S_STRINGDATA_009",
		"REDLINE_CANARY_COMPOSE_KEY_010",
		"REDLINE_CANARY_COMPOSE_ENV_011",
		absFixture,
		"/Users/",
		"/tmp/",
		"/var/folders/",
	}

	artifacts := map[string]string{
		"RepoFacts":   string(factsJSON),
		"DiagramIR":   string(irJSON),
		".drawio":     string(drawioBytes),
		".drawio.svg": string(svgBytes),
	}

	for name, content := range artifacts {
		for _, canary := range canaries {
			if strings.Contains(content, canary) {
				t.Fatalf("REDLINE VIOLATION: %s leaked forbidden string %q", name, canary)
			}
		}
	}

	// 4. Verify rendered outputs retain secret names, key names, consumer edges, and clean provenance.
	for _, wantText := range []string{"app-db-secret", "db_password", "Checkout API", "secret_ref"} {
		if !strings.Contains(string(drawioBytes), wantText) {
			t.Fatalf(".drawio missing expected metadata/consumer text %q", wantText)
		}
		if !strings.Contains(string(svgBytes), wantText) {
			t.Fatalf(".drawio.svg missing expected metadata/consumer text %q", wantText)
		}
	}

	// Decode .drawio and .drawio.svg to verify data-provenance attributes are strictly repo-relative.
	for _, sample := range []struct {
		name string
		data []byte
	}{
		{name: "redline.drawio", data: drawioBytes},
		{name: "redline.drawio.svg", data: svgBytes},
	} {
		dw, err := render.DecodeDiagramBytes(sample.name, sample.data)
		if err != nil {
			t.Fatalf("DecodeDiagramBytes(%s): %v", sample.name, err)
		}
		for _, diag := range dw.Diagrams {
			for _, cell := range diag.Cells {
				provRaw, ok := cell.DataAttrs["data-provenance"]
				if !ok || provRaw == "" {
					continue
				}
				var paths []string
				if err := json.Unmarshal([]byte(provRaw), &paths); err != nil {
					t.Fatalf("cell %q data-provenance invalid JSON %q: %v", cell.ID, provRaw, err)
				}
				for _, p := range paths {
					if _, err := facts.NormalizeRelPath(facts.StripLineSuffix(p)); err != nil {
						t.Fatalf("cell %q leaked non-repo-relative provenance %q: %v", cell.ID, p, err)
					}
					if facts.IsBlockedSecretFile(p) {
						t.Fatalf("cell %q provenance references blocked secret file %q", cell.ID, p)
					}
				}
			}
		}
	}
}
