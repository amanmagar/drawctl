package render_test

import (
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/layout"
	"github.com/amanmagar/drawctl/pkg/render"
)

func TestWriteDrawioSVG_ValidXMLContainersShapesPathsArrowsTextLegend(t *testing.T) {
	t.Parallel()

	doc := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "edge-gateway",
			Repo:   "github.com/acme/edge-gateway",
			Commit: "a1b2c3d4",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Runtime Architecture",
				Nodes: []ir.Node{
					{ID: "client", Label: "External Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "ingress", Label: "gRPC Ingress", Sublabel: "TLS termination", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/gateway"}},
					{ID: "worker", Label: "Dispatch Worker", Sublabel: "Async jobs", Role: "worker", Plane: ir.PlaneData, Provenance: []string{"internal/worker"}},
					{ID: "db", Label: "Postgres DB", Sublabel: "Primary state", Role: "database", Plane: ir.PlaneState, Provenance: []string{"deploy/db.yaml"}},
				},
				Edges: []ir.Edge{
					{ID: "e1", Source: "client", Target: "ingress", Label: "Call", Protocol: "grpc", Kind: ir.KindData},
					{ID: "e2", Source: "ingress", Target: "worker", Label: "Enqueue", Protocol: "nats", Kind: ir.KindAsync},
					{ID: "e3", Source: "worker", Target: "db", Label: "Persist", Protocol: "sql", Kind: ir.KindData},
				},
			},
		},
	}

	wb, err := layout.SolveWorkbook(doc, nil, layout.Options{})
	if err != nil {
		t.Fatalf("SolveWorkbook: %v", err)
	}

	opts := render.RenderOptions{
		Repo:   doc.Metadata.Repo,
		Commit: doc.Metadata.Commit,
	}
	svgBytes, err := render.WriteDrawioSVG(wb, opts)
	if err != nil {
		t.Fatalf("WriteDrawioSVG: %v", err)
	}

	var parsed any
	if err := xml.Unmarshal(svgBytes, &parsed); err != nil {
		t.Fatalf("invalid SVG XML: %v\n%s", err, string(svgBytes))
	}

	svgStr := string(svgBytes)
	required := []string{
		`<svg xmlns="http://www.w3.org/2000/svg"`,
		`content="`,
		`<defs>`,
		`<marker id="arrow-`,
		`marker-end="url(#arrow-`,
		`<ellipse `, // cylinder database shape
		`<tspan `,   // multi-line text labels
		`TLS termination`,
		`Legend`,
		`stroke-dasharray="`,
		`Runtime Architecture (containers)`,
	}
	for _, want := range required {
		if !strings.Contains(svgStr, want) {
			t.Fatalf("expected SVG output to contain %q\nSVG:\n%s", want, svgStr)
		}
	}

	// Embedded <mxfile> inside content attribute must decode to the exact same workbook as WriteDrawio.
	mxBytes, err := render.WriteDrawio(wb, opts)
	if err != nil {
		t.Fatalf("WriteDrawio: %v", err)
	}
	fromDrawio, err := render.DecodeDiagramBytes("arch.drawio", mxBytes)
	if err != nil {
		t.Fatalf("DecodeDiagramBytes(.drawio): %v", err)
	}
	fromSVG, err := render.DecodeDiagramBytes("arch.drawio.svg", svgBytes)
	if err != nil {
		t.Fatalf("DecodeDiagramBytes(.drawio.svg): %v", err)
	}
	if !reflect.DeepEqual(fromDrawio, fromSVG) {
		t.Fatalf("SVG embedded mxfile round-trip mismatch:\nfromDrawio: %+v\nfromSVG:    %+v", fromDrawio, fromSVG)
	}
}

