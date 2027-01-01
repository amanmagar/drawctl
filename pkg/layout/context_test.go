package layout_test

import (
	"testing"

	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/layout"
)

func TestContextSolver_ThreeBandTrustBoundaryAndValidation(t *testing.T) {
	t.Parallel()

	doc := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "payments-core",
			Repo:   "github.com/acme/payments-core",
			Commit: "deadbeef",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewContext,
				Title: "Payments System Context",
				Nodes: []ir.Node{
					// Band 1: External callers
					{ID: "web_client", Label: "Web App", Role: "client", Plane: ir.PlaneExternal},
					{ID: "mobile_app", Label: "Mobile SDK", Role: "client", Plane: ir.PlaneExternal},
					{ID: "partner_api", Label: "Partner Webhook", Role: "external", Plane: ir.PlaneExternal},

					// Band 2: Internal system nodes (unparented -> wrapped in Trust Boundary)
					{ID: "api_edge", Label: "Edge API Gateway", Sublabel: "TLS 1.3", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/gateway"}},
					{ID: "auth_ctrl", Label: "Policy Engine", Role: "controller", Plane: ir.PlaneControl, Provenance: []string{"internal/policy"}},
					{ID: "ledger_svc", Label: "Ledger Core", Role: "service", Plane: ir.PlaneData, Provenance: []string{"internal/ledger"}},
					{ID: "settlement_worker", Label: "Settlement Worker", Role: "worker", Plane: ir.PlaneData, Provenance: []string{"internal/settle"}},
					{ID: "otel_col", Label: "OTel Collector", Role: "observer", Plane: ir.PlaneObservability, Provenance: []string{"deploy/otel.yaml"}},

					// Band 3: External dependencies & state origins
					{ID: "stripe_ext", Label: "Stripe Gateway", Role: "external", Plane: ir.PlaneExternal},
					{ID: "idp_oidc", Label: "Okta OIDC", Role: "idp", Plane: ir.PlaneExternal},
					{ID: "pg_primary", Label: "Managed Postgres", Role: "database", Plane: ir.PlaneState, Provenance: []string{"infra/rds.tf"}},
				},
				Edges: []ir.Edge{
					{ID: "e_web_edge", Source: "web_client", Target: "api_edge", Label: "HTTPS", Protocol: "https", Kind: ir.KindData},
					{ID: "e_mob_edge", Source: "mobile_app", Target: "api_edge", Label: "gRPC", Protocol: "grpc", Kind: ir.KindData},
					{ID: "e_part_edge", Source: "partner_api", Target: "api_edge", Label: "Webhook", Protocol: "https", Kind: ir.KindAsync},
					{ID: "e_edge_auth", Source: "api_edge", Target: "auth_ctrl", Label: "Authorize", Protocol: "grpc", Kind: ir.KindControl},
					{ID: "e_edge_ledger", Source: "api_edge", Target: "ledger_svc", Label: "Post Entry", Protocol: "grpc", Kind: ir.KindSync},
					{ID: "e_ledger_worker", Source: "ledger_svc", Target: "settlement_worker", Label: "Enqueue", Protocol: "nats", Kind: ir.KindAsync},
					{ID: "e_ledger_obs", Source: "ledger_svc", Target: "otel_col", Label: "Traces", Protocol: "otlp", Kind: ir.KindObserve},
					{ID: "e_auth_idp", Source: "auth_ctrl", Target: "idp_oidc", Label: "JWKS", Protocol: "https", Kind: ir.KindControl},
					{ID: "e_worker_stripe", Source: "settlement_worker", Target: "stripe_ext", Label: "Payout API", Protocol: "https", Kind: ir.KindData},
					{ID: "e_ledger_pg", Source: "ledger_svc", Target: "pg_primary", Label: "Commit Tx", Protocol: "postgres", Kind: ir.KindData},
					// Bypass edge directly from external caller to external dependency must route around Trust Boundary.
					{ID: "e_web_idp", Source: "web_client", Target: "idp_oidc", Label: "Login", Protocol: "oidc", Kind: ir.KindControl},
				},
			},
		},
	}

	wb, err := layout.SolveWorkbook(doc, []string{ir.ViewContext}, layout.Options{})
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

	if len(sv.Containers) != 1 {
		t.Fatalf("expected 1 synthesized trust boundary container, got %d", len(sv.Containers))
	}
	boundary := sv.Containers[0]
	if boundary.Role != "boundary" {
		t.Fatalf("expected trust boundary role=boundary, got %q", boundary.Role)
	}

	nodeByID := make(map[string]geometry.PositionedNode, len(sv.Nodes))
	for _, n := range sv.Nodes {
		nodeByID[n.ID] = n
	}

	// Verify Band 1 (Callers) sits strictly above Band 2 (Trust Boundary).
	for _, callerID := range []string{"web_client", "mobile_app", "partner_api"} {
		n := nodeByID[callerID]
		if n.Rect.Bottom() >= boundary.Rect.Y {
			t.Fatalf("caller %q %+v should be above trust boundary %+v", callerID, n.Rect, boundary.Rect)
		}
		if n.Parent != "" {
			t.Fatalf("caller %q should not be parented inside trust boundary, got %q", callerID, n.Parent)
		}
	}

	// Verify Band 2 internal nodes lie inside Trust Boundary.
	for _, internalID := range []string{"api_edge", "auth_ctrl", "ledger_svc", "settlement_worker", "otel_col"} {
		n := nodeByID[internalID]
		if n.Parent != boundary.ID {
			t.Fatalf("internal node %q Parent = %q, want %q", internalID, n.Parent, boundary.ID)
		}
		if !boundary.Rect.ContainsWithPadding(n.Rect, 30, 10, 10) {
			t.Fatalf("internal node %q %+v not properly enclosed in %+v", internalID, n.Rect, boundary.Rect)
		}
	}

	// Verify Band 3 (Dependencies/State) sits strictly below Band 2 (Trust Boundary).
	for _, depID := range []string{"stripe_ext", "idp_oidc", "pg_primary"} {
		n := nodeByID[depID]
		if n.Rect.Y <= boundary.Rect.Bottom() {
			t.Fatalf("dependency %q %+v should be below trust boundary %+v", depID, n.Rect, boundary.Rect)
		}
	}

	// Verify distributed ports when 3 callers target api_edge.
	portXs := make(map[float64]bool)
	for _, e := range sv.Edges {
		if e.Target == "api_edge" {
			portXs[e.EntryX] = true
		}
	}
	if len(portXs) != 3 {
		t.Fatalf("expected 3 distinct entry ports on api_edge, got %d (%v)", len(portXs), portXs)
	}

	if sv.LegendRect == nil || len(sv.Legend) < 3 {
		t.Fatalf("expected auto-generated legend, got items=%d rect=%v", len(sv.Legend), sv.LegendRect)
	}
}

