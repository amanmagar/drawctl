package ir_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/amanmagar/drawctl/pkg/facts"
	"github.com/amanmagar/drawctl/pkg/ir"
)

func validContainersIR() *ir.DiagramIR {
	return &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:       "edge-gateway",
			Repo:        "github.com/acme/edge-gateway",
			Commit:      "a1b2c3d4",
			GeneratedAt: "2026-12-28T13:00:00Z",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Runtime Architecture",
				Nodes: []ir.Node{
					{
						ID:    "client_app",
						Label: "External Client",
						Role:  "external",
						Plane: ir.PlaneExternal,
					},
					{
						ID:         "gateway_boundary",
						Label:      "Gateway Cluster",
						Role:       "container",
						Plane:      ir.PlaneEdge,
						Provenance: []string{"cmd/gateway"},
					},
					{
						ID:         "grpc_ingress",
						Label:      "gRPC Ingress",
						Sublabel:   "TLS & routing",
						Role:       "service",
						Plane:      ir.PlaneEdge,
						Parent:     "gateway_boundary",
						Provenance: []string{"cmd/gateway", "internal/ingress"},
					},
					{
						ID:         "dispatch_worker",
						Label:      "Dispatch Worker",
						Role:       "worker",
						Plane:      ir.PlaneData,
						Provenance: []string{"internal/worker"},
					},
				},
				Edges: []ir.Edge{
					{
						ID:       "client_to_ingress",
						Source:   "client_app",
						Target:   "grpc_ingress",
						Label:    "RPC",
						Protocol: "grpc",
						Kind:     ir.KindData,
					},
					{
						ID:       "ingress_to_worker",
						Source:   "grpc_ingress",
						Target:   "dispatch_worker",
						Label:    "Enqueue",
						Protocol: "grpc",
						Kind:     ir.KindAsync,
					},
				},
			},
		},
	}
}

func TestValidate_ValidAndFailures(t *testing.T) {
	tests := []struct {
		name      string
		mutate    func(doc *ir.DiagramIR)
		opts      ir.ValidateOptions
		wantError string
	}{
		{
			name:   "valid containers IR",
			mutate: func(doc *ir.DiagramIR) {},
		},
		{
			name: "reserved node id 0",
			mutate: func(doc *ir.DiagramIR) {
				doc.Views[0].Nodes[0].ID = "0"
			},
			wantError: "reserved Draw.io id",
		},
		{
			name: "reserved edge id 1",
			mutate: func(doc *ir.DiagramIR) {
				doc.Views[0].Edges[0].ID = "1"
			},
			wantError: "reserved Draw.io id",
		},
		{
			name: "duplicate node id",
			mutate: func(doc *ir.DiagramIR) {
				dup := doc.Views[0].Nodes[3]
				doc.Views[0].Nodes = append(doc.Views[0].Nodes, dup)
			},
			wantError: "duplicate node id",
		},
		{
			name: "dangling edge target",
			mutate: func(doc *ir.DiagramIR) {
				doc.Views[0].Edges[0].Target = "missing_node"
			},
			wantError: "does not exist in view nodes",
		},
		{
			name: "non-external missing provenance",
			mutate: func(doc *ir.DiagramIR) {
				doc.Views[0].Nodes[3].Provenance = nil
			},
			wantError: "must specify at least one repo-relative provenance path",
		},
		{
			name: "absolute provenance rejected",
			mutate: func(doc *ir.DiagramIR) {
				doc.Views[0].Nodes[3].Provenance = []string{"/Users/alice/repo/internal/worker"}
			},
			wantError: "absolute path is not allowed",
		},
		{
			name: "parent cycle rejected",
			mutate: func(doc *ir.DiagramIR) {
				doc.Views[0].Nodes[1].Parent = "grpc_ingress"
			},
			wantError: "cycle",
		},
		{
			name: "node cap exceeded",
			mutate: func(doc *ir.DiagramIR) {
				for i := 0; i < 16; i++ {
					doc.Views[0].Nodes = append(doc.Views[0].Nodes, ir.Node{
						ID:         fmt.Sprintf("extra_%d", i),
						Label:      "Extra",
						Plane:      ir.PlaneData,
						Provenance: []string{"internal/worker"},
					})
				}
			},
			wantError: "exceeding cap 16",
		},
		{
			name: "deployment full detail raises cap to 40",
			mutate: func(doc *ir.DiagramIR) {
				doc.Views[0].Type = ir.ViewDeployment
				for i := 0; i < 20; i++ {
					doc.Views[0].Nodes = append(doc.Views[0].Nodes, ir.Node{
						ID:         fmt.Sprintf("res_%d", i),
						Label:      "Resource",
						Plane:      ir.PlaneData,
						Provenance: []string{"infra/main.tf"},
					})
				}
			},
			opts: ir.ValidateOptions{Detail: "full"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := validContainersIR()
			tt.mutate(doc)
			err := ir.Validate(doc, tt.opts)
			if tt.wantError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tt.wantError)
			}
			var verr *ir.ValidationError
			if !errors.As(err, &verr) {
				t.Fatalf("expected *ir.ValidationError, got %T", err)
			}
			if !strings.Contains(err.Error(), tt.wantError) {
				t.Fatalf("error %q does not contain %q", err.Error(), tt.wantError)
			}
		})
	}
}

func TestValidateAgainstFacts(t *testing.T) {
	rf := facts.NewRepoFacts("github.com/acme/edge-gateway", "a1b2c3d4", "2026-12-28T13:00:00Z")
	rf.Files = []string{
		"cmd/gateway/main.go",
		"internal/ingress/server.go",
		"internal/worker/pool.go",
	}

	doc := validContainersIR()
	if err := ir.ValidateAgainstFacts(doc, rf, ir.ValidateOptions{}); err != nil {
		t.Fatalf("expected valid against facts, got %v", err)
	}

	doc.Views[0].Nodes[3].Provenance = []string{"internal/hallucinated"}
	err := ir.ValidateAgainstFacts(doc, rf, ir.ValidateOptions{})
	if err == nil || !strings.Contains(err.Error(), "does not match any path in RepoFacts") {
		t.Fatalf("expected hallucinated provenance error, got %v", err)
	}
}

func TestValidate_Sequence(t *testing.T) {
	doc := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Views: []ir.View{
			{
				Type: ir.ViewSequence,
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Plane: ir.PlaneExternal},
					{ID: "api", Label: "API", Plane: ir.PlaneEdge, Provenance: []string{"cmd/api"}},
				},
				Steps: []ir.Step{
					{Order: 1, Phase: "Request", From: "client", To: "api", Label: "POST /jobs", Kind: ir.KindSync},
					{Order: 2, Phase: "Request", From: "api", To: "missing", Label: "Fail", Kind: ir.KindReturn},
				},
			},
		},
	}

	err := ir.Validate(doc, ir.ValidateOptions{})
	if err == nil || !strings.Contains(err.Error(), "does not exist in view nodes") {
		t.Fatalf("expected dangling step target error, got %v", err)
	}
}
