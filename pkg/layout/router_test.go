package layout_test

import (
	"testing"

	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/layout"
)

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func edgePolyline(e geometry.RoutedEdge, rects map[string]geometry.Rect) []geometry.Point {
	src := rects[e.Source]
	dst := rects[e.Target]
	pts := []geometry.Point{src.PortPoint(e.ExitX, e.ExitY)}
	pts = append(pts, e.Waypoints...)
	pts = append(pts, dst.PortPoint(e.EntryX, e.EntryY))
	return pts
}

func assertPerpendicularStubs(t *testing.T, e geometry.RoutedEdge, pa layout.PortAssignment, rects map[string]geometry.Rect, minStub int) {
	t.Helper()
	poly := edgePolyline(e, rects)
	if len(poly) < 2 {
		t.Fatalf("edge %q has fewer than 2 polyline points", e.ID)
	}
	p0, p1 := poly[0], poly[1]
	dx0, dy0 := p1.X-p0.X, p1.Y-p0.Y
	switch pa.ExitSide {
	case layout.SideBottom:
		if dx0 != 0 || dy0 < minStub {
			t.Fatalf("edge %q exit SideBottom stub invalid: %+v -> %+v (want dx=0, dy>=%d)", e.ID, p0, p1, minStub)
		}
	case layout.SideTop:
		if dx0 != 0 || dy0 > -minStub {
			t.Fatalf("edge %q exit SideTop stub invalid: %+v -> %+v (want dx=0, dy<=-%d)", e.ID, p0, p1, minStub)
		}
	case layout.SideRight:
		if dy0 != 0 || dx0 < minStub {
			t.Fatalf("edge %q exit SideRight stub invalid: %+v -> %+v (want dy=0, dx>=%d)", e.ID, p0, p1, minStub)
		}
	case layout.SideLeft:
		if dy0 != 0 || dx0 > -minStub {
			t.Fatalf("edge %q exit SideLeft stub invalid: %+v -> %+v (want dy=0, dx<=-%d)", e.ID, p0, p1, minStub)
		}
	}

	pn1, pn := poly[len(poly)-2], poly[len(poly)-1]
	dxN, dyN := pn.X-pn1.X, pn.Y-pn1.Y
	switch pa.EntrySide {
	case layout.SideTop:
		if dxN != 0 || dyN < minStub {
			t.Fatalf("edge %q entry SideTop stub invalid: %+v -> %+v (want dx=0, dy>=%d)", e.ID, pn1, pn, minStub)
		}
	case layout.SideBottom:
		if dxN != 0 || dyN > -minStub {
			t.Fatalf("edge %q entry SideBottom stub invalid: %+v -> %+v (want dx=0, dy<=-%d)", e.ID, pn1, pn, minStub)
		}
	case layout.SideLeft:
		if dyN != 0 || dxN < minStub {
			t.Fatalf("edge %q entry SideLeft stub invalid: %+v -> %+v (want dy=0, dx>=%d)", e.ID, pn1, pn, minStub)
		}
	case layout.SideRight:
		if dyN != 0 || dxN > -minStub {
			t.Fatalf("edge %q entry SideRight stub invalid: %+v -> %+v (want dy=0, dx<=-%d)", e.ID, pn1, pn, minStub)
		}
	}
}

func TestRouter_PerpendicularStubsOnOffsetParallelSides(t *testing.T) {
	// Vertically separated rows with horizontal offset (abs(dx) > abs(dy) at centers),
	// plus horizontally separated side-by-side boxes with vertical offset.
	rects := map[string]geometry.Rect{
		"a": {X: 40, Y: 40, W: 220, H: 80},
		"b": {X: 280, Y: 220, W: 220, H: 80},
		"c": {X: 40, Y: 400, W: 180, H: 80},
		"d": {X: 340, Y: 440, W: 180, H: 80},
	}
	edges := []ir.Edge{
		{ID: "e_ab", Source: "a", Target: "b", Label: "Cross Tier", Protocol: "grpc", Kind: ir.KindData},
		{ID: "e_ab2", Source: "a", Target: "b", Label: "Control Sync", Kind: ir.KindControl},
		{ID: "e_cd", Source: "c", Target: "d", Label: "Side Call", Protocol: "http", Kind: ir.KindAsync},
	}

	ports := layout.DistributePorts(edges, rects)
	if ports["e_ab"].ExitSide != layout.SideBottom || ports["e_ab"].EntrySide != layout.SideTop {
		t.Fatalf("expected e_ab to choose Bottom->Top across vertically separated rows, got %+v", ports["e_ab"])
	}
	if ports["e_cd"].ExitSide != layout.SideRight || ports["e_cd"].EntrySide != layout.SideLeft {
		t.Fatalf("expected e_cd to choose Right->Left across horizontally separated boxes, got %+v", ports["e_cd"])
	}

	routed := layout.RouteOrthogonalCorridors(edges, rects, nil)
	for _, re := range routed {
		pa := ports[re.ID]
		assertPerpendicularStubs(t, re, pa, rects, 20)
		// Ensure all waypoints and label pos are snapped.
		for _, wp := range re.Waypoints {
			if !geometry.IsSnapped(wp.X) || !geometry.IsSnapped(wp.Y) {
				t.Fatalf("edge %q waypoint %+v is unsnapped", re.ID, wp)
			}
		}
		if re.LabelPos != nil && (!geometry.IsSnapped(re.LabelPos.X) || !geometry.IsSnapped(re.LabelPos.Y)) {
			t.Fatalf("edge %q label_pos %+v is unsnapped", re.ID, *re.LabelPos)
		}
	}
}