func TestWriteDrawioSVG_MultiViewStackedPanelsAndSequence(t *testing.T) {
	t.Parallel()

	wb := &geometry.SolvedWorkbook{
		Metadata: ir.Metadata{
			Title:  "multi-view",
			Repo:   "github.com/acme/system",
			Commit: "deadbeef",
		},
		Views: []geometry.SolvedView{
			{
				Type:   ir.ViewContainers,
				Title:  "Containers View",
				Width:  500,
				Height: 320,
				Containers: []geometry.ContainerBox{
					{
						ID:         "zone_data",
						Label:      "Data Plane",
						Plane:      ir.PlaneData,
						Role:       "swimlane",
						Provenance: []string{"internal/worker"},
						Rect:       geometry.Rect{X: 40, Y: 40, W: 420, H: 220},
					},
				},
				Nodes: []geometry.PositionedNode{
					{
						ID:         "api",
						Label:      "API",
						Plane:      ir.PlaneData,
						Role:       "service",
						Parent:     "zone_data",
						Provenance: []string{"internal/api"},
						Rect:       geometry.Rect{X: 70, Y: 90, W: 140, H: 80},
					},
					{
						ID:         "worker",
						Label:      "Worker",
						Plane:      ir.PlaneData,
						Role:       "worker",
						Parent:     "zone_data",
						Provenance: []string{"internal/worker"},
						Rect:       geometry.Rect{X: 280, Y: 90, W: 140, H: 80},
					},
				},
				Edges: []geometry.RoutedEdge{
					{
						ID:        "e_api_worker",
						Source:    "api",
						Target:    "worker",
						Label:     "Dispatch",
						Protocol:  "grpc",
						Kind:      ir.KindAsync,
						Dashed:    true,
						ExitX:     1.0,
						ExitY:     0.5,
						EntryX:    0.0,
						EntryY:    0.5,
						Waypoints: []geometry.Point{{X: 240, Y: 130}, {X: 240, Y: 150}},
					},
				},
			},
			{
				Type:   ir.ViewSequence,
				Title:  "Request Lifecycle",
				Width:  560,
				Height: 360,
				PhaseBands: []geometry.PhaseBand{
					{Label: "Phase 1: Request Handling", Rect: geometry.Rect{X: 20, Y: 90, W: 520, H: 220}},
				},
				Lifelines: []geometry.Lifeline{
					{
						NodeID:     "client",
						Label:      "Client",
						Plane:      ir.PlaneExternal,
						Role:       "external",
						HeaderRect: geometry.Rect{X: 40, Y: 20, W: 120, H: 50},
						X:          100,
						TopY:       70,
						BottomY:    320,
					},
					{
						NodeID:     "server",
						Label:      "Gateway",
						Plane:      ir.PlaneEdge,
						Role:       "gateway",
						Provenance: []string{"cmd/gateway"},
						HeaderRect: geometry.Rect{X: 300, Y: 20, W: 120, H: 50},
						X:          360,
						TopY:       70,
						BottomY:    320,
					},
				},
				Activations: []geometry.ActivationBar{
					{NodeID: "server", Rect: geometry.Rect{X: 350, Y: 120, W: 20, H: 120}, StepStart: 1, StepEnd: 2},
				},
				Edges: []geometry.RoutedEdge{
					{
						ID:        "step_1",
						Source:    "client",
						Target:    "server",
						Label:     "POST /v1/jobs",
						Kind:      ir.KindSync,
						ExitX:     0.5,
						ExitY:     0.4,
						EntryX:    0.5,
						EntryY:    0.4,
						Waypoints: []geometry.Point{{X: 100, Y: 140}, {X: 360, Y: 140}},
					},
				},
			},
		},
	}

	svgBytes, err := render.WriteDrawioSVG(wb, render.RenderOptions{
		Repo:   wb.Metadata.Repo,
		Commit: wb.Metadata.Commit,
	})
	if err != nil {
		t.Fatalf("WriteDrawioSVG: %v", err)
	}

	var parsed any
	if err := xml.Unmarshal(svgBytes, &parsed); err != nil {
		t.Fatalf("invalid multi-view SVG XML: %v", err)
	}

	svgStr := string(svgBytes)
	for _, want := range []string{
		"Containers View",
		"Request Lifecycle (sequence)",
		"Phase 1: Request Handling",
		`<line x1="100" y1="70" x2="100" y2="320"`,
		` Q `, // rounded orthogonal corner from waypoints
	} {
		if !strings.Contains(svgStr, want) {
			t.Fatalf("expected multi-view SVG to contain %q\nSVG:\n%s", want, svgStr)
		}
	}

	decoded, err := render.DecodeDiagramBytes("multi.drawio.svg", svgBytes)
	if err != nil {
		t.Fatalf("DecodeDiagramBytes: %v", err)
	}
	if len(decoded.Diagrams) != 2 {
		t.Fatalf("len(Diagrams) = %d, want 2", len(decoded.Diagrams))
	}
}

