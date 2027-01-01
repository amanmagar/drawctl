package layout_test

import (
	"strings"
	"testing"

	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/layout"
)

func TestSequenceSolver_LifecyclePhasesSelfCallReturnAndLegend(t *testing.T) {
	doc := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "gateway-lifecycle",
			Repo:   "github.com/acme/gateway",
			Commit: "abc1234",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewSequence,
				Title: "Startup, Request & Config Reload",
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "gateway", Label: "API Gateway", Sublabel: "HTTP/gRPC", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/gateway"}},
					{ID: "policy", Label: "Policy Engine", Role: "controller", Plane: ir.PlaneControl, Provenance: []string{"internal/policy"}},
					{ID: "db", Label: "PostgreSQL", Role: "database", Plane: ir.PlaneState, Provenance: []string{"deploy/postgres.yaml"}},
					{ID: "metrics", Label: "Prometheus", Role: "observer", Plane: ir.PlaneObservability, Provenance: []string{"deploy/prom.yaml"}},
				},
				Steps: []ir.Step{
					{Order: 1, Phase: "Startup", From: "gateway", To: "policy", Label: "Load Rules", Protocol: "grpc", Kind: ir.KindControl},
					{Order: 2, Phase: "Startup", From: "policy", To: "db", Label: "Fetch Policies", Protocol: "sql", Kind: ir.KindData},
					{Order: 3, Phase: "Startup", From: "db", To: "policy", Label: "Policy Set", Kind: ir.KindReturn},
					{Order: 4, Phase: "Startup", From: "policy", To: "gateway", Label: "Ready", Kind: ir.KindReturn},

					{Order: 5, Phase: "Request Flow", From: "client", To: "gateway", Label: "POST /orders", Protocol: "https", Kind: ir.KindSync},
					{Order: 6, Phase: "Request Flow", From: "gateway", To: "gateway", Label: "Validate JWT", Kind: ir.KindSync},
					{Order: 7, Phase: "Request Flow", From: "gateway", To: "db", Label: "Insert Order", Protocol: "sql", Kind: ir.KindData},
					{Order: 8, Phase: "Request Flow", From: "db", To: "gateway", Label: "201 Row", Kind: ir.KindReturn},
					{Order: 9, Phase: "Request Flow", From: "gateway", To: "metrics", Label: "Emit Latency", Protocol: "otlp", Kind: ir.KindObserve},
					{Order: 10, Phase: "Request Flow", From: "gateway", To: "client", Label: "201 Created", Protocol: "https", Kind: ir.KindReturn},

					{Order: 11, Phase: "Config Reload", From: "policy", To: "gateway", Label: "Push Config", Protocol: "grpc", Kind: ir.KindConfig},
					{Order: 12, Phase: "Config Reload", From: "gateway", To: "metrics", Label: "Reload Event", Kind: ir.KindAsync},
					{Order: 13, Phase: "Config Reload", From: "metrics", To: "metrics", Label: "Compact Ring", Kind: ir.KindSync},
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
	if len(sv.Lifelines) != 5 {
		t.Fatalf("expected 5 lifelines, got %d", len(sv.Lifelines))
	}
	if len(sv.PhaseBands) != 3 {
		t.Fatalf("expected 3 phase bands, got %d", len(sv.PhaseBands))
	}
	wantPhases := []string{"Startup", "Request Flow", "Config Reload"}
	for i, want := range wantPhases {
		if sv.PhaseBands[i].Label != want {
			t.Fatalf("phase band[%d] = %q, want %q", i, sv.PhaseBands[i].Label, want)
		}
	}
	if len(sv.Edges) != len(doc.Views[0].Steps) {
		t.Fatalf("expected %d routed edges, got %d", len(doc.Views[0].Steps), len(sv.Edges))
	}
	if len(sv.Activations) == 0 {
		t.Fatalf("expected non-empty activation bars")
	}
	if sv.LegendRect == nil || len(sv.Legend) < 3 {
		t.Fatalf("expected auto-generated legend for 3+ roles, got len=%d rect=%v", len(sv.Legend), sv.LegendRect)
	}

	// Verify strict geometry validation passes with 0 issues.
	rep := geometry.ValidateView(&sv)
	if !rep.Valid() {
		t.Fatalf("expected valid sequence geometry, got: %v", rep.Err())
	}

	// Verify grid snapping and Lifeline BottomY consistency.
	llX := make(map[string]int, len(sv.Lifelines))
	llByID := make(map[string]geometry.Lifeline, len(sv.Lifelines))
	for _, ll := range sv.Lifelines {
		llX[ll.NodeID] = ll.X
		llByID[ll.NodeID] = ll
		if ll.BottomY <= ll.TopY {
			t.Fatalf("lifeline %q BottomY (%d) <= TopY (%d)", ll.NodeID, ll.BottomY, ll.TopY)
		}
	}

	// Verify step Y increases strictly, ports are strictly in (0,1) matching waypoint Y, and self-call / right-to-left return / dashed flags.
	prevY := 0
	var foundSelfCall, foundRightToLeftReturn, foundAsync bool
	for _, e := range sv.Edges {
		if e.LabelPos == nil {
			t.Fatalf("edge %q missing LabelPos", e.ID)
		}
		if e.ExitX != 0.5 || e.EntryX != 0.5 {
			t.Fatalf("edge %q expected ExitX=0.5 EntryX=0.5, got ExitX=%v EntryX=%v", e.ID, e.ExitX, e.EntryX)
		}
		if e.ExitY <= 0 || e.ExitY >= 1 || e.EntryY <= 0 || e.EntryY >= 1 {
			t.Fatalf("edge %q ports must be strictly in (0,1), got ExitY=%v EntryY=%v", e.ID, e.ExitY, e.EntryY)
		}
		srcLL := llByID[e.Source]
		dstLL := llByID[e.Target]
		srcTotalH := float64(srcLL.BottomY - srcLL.HeaderRect.Y)
		dstTotalH := float64(dstLL.BottomY - dstLL.HeaderRect.Y)
		gotStartY := srcLL.HeaderRect.Y + int(e.ExitY*srcTotalH+0.5)
		gotEndY := dstLL.HeaderRect.Y + int(e.EntryY*dstTotalH+0.5)
		if gotStartY != e.Waypoints[0].Y {
			t.Fatalf("edge %q ExitY=%v maps to Y=%d, want %d", e.ID, e.ExitY, gotStartY, e.Waypoints[0].Y)
		}
		if gotEndY != e.Waypoints[len(e.Waypoints)-1].Y {
			t.Fatalf("edge %q EntryY=%v maps to Y=%d, want %d", e.ID, e.EntryY, gotEndY, e.Waypoints[len(e.Waypoints)-1].Y)
		}
		if e.SelfCall {
			foundSelfCall = true
			if len(e.Waypoints) != 4 {
				t.Fatalf("self-call edge %q expected 4 waypoints, got %d", e.ID, len(e.Waypoints))
			}
			// Right-side orthogonal loop: [x,y] -> [x+w,y] -> [x+w,y+h] -> [x,y+h]
			if e.Waypoints[1].X <= e.Waypoints[0].X || e.Waypoints[2].Y <= e.Waypoints[1].Y {
				t.Fatalf("self-call edge %q does not form a right-side orthogonal loop: %+v", e.ID, e.Waypoints)
			}
			if e.Waypoints[0].Y <= prevY {
				t.Fatalf("edge %q Y (%d) did not advance past previous Y (%d)", e.ID, e.Waypoints[0].Y, prevY)
			}
			prevY = e.Waypoints[3].Y
			continue
		}

		if len(e.Waypoints) != 2 {
			t.Fatalf("normal edge %q expected 2 waypoints, got %d", e.ID, len(e.Waypoints))
		}
		if e.Waypoints[0].X != llX[e.Source] || e.Waypoints[1].X != llX[e.Target] {
			t.Fatalf("edge %q waypoints %+v do not match lifeline X (%d -> %d)",
				e.ID, e.Waypoints, llX[e.Source], llX[e.Target])
		}
		if e.Waypoints[0].Y != e.Waypoints[1].Y {
			t.Fatalf("edge %q is not horizontal: %+v", e.ID, e.Waypoints)
		}
		if e.Waypoints[0].Y <= prevY {
			t.Fatalf("edge %q Y (%d) did not advance past previous Y (%d)", e.ID, e.Waypoints[0].Y, prevY)
		}
		prevY = e.Waypoints[0].Y

		wantDashed := e.Kind == ir.KindReturn || e.Kind == ir.KindAsync
		if e.Dashed != wantDashed {
			t.Fatalf("edge %q (kind=%s) Dashed=%v, want %v", e.ID, e.Kind, e.Dashed, wantDashed)
		}
		if e.Kind == ir.KindAsync {
			foundAsync = true
		}
		if e.Kind == ir.KindReturn && llX[e.Source] > llX[e.Target] {
			foundRightToLeftReturn = true
			if e.Waypoints[0].X <= e.Waypoints[1].X {
				t.Fatalf("right-to-left return %q waypoints inverted: %+v", e.ID, e.Waypoints)
			}
		}
	}

	if !foundSelfCall || !foundRightToLeftReturn || !foundAsync {
		t.Fatalf("missing expected edge cases: selfCall=%v rtlReturn=%v async=%v",
			foundSelfCall, foundRightToLeftReturn, foundAsync)
	}
}

