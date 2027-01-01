package geometry_test

import (
	"testing"

	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/ir"
)

func hasIssueKind(report *geometry.ValidationReport, kind geometry.IssueKind) bool {
	for _, iss := range report.Issues {
		if iss.Kind == kind {
			return true
		}
	}
	return false
}

func TestValidateView_ValidAndNegativeCases(t *testing.T) {
	baseView := func() *geometry.SolvedView {
		return &geometry.SolvedView{
			Type:   ir.ViewContainers,
			Title:  "Valid",
			Width:  800,
			Height: 500,
			Containers: []geometry.ContainerBox{
				{
					ID:    "lane_edge",
					Label: "Edge Plane",
					Plane: ir.PlaneEdge,
					Rect:  geometry.Rect{X: 40, Y: 40, W: 240, H: 200},
				},
			},
			Nodes: []geometry.PositionedNode{
				{
					ID:     "ingress",
					Label:  "Ingress",
					Plane:  ir.PlaneEdge,
					Parent: "lane_edge",
					Rect:   geometry.Rect{X: 60, Y: 80, W: 180, H: 80},
				},
				{
					ID:    "blocker",
					Label: "Blocker",
					Plane: ir.PlaneControl,
					Rect:  geometry.Rect{X: 340, Y: 80, W: 160, H: 80},
				},
				{
					ID:    "worker",
					Label: "Worker",
					Plane: ir.PlaneData,
					Rect:  geometry.Rect{X: 560, Y: 80, W: 160, H: 80},
				},
			},
			Edges: []geometry.RoutedEdge{
				{
					ID:     "e1",
					Source: "ingress",
					Target: "worker",
					Kind:   ir.KindData,
					ExitX:  0.5,
					ExitY:  1.0,
					EntryX: 0.5,
					EntryY: 1.0,
					Waypoints: []geometry.Point{
						{X: 150, Y: 280},
						{X: 640, Y: 280},
					},
				},
			},
			Legend: []geometry.LegendItem{
				{Role: "service", Label: "Service", Color: "#dae8fc"},
			},
			LegendRect: &geometry.Rect{X: 40, Y: 340, W: 300, H: 60},
		}
	}

	t.Run("valid view passes with zero issues", func(t *testing.T) {
		sv := baseView()
		rep := geometry.ValidateView(sv)
		if !rep.Valid() {
			t.Fatalf("expected valid view, got issues: %v", rep.Err())
		}
	})

	t.Run("rejects sibling node overlap", func(t *testing.T) {
		sv := baseView()
		sv.Nodes[2].Rect = geometry.Rect{X: 400, Y: 100, W: 160, H: 80}
		rep := geometry.ValidateView(sv)
		if !hasIssueKind(rep, geometry.IssueNodeOverlap) {
			t.Fatalf("expected node_overlap issue, got %+v", rep.Issues)
		}
	})

	t.Run("rejects container escape on top header padding", func(t *testing.T) {
		sv := baseView()
		// Top padding is only 20px (60 - 40), violating >= 30px requirement.
		sv.Nodes[0].Rect = geometry.Rect{X: 60, Y: 60, W: 180, H: 80}
		rep := geometry.ValidateView(sv)
		if !hasIssueKind(rep, geometry.IssueContainerEscape) {
			t.Fatalf("expected container_escape issue, got %+v", rep.Issues)
		}
	})

	t.Run("rejects container escape outside bounds", func(t *testing.T) {
		sv := baseView()
		sv.Nodes[0].Rect = geometry.Rect{X: 200, Y: 80, W: 180, H: 80}
		rep := geometry.ValidateView(sv)
		if !hasIssueKind(rep, geometry.IssueContainerEscape) {
			t.Fatalf("expected container_escape issue, got %+v", rep.Issues)
		}
	})

	t.Run("rejects orthogonal edge-through-box crossing", func(t *testing.T) {
		sv := baseView()
		// Route straight across Y=120 through blocker box (X=340..500, Y=80..160).
		sv.Edges[0].ExitX = 1.0
		sv.Edges[0].ExitY = 0.5
		sv.Edges[0].EntryX = 0.0
		sv.Edges[0].EntryY = 0.5
		sv.Edges[0].Waypoints = nil
		rep := geometry.ValidateView(sv)
		if !hasIssueKind(rep, geometry.IssueEdgeThroughBox) {
			t.Fatalf("expected edge_through_box issue, got %+v", rep.Issues)
		}
	})

	t.Run("rejects unsnapped coordinates", func(t *testing.T) {
		sv := baseView()
		sv.Nodes[1].Rect.X = 345
		rep := geometry.ValidateView(sv)
		if !hasIssueKind(rep, geometry.IssueUnsnapped) {
			t.Fatalf("expected unsnapped issue, got %+v", rep.Issues)
		}
	})

	t.Run("rejects legend overlap", func(t *testing.T) {
		sv := baseView()
		sv.LegendRect = &geometry.Rect{X: 340, Y: 80, W: 200, H: 80}
		rep := geometry.ValidateView(sv)
		if !hasIssueKind(rep, geometry.IssueLegendOverlap) {
			t.Fatalf("expected legend_overlap issue, got %+v", rep.Issues)
		}
	})

	t.Run("counts edge crossings", func(t *testing.T) {
		sv := baseView()
		sv.Nodes = append(sv.Nodes, geometry.PositionedNode{
			ID:    "metrics",
			Label: "Metrics",
			Plane: ir.PlaneObservability,
			Rect:  geometry.Rect{X: 340, Y: 220, W: 160, H: 80},
		})
		sv.Edges = append(sv.Edges, geometry.RoutedEdge{
			ID:     "e2",
			Source: "blocker",
			Target: "metrics",
			Kind:   ir.KindObserve,
			ExitX:  0.5,
			ExitY:  1.0,
			EntryX: 0.5,
			EntryY: 0.0,
			Waypoints: []geometry.Point{
				{X: 420, Y: 200},
				{X: 420, Y: 320}, // crosses e1 at Y=280 -> wait: metrics is at Y=220, so go through 220? Let's put metrics below 320!
			},
		})
		sv.Nodes[3].Rect = geometry.Rect{X: 340, Y: 320, W: 160, H: 60}
		sv.LegendRect = &geometry.Rect{X: 40, Y: 420, W: 300, H: 60}
		rep := geometry.ValidateView(sv)
		if !rep.Valid() {
			t.Fatalf("unexpected issues: %v", rep.Err())
		}
		if rep.EdgeCrossings != 1 {
			t.Fatalf("EdgeCrossings = %d, want 1", rep.EdgeCrossings)
		}
	})

	t.Run("sequence edges between lifelines do not count false U-turn crossings", func(t *testing.T) {
		sv := &geometry.SolvedView{
			Type:   ir.ViewSequence,
			Title:  "Sequence Crossing Check",
			Width:  800,
			Height: 400,
			Lifelines: []geometry.Lifeline{
				{
					NodeID:     "client",
					Label:      "Client",
					Plane:      ir.PlaneExternal,
					HeaderRect: geometry.Rect{X: 40, Y: 40, W: 160, H: 60},
					X:          120,
					TopY:       100,
					BottomY:    340,
				},
				{
					NodeID:     "gateway",
					Label:      "Gateway",
					Plane:      ir.PlaneEdge,
					HeaderRect: geometry.Rect{X: 320, Y: 40, W: 160, H: 60},
					X:          400,
					TopY:       100,
					BottomY:    340,
				},
			},
			Edges: []geometry.RoutedEdge{
				{
					ID:     "step_1",
					Source: "client",
					Target: "gateway",
					Kind:   ir.KindSync,
					ExitX:  0.5,
					ExitY:  0.4667,
					EntryX: 0.5,
					EntryY: 0.4667,
					Waypoints: []geometry.Point{
						{X: 120, Y: 180},
						{X: 400, Y: 180},
					},
					LabelPos: &geometry.Point{X: 260, Y: 170},
				},
				{
					ID:     "step_2",
					Source: "gateway",
					Target: "client",
					Kind:   ir.KindReturn,
					ExitX:  0.5,
					ExitY:  0.6667,
					EntryX: 0.5,
					EntryY: 0.6667,
					Waypoints: []geometry.Point{
						{X: 400, Y: 240},
						{X: 120, Y: 240},
					},
					LabelPos: &geometry.Point{X: 260, Y: 230},
				},
			},
		}
		rep := geometry.ValidateView(sv)
		if !rep.Valid() {
			t.Fatalf("expected valid sequence view, got: %v", rep.Err())
		}
		// Parallel horizontal steps at Y=180 and Y=240 must have 0 crossings (no U-loops back to HeaderRect.Bottom()).
		if rep.EdgeCrossings != 0 {
			t.Fatalf("EdgeCrossings = %d, want 0", rep.EdgeCrossings)
		}
	})
}
