package layout_test

import (
	"testing"

	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/layout"
)

func TestContainersSolver_AllPlanesLegendAndPorts(t *testing.T) {
	doc := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "edge-gateway",
			Repo:   "github.com/acme/edge-gateway",
			Commit: "deadbeef",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Runtime Containers",
				Nodes: []ir.Node{
					{ID: "ext_client", Label: "Client CLI", Role: "external", Plane: ir.PlaneExternal},
					{ID: "ext_admin", Label: "Ops Console", Role: "external", Plane: ir.PlaneExternal},
					{ID: "api_gw", Label: "API Gateway", Sublabel: "TLS & Auth", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/gateway"}},
					{ID: "ctrl_plane", Label: "Policy Controller", Role: "controller", Plane: ir.PlaneControl, Provenance: []string{"internal/policy"}},
					{ID: "cfg_store", Label: "Config Sync", Role: "service", Plane: ir.PlaneControl, Provenance: []string{"internal/config"}},
					{ID: "worker_pool", Label: "Worker Pool", Role: "worker", Plane: ir.PlaneData, Provenance: []string{"internal/worker"}},
					{ID: "stream_router", Label: "Stream Router", Role: "proxy", Plane: ir.PlaneData, Provenance: []string{"internal/router"}},
					{ID: "pg_db", Label: "PostgreSQL", Role: "database", Plane: ir.PlaneState, Provenance: []string{"deploy/postgres.yaml"}},
					{ID: "prom", Label: "Prometheus", Role: "observer", Plane: ir.PlaneObservability, Provenance: []string{"deploy/prom.yaml"}},
				},
				Edges: []ir.Edge{
					{ID: "e_client_gw", Source: "ext_client", Target: "api_gw", Label: "HTTPS", Protocol: "https", Kind: ir.KindData},
					{ID: "e_admin_gw", Source: "ext_admin", Target: "api_gw", Label: "Admin", Protocol: "https", Kind: ir.KindControl},
					{ID: "e_gw_ctrl", Source: "api_gw", Target: "ctrl_plane", Label: "Authorize", Protocol: "grpc", Kind: ir.KindControl},
					{ID: "e_gw_worker", Source: "api_gw", Target: "worker_pool", Label: "Dispatch", Protocol: "grpc", Kind: ir.KindAsync},
					{ID: "e_ctrl_cfg", Source: "ctrl_plane", Target: "cfg_store", Label: "Watch", Protocol: "grpc", Kind: ir.KindConfig},
					{ID: "e_worker_router", Source: "worker_pool", Target: "stream_router", Label: "Forward", Protocol: "tcp", Kind: ir.KindData},
					{ID: "e_worker_db", Source: "worker_pool", Target: "pg_db", Label: "Persist", Protocol: "postgres", Kind: ir.KindData},
					{ID: "e_router_prom", Source: "stream_router", Target: "prom", Label: "Metrics", Protocol: "http", Kind: ir.KindObserve},
				},
			},
		},
	}

	wb, err := layout.SolveWorkbook(doc, nil, layout.Options{})
	if err != nil {
		t.Fatalf("SolveWorkbook() failed: %v", err)
	}
	if len(wb.Views) != 1 {
		t.Fatalf("expected 1 solved view, got %d", len(wb.Views))
	}

	sv := wb.Views[0]
	rep := geometry.ValidateView(&sv)
	if !rep.Valid() {
		t.Fatalf("expected valid geometry, got: %v", rep.Err())
	}

	if sv.LegendRect == nil || len(sv.Legend) < 3 {
		t.Fatalf("expected auto-generated legend for 3+ roles, got %d items, rect=%v", len(sv.Legend), sv.LegendRect)
	}

	// Verify distributed ports when multiple edges enter api_gw from external callers.
	var entryPorts []float64
	for _, e := range sv.Edges {
		if e.Target == "api_gw" {
			entryPorts = append(entryPorts, e.EntryX)
		}
	}
	if len(entryPorts) != 2 || entryPorts[0] == entryPorts[1] {
		t.Fatalf("expected distinct distributed entry ports on api_gw, got %v", entryPorts)
	}
}

func TestContainersSolver_ExplicitNestedContainersAndMissingType(t *testing.T) {
	doc := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Nested",
				Nodes: []ir.Node{
					{ID: "cluster", Label: "K8s Cluster", Role: "cluster", Plane: ir.PlaneData, Provenance: []string{"deploy/k8s"}},
					{ID: "ns_core", Label: "Core Namespace", Role: "namespace", Plane: ir.PlaneData, Parent: "cluster", Provenance: []string{"deploy/k8s/core.yaml"}},
					{ID: "svc_a", Label: "Service A", Role: "service", Plane: ir.PlaneData, Parent: "ns_core", Provenance: []string{"cmd/a"}},
					{ID: "svc_b", Label: "Service B", Role: "worker", Plane: ir.PlaneData, Parent: "ns_core", Provenance: []string{"cmd/b"}},
				},
				Edges: []ir.Edge{
					{ID: "a_to_b", Source: "svc_a", Target: "svc_b", Label: "RPC", Kind: ir.KindSync},
				},
			},
		},
	}

	wb, err := layout.SolveWorkbook(doc, []string{ir.ViewContainers}, layout.Options{})
	if err != nil {
		t.Fatalf("SolveWorkbook() nested failed: %v", err)
	}
	if len(wb.Views[0].Containers) != 2 {
		t.Fatalf("expected 2 nested containers, got %d", len(wb.Views[0].Containers))
	}

	if _, err := layout.SolveWorkbook(doc, []string{ir.ViewSequence}, layout.Options{}); err == nil {
		t.Fatalf("expected error for missing requested view type")
	}
}