func TestSequenceSolver_StepOrderingAndUnphased(t *testing.T) {
	view := ir.View{
		Type:  ir.ViewSequence,
		Title: "Unphased Out-of-Order",
		Nodes: []ir.Node{
			{ID: "caller", Label: "Caller", Role: "service", Plane: ir.PlaneEdge, Provenance: []string{"cmd/caller"}},
			{ID: "callee", Label: "Callee", Role: "service", Plane: ir.PlaneData, Provenance: []string{"cmd/callee"}},
		},
		Steps: []ir.Step{
			{Order: 2, From: "callee", To: "caller", Label: "Response", Kind: ir.KindReturn},
			{Order: 1, From: "caller", To: "callee", Label: "Invoke", Kind: ir.KindSync},
		},
	}

	sv, err := layout.SolveView(view, layout.Options{})
	if err != nil {
		t.Fatalf("SolveView() failed: %v", err)
	}
	if len(sv.PhaseBands) != 0 {
		t.Fatalf("expected 0 phase bands for unphased steps, got %d", len(sv.PhaseBands))
	}
	if sv.LegendRect != nil {
		t.Fatalf("expected nil LegendRect for <3 distinct roles, got %+v", sv.LegendRect)
	}
	if len(sv.Edges) != 2 {
		t.Fatalf("expected 2 edges, got %d", len(sv.Edges))
	}
	if sv.Edges[0].Source != "caller" || sv.Edges[1].Source != "callee" {
		t.Fatalf("expected steps sorted by Order ascending, got %s then %s", sv.Edges[0].Source, sv.Edges[1].Source)
	}
	if rep := geometry.ValidateView(sv); !rep.Valid() {
		t.Fatalf("expected valid unphased geometry, got: %v", rep.Err())
	}
}