func TestWriteDrawioSVGFromDecoded_StaleFadedAndRoundTrip(t *testing.T) {
	t.Parallel()

	dw := &render.DecodedWorkbook{
		Host: "drawctl",
		Diagrams: []render.DecodedDiagram{
			{
				ID:     "containers_1",
				Name:   "Reconciled Architecture",
				Width:  700,
				Height: 460,
				Cells: []render.DecodedCell{
					{
						ID:     "zone_1",
						Value:  "Edge Zone",
						Style:  "swimlane;startSize=30;rounded=1;fillColor=#dae8fc;strokeColor=#6c8ebf;",
						Parent: "1",
						Vertex: true,
						Geometry: &render.DecodedGeometry{
							X: 30, Y: 30, Width: 300, Height: 200,
						},
					},
					{
						ID:     "svc_active",
						Value:  "Gateway<br/>v2",
						Style:  "rounded=1;fillColor=#dae8fc;strokeColor=#6c8ebf;",
						Parent: "zone_1",
						Vertex: true,
						Geometry: &render.DecodedGeometry{
							X: 40, Y: 60, Width: 160, Height: 70,
						},
						DataAttrs: map[string]string{
							"data-model-id":     "svc_active",
							"data-provenance":   `["cmd/gateway"]`,
							"data-source-label": "Gateway\nv2",
						},
					},
					{
						ID:     "svc_stale",
						Value:  "Legacy Proxy",
						Style:  "rounded=1;dashed=1;opacity=40;fillColor=#f5f5f5;strokeColor=#999999;",
						Parent: "1",
						Vertex: true,
						Geometry: &render.DecodedGeometry{
							X: 420, Y: 90, Width: 160, Height: 70,
						},
						DataAttrs: map[string]string{
							"data-model-id": "svc_stale",
							"data-stale":    "true",
						},
					},
					{
						ID:     "edge_1",
						Value:  "Fallback",
						Style:  "edgeStyle=orthogonalEdgeStyle;rounded=1;dashed=1;strokeColor=#999999;opacity=40;",
						Parent: "1",
						Source: "svc_active",
						Target: "svc_stale",
						Edge:   true,
						Geometry: &render.DecodedGeometry{
							Relative: true,
						},
						Points: []geometry.Point{{X: 360, Y: 125}, {X: 360, Y: 145}},
						DataAttrs: map[string]string{
							"data-model-id": "edge_1",
						},
					},
				},
			},
		},
	}

	svgBytes, err := render.WriteDrawioSVGFromDecoded(dw)
	if err != nil {
		t.Fatalf("WriteDrawioSVGFromDecoded: %v", err)
	}

	var parsed any
	if err := xml.Unmarshal(svgBytes, &parsed); err != nil {
		t.Fatalf("invalid SVG XML from decoded: %v", err)
	}

	svgStr := string(svgBytes)
	for _, want := range []string{
		`opacity="0.40"`,
		`Edge Zone`,
		`Gateway`,
		`v2`,
		`Legacy Proxy`,
		`Fallback`,
		` Q `,
	} {
		if !strings.Contains(svgStr, want) {
			t.Fatalf("expected SVG from decoded to contain %q\nSVG:\n%s", want, svgStr)
		}
	}
}