func TestContextSolver_ExplicitBoundaryAndNegativeValidatorChecks(t *testing.T) {
	t.Parallel()

	view := ir.View{
		Type:  ir.ViewContext,
		Title: "Explicit Boundary",
		Nodes: []ir.Node{
			{ID: "caller", Label: "CLI User", Role: "client", Plane: ir.PlaneExternal},
			{ID: "sys_box", Label: "Control Service", Role: "boundary", Plane: ir.PlaneControl, Provenance: []string{"cmd/ctrl"}},
			{ID: "ctrl_api", Label: "Control API", Role: "service", Plane: ir.PlaneControl, Parent: "sys_box", Provenance: []string{"cmd/ctrl"}},
			{ID: "ext_kms", Label: "Cloud KMS", Role: "kms", Plane: ir.PlaneExternal},
		},
		Edges: []ir.Edge{
			{ID: "e1", Source: "caller", Target: "ctrl_api", Label: "gRPC", Protocol: "grpc", Kind: ir.KindControl},
			{ID: "e2", Source: "ctrl_api", Target: "ext_kms", Label: "Sign", Protocol: "https", Kind: ir.KindControl},
		},
	}

	sv, err := layout.SolveView(view, layout.Options{})
	if err != nil {
		t.Fatalf("SolveView failed: %v", err)
	}
	if len(sv.Containers) != 1 || sv.Containers[0].ID != "sys_box" {
		t.Fatalf("expected explicit sys_box container reused without double wrapping, got %+v", sv.Containers)
	}
	if rep := geometry.ValidateView(sv); !rep.Valid() {
		t.Fatalf("expected valid view, got: %v", rep.Err())
	}

	t.Run("negative validator catches overlap", func(t *testing.T) {
		broken := *sv
		broken.Nodes = append([]geometry.PositionedNode(nil), sv.Nodes...)
		broken.Nodes[0].Rect = broken.Nodes[1].Rect
		if rep := geometry.ValidateView(&broken); rep.Valid() {
			t.Fatalf("expected overlap validation failure")
		}
	})

	t.Run("negative validator catches container escape", func(t *testing.T) {
		broken := *sv
		broken.Nodes = append([]geometry.PositionedNode(nil), sv.Nodes...)
		// Move child node outside sys_box.
		for i := range broken.Nodes {
			if broken.Nodes[i].ID == "ctrl_api" {
				broken.Nodes[i].Rect.Y = broken.Containers[0].Rect.Y + 10 // violates top >= 30
			}
		}
		if rep := geometry.ValidateView(&broken); rep.Valid() {
			t.Fatalf("expected container escape validation failure")
		}
	})

	t.Run("negative validator catches edge through box", func(t *testing.T) {
		broken := *sv
		broken.Nodes = append([]geometry.PositionedNode(nil), sv.Nodes...)
		broken.Edges = []geometry.RoutedEdge{
			{
				ID:     "bad_edge",
				Source: "caller",
				Target: "ext_kms",
				Kind:   ir.KindControl,
				ExitX:  0.5,
				ExitY:  1.0,
				EntryX: 0.5,
				EntryY: 0.0,
				// Route straight through ctrl_api's center.
				Waypoints: []geometry.Point{
					{X: broken.Nodes[1].Rect.X + 40, Y: broken.Nodes[1].Rect.Y + 40},
				},
			},
		}
		if rep := geometry.ValidateView(&broken); rep.Valid() {
			t.Fatalf("expected edge-through-box validation failure")
		}
	})
}

func TestContextSolver_EmptyView(t *testing.T) {
	t.Parallel()

	sv, err := layout.SolveView(ir.View{Type: ir.ViewContext}, layout.Options{})
	if err != nil {
		t.Fatalf("unexpected error for empty view: %v", err)
	}
	if sv.Title != "System Context" {
		t.Fatalf("default title = %q, want %q", sv.Title, "System Context")
	}
}