func TestSequenceSolver_ValidationErrors(t *testing.T) {
	validNodes := []ir.Node{
		{ID: "svc_a", Label: "Service A", Plane: ir.PlaneEdge, Provenance: []string{"cmd/a"}},
		{ID: "svc_b", Label: "Service B", Plane: ir.PlaneData, Provenance: []string{"cmd/b"}},
	}

	tests := []struct {
		name    string
		view    ir.View
		wantErr string
	}{
		{
			name: "empty nodes",
			view: ir.View{
				Type:  ir.ViewSequence,
				Steps: []ir.Step{{Order: 1, From: "svc_a", To: "svc_b", Kind: ir.KindSync}},
			},
			wantErr: "participant node",
		},
		{
			name: "empty steps",
			view: ir.View{
				Type:  ir.ViewSequence,
				Nodes: validNodes,
			},
			wantErr: "at least one step",
		},
		{
			name: "empty node id",
			view: ir.View{
				Type:  ir.ViewSequence,
				Nodes: []ir.Node{{ID: "", Label: "Empty", Plane: ir.PlaneEdge}},
				Steps: []ir.Step{{Order: 1, From: "", To: "", Kind: ir.KindSync}},
			},
			wantErr: "must not be empty",
		},
		{
			name: "duplicate node id",
			view: ir.View{
				Type: ir.ViewSequence,
				Nodes: []ir.Node{
					{ID: "svc_a", Label: "A1", Plane: ir.PlaneEdge},
					{ID: "svc_a", Label: "A2", Plane: ir.PlaneData},
				},
				Steps: []ir.Step{{Order: 1, From: "svc_a", To: "svc_a", Kind: ir.KindSync}},
			},
			wantErr: "duplicate",
		},
		{
			name: "unknown from participant",
			view: ir.View{
				Type:  ir.ViewSequence,
				Nodes: validNodes,
				Steps: []ir.Step{{Order: 1, From: "ghost", To: "svc_b", Kind: ir.KindSync}},
			},
			wantErr: "unknown 'from' participant",
		},
		{
			name: "unknown to participant",
			view: ir.View{
				Type:  ir.ViewSequence,
				Nodes: validNodes,
				Steps: []ir.Step{{Order: 1, From: "svc_a", To: "ghost", Kind: ir.KindSync}},
			},
			wantErr: "unknown 'to' participant",
		},
		{
			name: "invalid step kind",
			view: ir.View{
				Type:  ir.ViewSequence,
				Nodes: validNodes,
				Steps: []ir.Step{{Order: 1, From: "svc_a", To: "svc_b", Kind: "broadcast"}},
			},
			wantErr: "invalid kind",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := layout.SolveView(tt.view, layout.Options{})
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestSequenceSolver_ValidatorCatchesSequenceViolations(t *testing.T) {
	base := func() *geometry.SolvedView {
		sv, err := layout.SolveView(ir.View{
			Type:  ir.ViewSequence,
			Title: "Negative Checks",
			Nodes: []ir.Node{
				{ID: "svc_a", Label: "Service A", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/a"}},
				{ID: "svc_b", Label: "Service B", Role: "worker", Plane: ir.PlaneData, Provenance: []string{"cmd/b"}},
			},
			Steps: []ir.Step{
				{Order: 1, Phase: "Flow", From: "svc_a", To: "svc_b", Label: "Call", Kind: ir.KindSync},
				{Order: 2, Phase: "Flow", From: "svc_b", To: "svc_a", Label: "Done", Kind: ir.KindReturn},
			},
		}, layout.Options{})
		if err != nil {
			t.Fatalf("SolveView: %v", err)
		}
		return sv
	}

	t.Run("rejects lifeline header overlap", func(t *testing.T) {
		sv := base()
		sv.Lifelines[1].HeaderRect.X = sv.Lifelines[0].HeaderRect.X + 40
		rep := geometry.ValidateView(sv)
		if rep.Valid() {
			t.Fatalf("expected validation failure for overlapping lifeline headers")
		}
	})

	t.Run("rejects activation overlapping header", func(t *testing.T) {
		sv := base()
		sv.Activations[0].Rect.Y = sv.Lifelines[0].HeaderRect.Y + 10
		rep := geometry.ValidateView(sv)
		if rep.Valid() {
			t.Fatalf("expected validation failure for activation overlapping header")
		}
	})

	t.Run("rejects overlapping step labels", func(t *testing.T) {
		sv := base()
		sv.Edges[1].LabelPos = &geometry.Point{
			X: sv.Edges[0].LabelPos.X,
			Y: sv.Edges[0].LabelPos.Y,
		}
		rep := geometry.ValidateView(sv)
		if rep.Valid() {
			t.Fatalf("expected validation failure for overlapping step labels")
		}
	})

	t.Run("rejects unsnapped waypoint", func(t *testing.T) {
		sv := base()
		sv.Edges[0].Waypoints[0].Y += 5
		rep := geometry.ValidateView(sv)
		if rep.Valid() {
			t.Fatalf("expected validation failure for unsnapped waypoint")
		}
	})
}

func TestSequenceSolver_MultiTabContainersAndSequence(t *testing.T) {
	doc := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "multi-tab",
			Repo:   "github.com/acme/service",
			Commit: "feedface",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Containers",
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "api", Label: "API", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/api"}},
					{ID: "db", Label: "DB", Role: "database", Plane: ir.PlaneState, Provenance: []string{"deploy/db.yaml"}},
				},
				Edges: []ir.Edge{
					{ID: "e1", Source: "client", Target: "api", Label: "HTTPS", Kind: ir.KindData},
					{ID: "e2", Source: "api", Target: "db", Label: "SQL", Kind: ir.KindData},
				},
			},
			{
				Type:  ir.ViewSequence,
				Title: "Request Lifecycle",
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "api", Label: "API", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/api"}},
					{ID: "db", Label: "DB", Role: "database", Plane: ir.PlaneState, Provenance: []string{"deploy/db.yaml"}},
				},
				Steps: []ir.Step{
					{Order: 1, Phase: "Request", From: "client", To: "api", Label: "GET /items", Kind: ir.KindSync},
					{Order: 2, Phase: "Request", From: "api", To: "db", Label: "SELECT", Kind: ir.KindData},
					{Order: 3, Phase: "Request", From: "db", To: "api", Label: "Rows", Kind: ir.KindReturn},
					{Order: 4, Phase: "Request", From: "api", To: "client", Label: "200 OK", Kind: ir.KindReturn},
				},
			},
		},
	}

	wbAll, err := layout.SolveWorkbook(doc, nil, layout.Options{})
	if err != nil {
		t.Fatalf("SolveWorkbook(all) failed: %v", err)
	}
	if len(wbAll.Views) != 2 {
		t.Fatalf("expected 2 solved views, got %d", len(wbAll.Views))
	}
	if wbAll.Views[0].Type != ir.ViewContainers || wbAll.Views[1].Type != ir.ViewSequence {
		t.Fatalf("unexpected view order: %s, %s", wbAll.Views[0].Type, wbAll.Views[1].Type)
	}
	if rep := geometry.ValidateWorkbook(wbAll); !rep.Valid() {
		t.Fatalf("expected multi-tab workbook to pass geometry validation: %v", rep.Err())
	}

	wbSeq, err := layout.SolveWorkbook(doc, []string{ir.ViewSequence}, layout.Options{})
	if err != nil {
		t.Fatalf("SolveWorkbook(sequence only) failed: %v", err)
	}
	if len(wbSeq.Views) != 1 || wbSeq.Views[0].Type != ir.ViewSequence {
		t.Fatalf("expected 1 sequence view, got %+v", wbSeq.Views)
	}
}