func TestRenderToPrefix_EmitsBothDrawioAndSVG_AndZeroAbsolutePaths(t *testing.T) {
	t.Parallel()

	wb := &geometry.SolvedWorkbook{
		Metadata: ir.Metadata{
			Title:  "clean",
			Repo:   "github.com/acme/clean",
			Commit: "00112233",
		},
		Views: []geometry.SolvedView{
			{
				Type:   ir.ViewContainers,
				Title:  "Clean View",
				Width:  400,
				Height: 300,
				Nodes: []geometry.PositionedNode{
					{
						ID:         "svc",
						Label:      "Service",
						Plane:      ir.PlaneData,
						Role:       "service",
						Provenance: []string{"cmd/svc/main.go"},
						Rect:       geometry.Rect{X: 40, Y: 40, W: 160, H: 80},
					},
				},
			},
		},
	}

	tmpDir := t.TempDir()
	written, err := render.RenderToPrefix(wb, filepath.Join(tmpDir, "docs", "arch.drawio"), render.RenderOptions{})
	if err != nil {
		t.Fatalf("RenderToPrefix: %v", err)
	}
	if len(written) != 2 {
		t.Fatalf("written = %v, want 2 files (.drawio and .drawio.svg)", written)
	}

	svgPath := filepath.Join(tmpDir, "docs", "arch.drawio.svg")
	svgBytes, err := os.ReadFile(svgPath)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", svgPath, err)
	}

	svgStr := string(svgBytes)
	if strings.Contains(svgStr, tmpDir) || strings.Contains(svgStr, "/Users/") || strings.Contains(svgStr, "/tmp/") {
		t.Fatalf("SVG leaked local filesystem path:\n%s", svgStr)
	}

	// Reject absolute provenance path before emitting SVG.
	badWB := &geometry.SolvedWorkbook{
		Views: []geometry.SolvedView{
			{
				Type:   ir.ViewContainers,
				Title:  "Bad",
				Width:  400,
				Height: 300,
				Nodes: []geometry.PositionedNode{
					{
						ID:         "bad_node",
						Label:      "Bad",
						Plane:      ir.PlaneData,
						Provenance: []string{"/etc/passwd"},
						Rect:       geometry.Rect{X: 40, Y: 40, W: 160, H: 80},
					},
				},
			},
		},
	}
	if _, err := render.WriteDrawioSVG(badWB, render.RenderOptions{}); err == nil {
		t.Fatal("expected WriteDrawioSVG to reject absolute provenance path")
	}
}