func TestRouter_LabelPosAvoidsContainerHeadersAndNodes(t *testing.T) {
	containers := []geometry.ContainerBox{
		{ID: "zone_top", Label: "Top Zone", Rect: geometry.Rect{X: 100, Y: 40, W: 300, H: 160}},
		{ID: "zone_bot", Label: "Bottom Zone", Rect: geometry.Rect{X: 100, Y: 300, W: 300, H: 160}},
	}
	nodes := []geometry.PositionedNode{
		{ID: "n_top", Label: "Top Svc", Parent: "zone_top", Rect: geometry.Rect{X: 160, Y: 90, W: 180, H: 80}},
		{ID: "n_bot", Label: "Bot Svc", Parent: "zone_bot", Rect: geometry.Rect{X: 160, Y: 350, W: 180, H: 80}},
	}
	edges := []ir.Edge{
		{ID: "e_down", Source: "n_top", Target: "n_bot", Label: "Forward Request", Protocol: "grpc", Kind: ir.KindData},
	}

	routed := layout.RouteOrthogonalCorridorsWithParents(edges, nodes, containers)
	if len(routed) != 1 || routed[0].LabelPos == nil {
		t.Fatalf("expected routed edge with LabelPos, got %+v", routed)
	}
	lp := *routed[0].LabelPos
	if !geometry.IsSnapped(lp.X) || !geometry.IsSnapped(lp.Y) {
		t.Fatalf("LabelPos %+v is unsnapped", lp)
	}
	// Check that LabelPos avoids the 36px header bar of zone_bot and both node boxes.
	pillW := 180
	pillH := 24
	lr := geometry.Rect{X: lp.X - pillW/2, Y: lp.Y - pillH/2, W: pillW, H: pillH}
	for _, n := range nodes {
		if lr.Overlaps(n.Rect) {
			t.Fatalf("label rect %+v overlaps node %q %+v", lr, n.ID, n.Rect)
		}
	}
	for _, c := range containers {
		hdr := geometry.Rect{X: c.Rect.X, Y: c.Rect.Y, W: c.Rect.W, H: 36}
		if lr.Overlaps(hdr) {
			t.Fatalf("label rect %+v overlaps container header %q %+v", lr, c.ID, hdr)
		}
	}
	if abs(lp.X-250) > 10 {
		t.Fatalf("expected label centered on vertical corridor x=250, got %+v", lp)
	}
}

func TestBuildLegendItems_HumanizesRolesAndAcronyms(t *testing.T) {
	nodes := []ir.Node{
		{ID: "a", Label: "Secrets", Role: "secret_store", Plane: ir.PlaneState},
		{ID: "b", Label: "VPC", Role: "vpc", Plane: ir.PlaneData},
		{ID: "c", Label: "Identity", Role: "idp", Plane: ir.PlaneControl},
		{ID: "d", Label: "Key", Role: "kms", Plane: ir.PlaneState},
	}
	items := layout.BuildLegendItems(nodes)
	got := make(map[string]string, len(items))
	for _, it := range items {
		got[it.Role] = it.Label
	}
	want := map[string]string{
		"secret_store": "Secret Store",
		"vpc":          "VPC",
		"idp":          "IdP",
		"kms":          "KMS",
	}
	for role, label := range want {
		if got[role] != label {
			t.Fatalf("legend label for %q = %q, want %q", role, got[role], label)
		}
	}
}