func TestSequenceDiagram_NoUTurnPaths_SelfCall_And_DataRepoRoundTrip(t *testing.T) {
	t.Parallel()

	doc := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "order-sequence",
			Repo:   "github.com/acme/orders",
			Commit: "cafebabe",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewSequence,
				Title: "Order Lifecycle",
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "gateway", Label: "API Gateway", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/gateway"}},
					{ID: "orders", Label: "Order Service", Role: "service", Plane: ir.PlaneData, Provenance: []string{"internal/orders"}},
				},
				Steps: []ir.Step{
					{Order: 1, Phase: "Checkout", From: "client", To: "gateway", Label: "POST /orders", Protocol: "https", Kind: ir.KindSync},
					{Order: 2, Phase: "Checkout", From: "gateway", To: "gateway", Label: "Validate JWT", Kind: ir.KindSync},
					{Order: 3, Phase: "Checkout", From: "gateway", To: "orders", Label: "CreateOrder", Protocol: "grpc", Kind: ir.KindSync},
					{Order: 4, Phase: "Checkout", From: "orders", To: "client", Label: "201 Created", Kind: ir.KindReturn},
				},
			},
		},
	}

	wb, err := layout.SolveWorkbook(doc, nil, layout.Options{})
	if err != nil {
		t.Fatalf("SolveWorkbook: %v", err)
	}
	sv := wb.Views[0]

	opts := render.RenderOptions{
		Repo:   doc.Metadata.Repo,
		Commit: doc.Metadata.Commit,
	}
	mxBytes, err := render.WriteDrawio(wb, opts)
	if err != nil {
		t.Fatalf("WriteDrawio: %v", err)
	}
	svgBytes, err := render.WriteDrawioSVG(wb, opts)
	if err != nil {
		t.Fatalf("WriteDrawioSVG: %v", err)
	}

	// Verify .drawio XML has data-repo on lifelines and exitY/entryY in (0, 1) matching ps.y.
	mxStr := string(mxBytes)
	if !strings.Contains(mxStr, `data-repo="github.com/acme/orders"`) {
		t.Fatalf("expected data-repo attribute in sequence .drawio XML:\n%s", mxStr)
	}
	if strings.Contains(mxStr, "exitY=1;") || strings.Contains(mxStr, "entryY=1;") {
		t.Fatalf("sequence .drawio XML must not emit exitY=1 or entryY=1:\n%s", mxStr)
	}

	// Decode .drawio.svg and re-render via WriteDrawioSVGFromDecoded.
	decoded, err := render.DecodeDiagramBytes("sequence.drawio.svg", svgBytes)
	if err != nil {
		t.Fatalf("DecodeDiagramBytes: %v", err)
	}
	if decoded.Metadata.Repo != doc.Metadata.Repo {
		t.Fatalf("decoded.Metadata.Repo = %q, want %q", decoded.Metadata.Repo, doc.Metadata.Repo)
	}
	reRenderedSVG, err := render.WriteDrawioSVGFromDecoded(decoded)
	if err != nil {
		t.Fatalf("WriteDrawioSVGFromDecoded: %v", err)
	}

	// Verify .drawio XML exitY/entryY match the exact Y coordinate on the full umlLifeline height.
	llByID := make(map[string]geometry.Lifeline, len(sv.Lifelines))
	for _, ll := range sv.Lifelines {
		llByID[ll.NodeID] = ll
	}
	for _, cell := range decoded.Diagrams[0].Cells {
		if !cell.Edge {
			continue
		}
		var matchedEdge *geometry.RoutedEdge
		for i := range sv.Edges {
			if sv.Edges[i].ID == cell.ID {
				matchedEdge = &sv.Edges[i]
				break
			}
		}
		if matchedEdge == nil {
			t.Fatalf("decoded edge %q not found in solved edges", cell.ID)
		}
		if matchedEdge.ExitY <= 0 || matchedEdge.ExitY >= 1 || matchedEdge.EntryY <= 0 || matchedEdge.EntryY >= 1 {
			t.Fatalf("edge %q ports not strictly in (0,1): exitY=%v entryY=%v", cell.ID, matchedEdge.ExitY, matchedEdge.EntryY)
		}
		srcLL := llByID[matchedEdge.Source]
		dstLL := llByID[matchedEdge.Target]
		wantExitY := float64(matchedEdge.Waypoints[0].Y-srcLL.HeaderRect.Y) / float64(srcLL.BottomY-srcLL.HeaderRect.Y)
		wantEntryY := float64(matchedEdge.Waypoints[len(matchedEdge.Waypoints)-1].Y-dstLL.HeaderRect.Y) / float64(dstLL.BottomY-dstLL.HeaderRect.Y)
		if diff := matchedEdge.ExitY - wantExitY; diff < -0.0002 || diff > 0.0002 {
			t.Fatalf("edge %q ExitY=%v, want ~%v", cell.ID, matchedEdge.ExitY, wantExitY)
		}
		if diff := matchedEdge.EntryY - wantEntryY; diff < -0.0002 || diff > 0.0002 {
			t.Fatalf("edge %q EntryY=%v, want ~%v", cell.ID, matchedEdge.EntryY, wantEntryY)
		}

		// Also verify the emitted .drawio XML style string encodes exitY and entryY in (0, 1).
		for _, kv := range []struct {
			key  string
			want float64
		}{
			{"exitY=", wantExitY},
			{"entryY=", wantEntryY},
		} {
			idx := strings.Index(cell.Style, kv.key)
			if idx < 0 {
				t.Fatalf("edge %q style missing %s: %s", cell.ID, kv.key, cell.Style)
			}
			rest := cell.Style[idx+len(kv.key):]
			semi := strings.IndexByte(rest, ';')
			if semi >= 0 {
				rest = rest[:semi]
			}
			got, err := strconv.ParseFloat(rest, 64)
			if err != nil {
				t.Fatalf("parse %s on edge %q: %v", kv.key, cell.ID, err)
			}
			if got <= 0 || got >= 1 {
				t.Fatalf("edge %q style %s=%v not strictly in (0,1)", cell.ID, kv.key, got)
			}
			if diff := got - kv.want; diff < -0.0002 || diff > 0.0002 {
				t.Fatalf("edge %q style %s=%v, want ~%v", cell.ID, kv.key, got, kv.want)
			}
		}
	}

	// Verify both solved SVG and decoded-re-rendered SVG draw direct step paths (no U-loops to header bottom or lifeline bottom).
	headerBottom := sv.Lifelines[0].HeaderRect.Bottom()
	bottomY := sv.Lifelines[0].BottomY
	forbiddenHeaderMid := fmt.Sprintf(" %d ", headerBottom)
	forbiddenHeaderEnd := fmt.Sprintf(" %d\"", headerBottom)
	forbiddenBottomMid := fmt.Sprintf(" %d ", bottomY)
	forbiddenBottomEnd := fmt.Sprintf(" %d\"", bottomY)

	for _, tc := range []struct {
		name string
		svg  string
	}{
		{name: "WriteDrawioSVG", svg: string(svgBytes)},
		{name: "WriteDrawioSVGFromDecoded", svg: string(reRenderedSVG)},
	} {
		// Step 1: client(120) -> gateway(400) at Y=180
		if !strings.Contains(tc.svg, `<path d="M 120 180 L 400 180"`) {
			t.Fatalf("%s: expected direct horizontal path for step_1 (M 120 180 L 400 180), got:\n%s", tc.name, tc.svg)
		}
		// Step 2: self-call on gateway(400) at [240, 280]
		if !strings.Contains(tc.svg, `<path d="M 400 240 L 452 240 Q 460 240 460 248 L 460 272 Q 460 280 452 280 L 400 280"`) {
			t.Fatalf("%s: expected clean self-call loop path at [240, 280], got:\n%s", tc.name, tc.svg)
		}
		// Step 3: gateway(400) -> orders(680) at Y=330
		if !strings.Contains(tc.svg, `<path d="M 400 330 L 680 330"`) {
			t.Fatalf("%s: expected direct horizontal path for step_3 (M 400 330 L 680 330), got:\n%s", tc.name, tc.svg)
		}
		// Step 4: orders(680) -> client(120) at Y=390
		if !strings.Contains(tc.svg, `<path d="M 680 390 L 120 390"`) {
			t.Fatalf("%s: expected direct horizontal path for step_4 (M 680 390 L 120 390), got:\n%s", tc.name, tc.svg)
		}

		// Ensure no <path d="..."> references HeaderRect.Bottom() (100) or Lifeline.BottomY.
		for _, line := range strings.Split(tc.svg, "\n") {
			if !strings.Contains(line, "<path d=") || !strings.Contains(line, "marker-end=") {
				continue
			}
			if strings.Contains(line, forbiddenHeaderMid) || strings.Contains(line, forbiddenHeaderEnd) {
				t.Fatalf("%s: step path U-turned to header bottom (%d): %s", tc.name, headerBottom, line)
			}
			if strings.Contains(line, forbiddenBottomMid) || strings.Contains(line, forbiddenBottomEnd) {
				t.Fatalf("%s: step path U-turned to lifeline bottom (%d): %s", tc.name, bottomY, line)
			}
		}
	}
}
