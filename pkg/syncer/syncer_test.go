package syncer_test

import (
	"bytes"
	"compress/flate"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/amanmagar/drawctl/internal/cli"
	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/layout"
	"github.com/amanmagar/drawctl/pkg/render"
	"github.com/amanmagar/drawctl/pkg/syncer"
)

func baseIR() *ir.DiagramIR {
	return &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "Payments",
			Repo:   "github.com/acme/payments",
			Commit: "1111aaaa",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Containers",
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "gw", Label: "Gateway", Sublabel: "HTTP/gRPC", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/gw"}},
					{ID: "worker", Label: "Worker", Sublabel: "Queue", Role: "worker", Plane: ir.PlaneData, Provenance: []string{"internal/worker"}},
					{ID: "db", Label: "Postgres", Role: "database", Plane: ir.PlaneState, Provenance: []string{"deploy/db.yaml"}},
				},
				Edges: []ir.Edge{
					{ID: "e1", Source: "client", Target: "gw", Label: "HTTPS", Protocol: "https", Kind: ir.KindData},
					{ID: "e2", Source: "gw", Target: "worker", Label: "Dispatch", Kind: ir.KindAsync},
					{ID: "e3", Source: "worker", Target: "db", Label: "SQL", Protocol: "sql", Kind: ir.KindData},
				},
			},
		},
	}
}

func updatedIR() *ir.DiagramIR {
	return &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "Payments",
			Repo:   "github.com/acme/payments",
			Commit: "2222bbbb",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Containers",
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "gw", Label: "API Gateway v2", Sublabel: "HTTP/2", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/gw/main.go", "internal/proxy"}},
					{ID: "worker", Label: "Stream Worker", Sublabel: "Kafka", Role: "worker", Plane: ir.PlaneData, Provenance: []string{"internal/worker/consumer.go"}},
					{ID: "cache", Label: "Redis Cache", Role: "cache", Plane: ir.PlaneState, Provenance: []string{"internal/cache"}},
					{ID: "metrics", Label: "Prometheus", Role: "metrics", Plane: ir.PlaneObservability, Provenance: []string{"deploy/prom.yaml"}},
				},
				Edges: []ir.Edge{
					{ID: "e1", Source: "client", Target: "gw", Label: "HTTPS", Protocol: "https", Kind: ir.KindData},
					{ID: "e2", Source: "gw", Target: "worker", Label: "Dispatch", Kind: ir.KindAsync},
					{ID: "e_cache", Source: "worker", Target: "cache", Label: "Get/Set", Protocol: "redis", Kind: ir.KindData},
					{ID: "e_obs", Source: "worker", Target: "metrics", Label: "Scrape", Protocol: "http", Kind: ir.KindObserve},
				},
			},
		},
	}
}

func compressDrawioDesktopDiagram(t *testing.T, mxGraphModelXML string) string {
	t.Helper()
	escaped := strings.ReplaceAll(url.QueryEscape(mxGraphModelXML), "+", "%20")
	var compressed bytes.Buffer
	fw, err := flate.NewWriter(&compressed, flate.DefaultCompression)
	if err != nil {
		t.Fatalf("flate.NewWriter: %v", err)
	}
	if _, err := fw.Write([]byte(escaped)); err != nil {
		t.Fatalf("flate.Write: %v", err)
	}
	if err := fw.Close(); err != nil {
		t.Fatalf("flate.Close: %v", err)
	}
	return base64.StdEncoding.EncodeToString(compressed.Bytes())
}

func buildMutatedDrawio(t *testing.T, compressed bool) []byte {
	t.Helper()
	wb, err := layout.SolveWorkbook(baseIR(), nil, layout.Options{})
	if err != nil {
		t.Fatalf("SolveWorkbook: %v", err)
	}
	raw, err := render.WriteDrawio(wb, render.RenderOptions{
		Repo:   "github.com/acme/payments",
		Commit: "1111aaaa",
	})
	if err != nil {
		t.Fatalf("WriteDrawio: %v", err)
	}
	dw, err := render.DecodeDiagramBytes("base.drawio", raw)
	if err != nil {
		t.Fatalf("DecodeDiagramBytes: %v", err)
	}

	// Mutate geometry, waypoints, custom styles, and manual label on gw.
	for i := range dw.Diagrams[0].Cells {
		c := &dw.Diagrams[0].Cells[i]
		switch c.ID {
		case "gw":
			c.Geometry = &render.DecodedGeometry{X: 50, Y: 50, Width: 210, Height: 90}
			c.Style = "rounded=1;whiteSpace=wrap;html=1;fillColor=#ff00ff;strokeColor=#00ff00;strokeWidth=3;"
			c.Value = "Edge Gateway (Manual Title)"
		case "e1":
			c.Points = []geometry.Point{{X: 420, Y: 140}, {X: 420, Y: 200}}
			c.Style = "edgeStyle=orthogonalEdgeStyle;rounded=0;html=1;strokeColor=#123456;strokeWidth=2;"
		}
	}

	mutatedXML, err := render.WriteDrawioFromDecoded(dw)
	if err != nil {
		t.Fatalf("WriteDrawioFromDecoded: %v", err)
	}
	if !compressed {
		return mutatedXML
	}

	type rawDiag struct {
		ID    string `xml:"id,attr"`
		Name  string `xml:"name,attr"`
		Inner string `xml:",innerxml"`
	}
	type rawFile struct {
		Host     string    `xml:"host,attr"`
		Diagrams []rawDiag `xml:"diagram"`
	}
	var parsed rawFile
	if err := xml.Unmarshal(mutatedXML, &parsed); err != nil {
		t.Fatalf("xml.Unmarshal: %v", err)
	}
	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	fmt.Fprintf(&buf, `<mxfile host="Electron" version="24.7.17">`+"\n")
	for _, d := range parsed.Diagrams {
		payload := compressDrawioDesktopDiagram(t, strings.TrimSpace(d.Inner))
		fmt.Fprintf(&buf, `  <diagram id="%s" name="%s">%s</diagram>`+"\n", d.ID, d.Name, payload)
	}
	buf.WriteString("</mxfile>\n")
	return buf.Bytes()
}

func indexCells(diag render.DecodedDiagram) map[string]render.DecodedCell {
	m := make(map[string]render.DecodedCell, len(diag.Cells))
	for _, c := range diag.Cells {
		m[c.ID] = c
	}
	return m
}

func absRectsOfDiagram(diag render.DecodedDiagram) map[string]geometry.Rect {
	byID := indexCells(diag)
	var resolve func(id string, depth int) (int, int)
	resolve = func(id string, depth int) (int, int) {
		if id == "" || id == "0" || id == "1" || depth > 16 {
			return 0, 0
		}
		c, ok := byID[id]
		if !ok || c.Geometry == nil || c.Geometry.Relative {
			return 0, 0
		}
		px, py := resolve(c.Parent, depth+1)
		return px + int(c.Geometry.X), py + int(c.Geometry.Y)
	}

	out := make(map[string]geometry.Rect)
	for _, c := range diag.Cells {
		if !c.Vertex || c.Geometry == nil || c.Geometry.Relative || c.ID == "0" || c.ID == "1" {
			continue
		}
		ax, ay := resolve(c.ID, 0)
		out[c.ID] = geometry.Rect{
			X: ax,
			Y: ay,
			W: int(c.Geometry.Width),
			H: int(c.Geometry.Height),
		}
	}
	return out
}

func TestSync_PreservesMutationsConflictsStaleAndStagingAcrossCompressedAndSVG(t *testing.T) {
	t.Parallel()

	rawUncompressed := buildMutatedDrawio(t, false)
	rawCompressed := buildMutatedDrawio(t, true)

	// Also wrap compressed XML inside an SVG <svg content="..."> like Draw.io Desktop SVG exports.
	var esc bytes.Buffer
	_ = xml.EscapeText(&esc, bytes.TrimSpace(rawCompressed))
	rawSVG := []byte(fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100" content="%s"></svg>`, esc.String()))

	for _, tc := range []struct {
		name string
		data []byte
	}{
		{name: "uncompressed.drawio", data: rawUncompressed},
		{name: "compressed.drawio", data: rawCompressed},
		{name: "compressed.drawio.svg", data: rawSVG},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			res, err := syncer.SyncBytes(tc.name, tc.data, updatedIR(), syncer.Options{Prune: false})
			if err != nil {
				t.Fatalf("SyncBytes(%s): %v", tc.name, err)
			}

			if len(res.Workbook.Diagrams) != 1 {
				t.Fatalf("len(Diagrams) = %d, want 1", len(res.Workbook.Diagrams))
			}
			diag := res.Workbook.Diagrams[0]
			cells := indexCells(diag)

			// 1. Matched node with manual label + mutated geometry + custom style.
			gw, ok := cells["gw"]
			if !ok {
				t.Fatal("missing gw cell")
			}
			if gw.Geometry == nil || gw.Geometry.X != 50 || gw.Geometry.Y != 50 || gw.Geometry.Width != 210 || gw.Geometry.Height != 90 {
				t.Fatalf("gw geometry mutated: %+v", gw.Geometry)
			}
			if !strings.Contains(gw.Style, "fillColor=#ff00ff") || !strings.Contains(gw.Style, "strokeWidth=3") {
				t.Fatalf("gw custom style lost: %q", gw.Style)
			}
			if gw.Value != "Edge Gateway (Manual Title)" {
				t.Fatalf("gw manual label clobbered: got %q", gw.Value)
			}
			if gw.DataAttrs["data-source-label"] != "API Gateway v2\nHTTP/2" {
				t.Fatalf("gw data-source-label = %q, want updated IR label", gw.DataAttrs["data-source-label"])
			}
			if gw.DataAttrs["data-provenance"] != `["cmd/gw/main.go","internal/proxy"]` {
				t.Fatalf("gw data-provenance = %q", gw.DataAttrs["data-provenance"])
			}
			if gw.DataAttrs["data-commit"] != "2222bbbb" {
				t.Fatalf("gw data-commit = %q, want 2222bbbb", gw.DataAttrs["data-commit"])
			}

			// Structured conflict reported for gw.
			if len(res.Conflicts) != 1 {
				t.Fatalf("len(Conflicts) = %d, want 1: %+v", len(res.Conflicts), res.Conflicts)
			}
			c0 := res.Conflicts[0]
			if c0.ElementID != "gw" || c0.ManualLabel != "Edge Gateway (Manual Title)" ||
				c0.SourceLabel != "Gateway\nHTTP/gRPC" || c0.NewLabel != "API Gateway v2\nHTTP/2" {
				t.Fatalf("unexpected conflict: %+v", c0)
			}

			// 2. Unedited node label updates cleanly without conflict.
			worker, ok := cells["worker"]
			if !ok {
				t.Fatal("missing worker cell")
			}
			if worker.Value != "Stream Worker\nKafka" {
				t.Fatalf("worker Value = %q, want Stream Worker\\nKafka", worker.Value)
			}
			if worker.DataAttrs["data-source-label"] != "Stream Worker\nKafka" {
				t.Fatalf("worker data-source-label = %q", worker.DataAttrs["data-source-label"])
			}

			// 3. Matched edge keeps manual waypoints & custom style.
			e1, ok := cells["e1"]
			if !ok {
				t.Fatal("missing e1 cell")
			}
			wantPts := []geometry.Point{{X: 420, Y: 140}, {X: 420, Y: 200}}
			if !reflect.DeepEqual(e1.Points, wantPts) {
				t.Fatalf("e1 Points = %+v, want %+v", e1.Points, wantPts)
			}
			if !strings.Contains(e1.Style, "strokeColor=#123456") || !strings.Contains(e1.Style, "strokeWidth=2") {
				t.Fatalf("e1 custom style lost: %q", e1.Style)
			}

			// 4. Removed elements retained and marked stale when Prune: false.
			db, ok := cells["db"]
			if !ok {
				t.Fatal("expected removed db node to be retained as stale")
			}
			if db.DataAttrs["data-stale"] != "true" {
				t.Fatalf("db data-stale = %q, want true", db.DataAttrs["data-stale"])
			}
			if !strings.Contains(db.Style, "opacity=40") || !strings.Contains(db.Style, "dashed=1") || !strings.Contains(db.Style, "strokeColor=#999999") {
				t.Fatalf("db stale style missing expected props: %q", db.Style)
			}
			e3, ok := cells["e3"]
			if !ok || e3.DataAttrs["data-stale"] != "true" {
				t.Fatalf("expected removed edge e3 retained as stale, got %+v", e3)
			}

			// 5. Added nodes & edges placed cleanly, snapped to 10, non-overlapping.
			for _, addedID := range []string{"cache", "metrics"} {
				cell, exists := cells[addedID]
				if !exists {
					t.Fatalf("missing added node %q", addedID)
				}
				if cell.Geometry == nil || !geometry.IsSnapped(int(cell.Geometry.X)) || !geometry.IsSnapped(int(cell.Geometry.Y)) {
					t.Fatalf("added node %q not grid-snapped: %+v", addedID, cell.Geometry)
				}
			}
			if _, ok := cells["e_cache"]; !ok {
				t.Fatal("missing added edge e_cache")
			}
			if _, ok := cells["e_obs"]; !ok {
				t.Fatal("missing added edge e_obs")
			}

			// Verify zero sibling bounding-box overlaps on all leaf nodes + legend.
			absRects := absRectsOfDiagram(diag)
			var leafIDs []string
			for _, c := range diag.Cells {
				if !c.Vertex || c.ID == "0" || c.ID == "1" || strings.HasPrefix(c.ID, "legend_item_") {
					continue
				}
				if strings.Contains(c.Style, "swimlane") {
					continue
				}
				leafIDs = append(leafIDs, c.ID)
			}
			for i := 0; i < len(leafIDs); i++ {
				for j := i + 1; j < len(leafIDs); j++ {
					ri := absRects[leafIDs[i]]
					rj := absRects[leafIDs[j]]
					if ri.Overlaps(rj) {
						t.Fatalf("overlap between %q %+v and %q %+v", leafIDs[i], ri, leafIDs[j], rj)
					}
				}
			}

			// Verify RenderDecodedToPrefix emits both .drawio and .drawio.svg cleanly.
			outDir := t.TempDir()
			prefix := filepath.Join(outDir, "synced")
			written, err := render.RenderDecodedToPrefix(res.Workbook, prefix)
			if err != nil {
				t.Fatalf("RenderDecodedToPrefix: %v", err)
			}
			if len(written) < 2 {
				t.Fatalf("expected >= 2 rendered files, got %v", written)
			}
			for _, p := range written {
				if _, err := render.ReadDiagramFile(p); err != nil {
					t.Fatalf("ReadDiagramFile(%s): %v", p, err)
				}
			}
		})
	}
}

func TestSync_PruneDeletesRemovedAndUnstalesRestored(t *testing.T) {
	t.Parallel()

	raw := buildMutatedDrawio(t, false)
	// Step 1: sync without prune -> db becomes stale.
	resStale, err := syncer.SyncBytes("arch.drawio", raw, updatedIR(), syncer.Options{Prune: false})
	if err != nil {
		t.Fatalf("SyncBytes stale: %v", err)
	}
	if _, ok := indexCells(resStale.Workbook.Diagrams[0])["db"]; !ok {
		t.Fatal("expected db retained as stale")
	}

	// Step 2: restore db in IR and sync again -> db is un-staled!
	restoredIR := updatedIR()
	restoredIR.Views[0].Nodes = append(restoredIR.Views[0].Nodes, ir.Node{
		ID: "db", Label: "Postgres 16", Role: "database", Plane: ir.PlaneState, Provenance: []string{"deploy/db.yaml"},
	})
	resUnstaled, err := syncer.Sync(resStale.Workbook, restoredIR, syncer.Options{Prune: false})
	if err != nil {
		t.Fatalf("Sync restore: %v", err)
	}
	dbRestored := indexCells(resUnstaled.Workbook.Diagrams[0])["db"]
	if dbRestored.DataAttrs["data-stale"] != "" {
		t.Fatalf("expected data-stale cleared on restored node, got %q", dbRestored.DataAttrs["data-stale"])
	}
	if strings.Contains(dbRestored.Style, "opacity=40") {
		t.Fatalf("expected opacity=40 removed from restored style: %q", dbRestored.Style)
	}

	// Step 3: sync with Prune: true against updatedIR -> db and e3 are deleted.
	resPruned, err := syncer.Sync(resStale.Workbook, updatedIR(), syncer.Options{Prune: true})
	if err != nil {
		t.Fatalf("Sync prune: %v", err)
	}
	cells := indexCells(resPruned.Workbook.Diagrams[0])
	if _, ok := cells["db"]; ok {
		t.Fatal("expected db to be pruned")
	}
	if _, ok := cells["e3"]; ok {
		t.Fatal("expected e3 to be pruned")
	}
	if len(resPruned.Pruned) == 0 {
		t.Fatal("expected Pruned list to be non-empty")
	}
}

func TestSync_AddedChildInsideExistingContainerAndDesktopModelID(t *testing.T) {
	t.Parallel()

	// Hand-crafted Draw.io Desktop diagram where Draw.io cell ID ("cell_vpc") differs
	// from semantic data-model-id ("vpc_main").
	modelXML := `<mxGraphModel dx="1422" dy="762" grid="1" gridSize="10" page="1" pageScale="1" pageWidth="900" pageHeight="600">
  <root>
    <mxCell id="0"/>
    <mxCell id="1" parent="0"/>
    <UserObject id="cell_vpc" label="Main VPC" data-model-id="vpc_main" data-plane="data" data-role="vpc" data-provenance="[&quot;infra/vpc.tf&quot;]" data-source-label="Main VPC">
      <mxCell style="swimlane;startSize=30;rounded=1;fillColor=#d5e8d4;strokeColor=#82b366;" vertex="1" parent="1">
        <mxGeometry x="60" y="60" width="260" height="160" as="geometry"/>
      </mxCell>
    </UserObject>
    <object id="cell_api" label="API" data-model-id="api_srv" data-plane="data" data-role="service" data-provenance="[&quot;cmd/api&quot;]" data-source-label="API">
      <mxCell style="rounded=1;whiteSpace=wrap;html=1;fillColor=#dae8fc;" vertex="1" parent="cell_vpc">
        <mxGeometry x="30" y="40" width="180" height="80" as="geometry"/>
      </mxCell>
    </object>
  </root>
</mxGraphModel>`

	fileData := []byte(fmt.Sprintf(
		"<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<mxfile host=\"Electron\">\n  <diagram id=\"deployment_1\" name=\"Deploy\">%s</diagram>\n</mxfile>\n",
		compressDrawioDesktopDiagram(t, modelXML),
	))

	nextIR := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Repo:   "github.com/acme/infra",
			Commit: "9999ffff",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewDeployment,
				Title: "Deploy",
				Nodes: []ir.Node{
					{ID: "vpc_main", Label: "Main VPC", Role: "vpc", Plane: ir.PlaneData, Provenance: []string{"infra/vpc.tf"}},
					{ID: "api_srv", Label: "API", Role: "service", Plane: ir.PlaneData, Parent: "vpc_main", Provenance: []string{"cmd/api"}},
					{ID: "worker_srv", Label: "Worker", Role: "worker", Plane: ir.PlaneData, Parent: "vpc_main", Provenance: []string{"cmd/worker"}},
				},
				Edges: []ir.Edge{
					{ID: "e_rpc", Source: "api_srv", Target: "worker_srv", Label: "gRPC", Protocol: "grpc", Kind: ir.KindSync},
				},
			},
		},
	}

	res, err := syncer.SyncBytes("desktop.drawio", fileData, nextIR, syncer.Options{})
	if err != nil {
		t.Fatalf("SyncBytes: %v", err)
	}

	diag := res.Workbook.Diagrams[0]
	cells := indexCells(diag)
	absRects := absRectsOfDiagram(diag)

	// Existing cell IDs preserved.
	if _, ok := cells["cell_vpc"]; !ok {
		t.Fatal("expected cell_vpc to retain its Draw.io ID")
	}
	if _, ok := cells["cell_api"]; !ok {
		t.Fatal("expected cell_api to retain its Draw.io ID")
	}

	worker := cells["worker_srv"]
	if worker.Parent != "cell_vpc" {
		t.Fatalf("worker_srv Parent = %q, want cell_vpc", worker.Parent)
	}
	vpcRect := absRects["cell_vpc"]
	apiRect := absRects["cell_api"]
	workerRect := absRects["worker_srv"]
	if apiRect.Overlaps(workerRect) {
		t.Fatalf("api_srv %+v overlaps worker_srv %+v", apiRect, workerRect)
	}
	if !vpcRect.ContainsWithPadding(workerRect, 30, 10, 10) {
		t.Fatalf("vpc %+v does not enclose worker_srv %+v", vpcRect, workerRect)
	}

	edge := cells["e_rpc"]
	if edge.Source != "cell_api" || edge.Target != "worker_srv" {
		t.Fatalf("e_rpc endpoints = (%q, %q), want (cell_api, worker_srv)", edge.Source, edge.Target)
	}
}

func TestSync_SequenceViewPreservesAndExtends(t *testing.T) {
	t.Parallel()

	seqV1 := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Repo:   "github.com/acme/seq",
			Commit: "seq1",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewSequence,
				Title: "Request Flow",
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "api", Label: "API", Role: "service", Plane: ir.PlaneEdge, Provenance: []string{"cmd/api"}},
				},
				Steps: []ir.Step{
					{Order: 1, Phase: "Ingress", From: "client", To: "api", Label: "POST /pay", Protocol: "https", Kind: ir.KindSync},
				},
			},
		},
	}

	wb, err := layout.SolveWorkbook(seqV1, nil, layout.Options{})
	if err != nil {
		t.Fatalf("SolveWorkbook: %v", err)
	}
	raw, err := render.WriteDrawio(wb, render.RenderOptions{Repo: "github.com/acme/seq", Commit: "seq1"})
	if err != nil {
		t.Fatalf("WriteDrawio: %v", err)
	}

	seqV2 := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Repo:   "github.com/acme/seq",
			Commit: "seq2",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewSequence,
				Title: "Request Flow",
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "api", Label: "API", Role: "service", Plane: ir.PlaneEdge, Provenance: []string{"cmd/api"}},
					{ID: "ledger", Label: "Ledger", Role: "database", Plane: ir.PlaneState, Provenance: []string{"internal/ledger"}},
				},
				Steps: []ir.Step{
					{Order: 1, Phase: "Ingress", From: "client", To: "api", Label: "POST /pay", Protocol: "https", Kind: ir.KindSync},
					{Order: 2, Phase: "Persist", From: "api", To: "ledger", Label: "Insert", Protocol: "sql", Kind: ir.KindSync},
				},
			},
		},
	}

	res, err := syncer.SyncBytes("seq.drawio", raw, seqV2, syncer.Options{})
	if err != nil {
		t.Fatalf("SyncBytes sequence: %v", err)
	}
	cells := indexCells(res.Workbook.Diagrams[0])
	if _, ok := cells["ledger"]; !ok {
		t.Fatal("expected added lifeline ledger")
	}
	if _, ok := cells["step_2"]; !ok {
		t.Fatal("expected added step_2 edge")
	}
}

func TestSyncCLI_EndToEnd(t *testing.T) {
	tmpDir := t.TempDir()
	existingPath := filepath.Join(tmpDir, "payments.drawio")
	if err := os.WriteFile(existingPath, buildMutatedDrawio(t, true), 0o644); err != nil {
		t.Fatal(err)
	}

	irPath := filepath.Join(tmpDir, "updated.ir.json")
	rawIR, err := json.Marshal(updatedIR())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(irPath, rawIR, 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("sync defaults output prefix to existing path and logs conflicts to stderr with exit 0", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := cli.Main([]string{"sync", existingPath, irPath}, &stdout, &stderr)
		if code != cli.ExitOK {
			t.Fatalf("exit code = %d, stderr=%s", code, stderr.String())
		}
		if !strings.Contains(stderr.String(), "conflict:") || !strings.Contains(stderr.String(), `element="gw"`) {
			t.Fatalf("expected structured conflict on stderr, got: %s", stderr.String())
		}
		if !strings.Contains(stdout.String(), "payments.drawio") || !strings.Contains(stdout.String(), "payments.drawio.svg") {
			t.Fatalf("expected both .drawio and .drawio.svg on stdout, got: %s", stdout.String())
		}

		// Verify stale element retained by default in emitted .drawio.svg.
		dw, err := render.ReadDiagramFile(filepath.Join(tmpDir, "payments.drawio.svg"))
		if err != nil {
			t.Fatalf("ReadDiagramFile(payments.drawio.svg): %v", err)
		}
		if _, ok := indexCells(dw.Diagrams[0])["db"]; !ok {
			t.Fatal("expected db retained as stale in payments.drawio.svg")
		}
	})

	t.Run("sync with -o and --prune removes stale elements", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		outFile := filepath.Join(tmpDir, "pruned", "arch.drawio.svg")
		code := cli.Main([]string{"sync", existingPath, irPath, "-o", outFile, "--prune"}, &stdout, &stderr)
		if code != cli.ExitOK {
			t.Fatalf("exit code = %d, stderr=%s", code, stderr.String())
		}

		dw, err := render.ReadDiagramFile(filepath.Join(tmpDir, "pruned", "arch.drawio"))
		if err != nil {
			t.Fatalf("ReadDiagramFile: %v", err)
		}
		if _, ok := indexCells(dw.Diagrams[0])["db"]; ok {
			t.Fatal("expected db deleted under --prune")
		}
	})

	t.Run("sync respects config sync.prune layered with --prune=false", func(t *testing.T) {
		cfgPath := filepath.Join(tmpDir, "drawctl.yaml")
		if err := os.WriteFile(cfgPath, []byte("sync:\n  prune: true\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		var stdout, stderr bytes.Buffer
		outPrefix := filepath.Join(tmpDir, "cfg-override")
		code := cli.Main([]string{"--config", cfgPath, "sync", existingPath, irPath, "-o", outPrefix, "--prune=false"}, &stdout, &stderr)
		if code != cli.ExitOK {
			t.Fatalf("exit code = %d, stderr=%s", code, stderr.String())
		}
		dw, err := render.ReadDiagramFile(outPrefix + ".drawio")
		if err != nil {
			t.Fatalf("ReadDiagramFile: %v", err)
		}
		if _, ok := indexCells(dw.Diagrams[0])["db"]; !ok {
			t.Fatal("expected --prune=false to override sync.prune: true in config")
		}
	})

	t.Run("sync invalid args or malformed files return exit code 2", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if code := cli.Main([]string{"sync", existingPath}, &stdout, &stderr); code != cli.ExitUsage {
			t.Fatalf("missing arg exit code = %d, want 2", code)
		}

		badDiagram := filepath.Join(tmpDir, "bad.drawio")
		if err := os.WriteFile(badDiagram, []byte("not xml"), 0o644); err != nil {
			t.Fatal(err)
		}
		stdout.Reset()
		stderr.Reset()
		if code := cli.Main([]string{"sync", badDiagram, irPath}, &stdout, &stderr); code != cli.ExitUsage {
			t.Fatalf("malformed diagram exit code = %d, want 2", code)
		}

		badIR := filepath.Join(tmpDir, "bad.ir.json")
		if err := os.WriteFile(badIR, []byte(`{"schema":"bad"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		stdout.Reset()
		stderr.Reset()
		if code := cli.Main([]string{"sync", existingPath, badIR}, &stdout, &stderr); code != cli.ExitUsage {
			t.Fatalf("invalid IR exit code = %d, want 2", code)
		}
	})
}

func parseStyleFloat(style, key string) (float64, bool) {
	for _, tok := range strings.Split(style, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(tok), "=")
		if ok && strings.TrimSpace(k) == key {
			f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if err == nil {
				return f, true
			}
		}
	}
	return 0, false
}

func decodedToSolvedView(diag render.DecodedDiagram, viewType string) *geometry.SolvedView {
	sv := &geometry.SolvedView{
		Type:   viewType,
		Title:  diag.Name,
		Width:  diag.Width,
		Height: diag.Height,
	}
	absRects := absRectsOfDiagram(diag)

	for _, c := range diag.Cells {
		if c.ID == "0" || c.ID == "1" || strings.HasPrefix(c.ID, "legend_item_") {
			continue
		}
		if c.ID == "legend_box" {
			if r, ok := absRects[c.ID]; ok {
				lr := r
				sv.LegendRect = &lr
			}
			continue
		}
		if c.Vertex {
			r, ok := absRects[c.ID]
			if !ok {
				continue
			}
			parent := c.Parent
			if parent == "0" || parent == "1" {
				parent = ""
			}
			lowerStyle := strings.ToLower(c.Style)
			switch {
			case strings.HasPrefix(c.ID, "phase_"):
				sv.PhaseBands = append(sv.PhaseBands, geometry.PhaseBand{Label: c.Value, Rect: r})
			case strings.Contains(c.ID, "_act_"):
				idx := strings.Index(c.ID, "_act_")
				sv.Activations = append(sv.Activations, geometry.ActivationBar{
					NodeID: c.ID[:idx],
					Rect:   r,
				})
			case strings.Contains(lowerStyle, "shape=umllifeline"):
				sv.Lifelines = append(sv.Lifelines, geometry.Lifeline{
					NodeID:     c.ID,
					Label:      c.Value,
					HeaderRect: geometry.Rect{X: r.X, Y: r.Y, W: r.W, H: 60},
					X:          r.X + r.W/2,
					TopY:       r.Y + 60,
					BottomY:    r.Bottom(),
				})
			case strings.Contains(lowerStyle, "swimlane"):
				sv.Containers = append(sv.Containers, geometry.ContainerBox{
					ID:     c.ID,
					Label:  c.Value,
					Parent: parent,
					Rect:   r,
				})
			default:
				sv.Nodes = append(sv.Nodes, geometry.PositionedNode{
					ID:     c.ID,
					Label:  c.Value,
					Parent: parent,
					Rect:   r,
				})
			}
			continue
		}
		if c.Edge {
			exitX, _ := parseStyleFloat(c.Style, "exitX")
			exitY, _ := parseStyleFloat(c.Style, "exitY")
			entryX, _ := parseStyleFloat(c.Style, "entryX")
			entryY, _ := parseStyleFloat(c.Style, "entryY")
			sv.Edges = append(sv.Edges, geometry.RoutedEdge{
				ID:        c.ID,
				Source:    c.Source,
				Target:    c.Target,
				Label:     c.Value,
				ExitX:     exitX,
				ExitY:     exitY,
				EntryX:    entryX,
				EntryY:    entryY,
				Waypoints: c.Points,
			})
		}
	}
	return sv
}

func renderIRToDrawio(t *testing.T, doc *ir.DiagramIR) []byte {
	t.Helper()
	wb, err := layout.SolveWorkbook(doc, nil, layout.Options{})
	if err != nil {
		t.Fatalf("SolveWorkbook: %v", err)
	}
	raw, err := render.WriteDrawio(wb, render.RenderOptions{
		Repo:   doc.Metadata.Repo,
		Commit: doc.Metadata.Commit,
	})
	if err != nil {
		t.Fatalf("WriteDrawio: %v", err)
	}
	return raw
}

func TestSync_Regression_ParentExpansionDoesNotOverlapLowerSibling(t *testing.T) {
	t.Parallel()

	base := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "Control and State",
			Repo:   "github.com/acme/ctrl",
			Commit: "c1",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Containers",
				Nodes: []ir.Node{
					{ID: "gw", Label: "Gateway", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/gw"}},
					{ID: "control", Label: "Control Plane", Role: "container", Plane: ir.PlaneControl, Provenance: []string{"internal/ctrl"}},
					{ID: "c1", Label: "Ctrl 1", Role: "controller", Plane: ir.PlaneControl, Parent: "control", Provenance: []string{"internal/ctrl/c1.go"}},
					{ID: "state", Label: "State Plane", Role: "container", Plane: ir.PlaneState, Provenance: []string{"deploy/db"}},
					{ID: "s1", Label: "DB 1", Role: "database", Plane: ir.PlaneState, Parent: "state", Provenance: []string{"deploy/db/s1.yaml"}},
				},
				Edges: []ir.Edge{
					{ID: "e_gw_c1", Source: "gw", Target: "c1", Label: "Route", Kind: ir.KindControl},
					{ID: "e_c1_s1", Source: "c1", Target: "s1", Label: "Persist", Kind: ir.KindData},
				},
			},
		},
	}

	next := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "Control and State",
			Repo:   "github.com/acme/ctrl",
			Commit: "c2",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Containers",
				Nodes: append(slicesCloneNodes(base.Views[0].Nodes),
					ir.Node{ID: "c2", Label: "Ctrl 2", Role: "controller", Plane: ir.PlaneControl, Parent: "control", Provenance: []string{"internal/ctrl/c2.go"}},
					ir.Node{ID: "c3", Label: "Ctrl 3", Role: "controller", Plane: ir.PlaneControl, Parent: "control", Provenance: []string{"internal/ctrl/c3.go"}},
					ir.Node{ID: "c4", Label: "Ctrl 4", Role: "controller", Plane: ir.PlaneControl, Parent: "control", Provenance: []string{"internal/ctrl/c4.go"}},
				),
				Edges: append(slicesCloneEdges(base.Views[0].Edges),
					ir.Edge{ID: "e_c1_c2", Source: "c1", Target: "c2", Label: "Sync", Kind: ir.KindControl},
					ir.Edge{ID: "e_c2_s1", Source: "c2", Target: "s1", Label: "Read", Kind: ir.KindData},
					ir.Edge{ID: "e_c3_s1", Source: "c3", Target: "s1", Label: "Write", Kind: ir.KindData},
					ir.Edge{ID: "e_c4_s1", Source: "c4", Target: "s1", Label: "Watch", Kind: ir.KindObserve},
				),
			},
		},
	}

	raw := renderIRToDrawio(t, base)
	res, err := syncer.SyncBytes("ctrl.drawio", raw, next, syncer.Options{})
	if err != nil {
		t.Fatalf("SyncBytes: %v", err)
	}

	diag := res.Workbook.Diagrams[0]
	sv := decodedToSolvedView(diag, ir.ViewContainers)
	if rep := geometry.ValidateView(sv); !rep.Valid() {
		t.Fatalf("expected 0 geometry issues, got: %v", rep.Err())
	}

	abs := absRectsOfDiagram(diag)
	if abs["control"].Overlaps(abs["state"]) {
		t.Fatalf("control %+v overlaps state %+v", abs["control"], abs["state"])
	}
	for _, id := range []string{"c1", "c2", "c3", "c4"} {
		if !abs["control"].ContainsWithPadding(abs[id], 30, 10, 10) {
			t.Fatalf("control %+v does not enclose %s %+v", abs["control"], id, abs[id])
		}
	}
}

func TestSync_Regression_DeploymentNestedSubnetExpansion(t *testing.T) {
	t.Parallel()

	base := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "VPC Deploy",
			Repo:   "github.com/acme/infra",
			Commit: "d1",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewDeployment,
				Title: "Deployment",
				Nodes: []ir.Node{
					{ID: "vpc", Label: "Main VPC", Role: "vpc", Plane: ir.PlaneData, Provenance: []string{"infra/vpc.tf"}},
					{ID: "sub_pub", Label: "Public Subnet", Role: "subnet", Plane: ir.PlaneEdge, Parent: "vpc", NetworkZone: "public", Provenance: []string{"infra/pub.tf"}},
					{ID: "lb", Label: "ALB", Role: "gateway", Plane: ir.PlaneEdge, Parent: "sub_pub", Provenance: []string{"infra/alb.tf"}},
					{ID: "sub_priv", Label: "Private Subnet", Role: "subnet", Plane: ir.PlaneData, Parent: "vpc", NetworkZone: "private", Provenance: []string{"infra/priv.tf"}},
					{ID: "app1", Label: "App Service", Role: "service", Plane: ir.PlaneData, Parent: "sub_priv", Provenance: []string{"cmd/app"}},
					{ID: "db", Label: "RDS", Role: "database", Plane: ir.PlaneState, Provenance: []string{"infra/rds.tf"}},
				},
				Edges: []ir.Edge{
					{ID: "e_lb_app1", Source: "lb", Target: "app1", Label: "HTTP", Protocol: "http", Kind: ir.KindData},
					{ID: "e_app1_db", Source: "app1", Target: "db", Label: "SQL", Protocol: "sql", Kind: ir.KindData},
				},
			},
		},
	}

	next := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "VPC Deploy",
			Repo:   "github.com/acme/infra",
			Commit: "d2",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewDeployment,
				Title: "Deployment",
				Nodes: append(slicesCloneNodes(base.Views[0].Nodes),
					ir.Node{ID: "lb2", Label: "NLB", Role: "gateway", Plane: ir.PlaneEdge, Parent: "sub_pub", Provenance: []string{"infra/nlb.tf"}},
					ir.Node{ID: "nat", Label: "NAT GW", Role: "proxy", Plane: ir.PlaneEdge, Parent: "sub_pub", Provenance: []string{"infra/nat.tf"}},
					ir.Node{ID: "waf", Label: "WAF", Role: "controller", Plane: ir.PlaneEdge, Parent: "sub_pub", Provenance: []string{"infra/waf.tf"}},
				),
				Edges: append(slicesCloneEdges(base.Views[0].Edges),
					ir.Edge{ID: "e_waf_lb", Source: "waf", Target: "lb", Label: "Filter", Kind: ir.KindControl},
					ir.Edge{ID: "e_waf_lb2", Source: "waf", Target: "lb2", Label: "Filter", Kind: ir.KindControl},
					ir.Edge{ID: "e_lb2_app1", Source: "lb2", Target: "app1", Label: "TCP", Kind: ir.KindData},
					ir.Edge{ID: "e_app1_nat", Source: "app1", Target: "nat", Label: "Egress", Kind: ir.KindData},
				),
			},
		},
	}

	raw := renderIRToDrawio(t, base)
	res, err := syncer.SyncBytes("deploy.drawio", raw, next, syncer.Options{})
	if err != nil {
		t.Fatalf("SyncBytes: %v", err)
	}

	diag := res.Workbook.Diagrams[0]
	sv := decodedToSolvedView(diag, ir.ViewDeployment)
	if rep := geometry.ValidateView(sv); !rep.Valid() {
		t.Fatalf("expected 0 geometry issues, got: %v", rep.Err())
	}

	abs := absRectsOfDiagram(diag)
	if abs["sub_pub"].Overlaps(abs["sub_priv"]) {
		t.Fatalf("sub_pub %+v overlaps sub_priv %+v", abs["sub_pub"], abs["sub_priv"])
	}
	for _, id := range []string{"lb", "lb2", "nat", "waf"} {
		if !abs["sub_pub"].ContainsWithPadding(abs[id], 30, 10, 10) {
			t.Fatalf("sub_pub %+v does not enclose %s %+v", abs["sub_pub"], id, abs[id])
		}
	}
	if !abs["vpc"].ContainsWithPadding(abs["sub_pub"], 30, 10, 10) {
		t.Fatalf("vpc %+v does not enclose expanded sub_pub %+v", abs["vpc"], abs["sub_pub"])
	}
}

func TestSync_Regression_ContainersAddNodesNewBoxAndNewTier(t *testing.T) {
	t.Parallel()

	base := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "Three Node Containers",
			Repo:   "github.com/acme/svc",
			Commit: "v1",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Containers",
				Nodes: []ir.Node{
					{ID: "gw", Label: "Gateway", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/gw"}},
					{ID: "svc", Label: "Service", Role: "service", Plane: ir.PlaneData, Provenance: []string{"internal/svc"}},
					{ID: "db", Label: "Database", Role: "database", Plane: ir.PlaneState, Provenance: []string{"deploy/db.yaml"}},
				},
				Edges: []ir.Edge{
					{ID: "e_gw_svc", Source: "gw", Target: "svc", Label: "HTTP", Kind: ir.KindData},
					{ID: "e_svc_db", Source: "svc", Target: "db", Label: "SQL", Kind: ir.KindData},
				},
			},
		},
	}

	next := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "Three Node Containers",
			Repo:   "github.com/acme/svc",
			Commit: "v2",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Containers",
				Nodes: append(slicesCloneNodes(base.Views[0].Nodes),
					ir.Node{ID: "n_new1", Label: "Worker 1", Role: "worker", Plane: ir.PlaneData, Provenance: []string{"internal/w1"}},
					ir.Node{ID: "n_new2", Label: "Worker 2", Role: "worker", Plane: ir.PlaneData, Provenance: []string{"internal/w2"}},
					ir.Node{ID: "n_new3", Label: "Controller", Role: "controller", Plane: ir.PlaneControl, Provenance: []string{"internal/ctrl"}},
					ir.Node{ID: "n_new_box", Label: "Pipeline Box", Role: "container", Plane: ir.PlaneData, Provenance: []string{"internal/pipe"}},
					ir.Node{ID: "n_new_box_c1", Label: "Stage 1", Role: "worker", Plane: ir.PlaneData, Parent: "n_new_box", Provenance: []string{"internal/pipe/s1.go"}},
					ir.Node{ID: "n_new_box_c2", Label: "Stage 2", Role: "worker", Plane: ir.PlaneData, Parent: "n_new_box", Provenance: []string{"internal/pipe/s2.go"}},
				),
				Edges: append(slicesCloneEdges(base.Views[0].Edges),
					ir.Edge{ID: "e_gw_ctrl", Source: "gw", Target: "n_new3", Label: "Admin", Kind: ir.KindControl},
					ir.Edge{ID: "e_ctrl_svc", Source: "n_new3", Target: "svc", Label: "Policy", Kind: ir.KindControl},
					ir.Edge{ID: "e_svc_n1", Source: "svc", Target: "n_new1", Label: "Job", Kind: ir.KindAsync},
					ir.Edge{ID: "e_n1_n2", Source: "n_new1", Target: "n_new2", Label: "Pipe", Kind: ir.KindData},
					ir.Edge{ID: "e_n2_c1", Source: "n_new2", Target: "n_new_box_c1", Label: "Feed", Kind: ir.KindData},
					ir.Edge{ID: "e_c1_c2", Source: "n_new_box_c1", Target: "n_new_box_c2", Label: "Next", Kind: ir.KindData},
					ir.Edge{ID: "e_c2_db", Source: "n_new_box_c2", Target: "db", Label: "Save", Kind: ir.KindData},
				),
			},
		},
	}

	raw := renderIRToDrawio(t, base)
	res, err := syncer.SyncBytes("containers.drawio", raw, next, syncer.Options{})
	if err != nil {
		t.Fatalf("SyncBytes: %v", err)
	}

	diag := res.Workbook.Diagrams[0]
	sv := decodedToSolvedView(diag, ir.ViewContainers)
	if rep := geometry.ValidateView(sv); !rep.Valid() {
		t.Fatalf("expected 0 geometry issues, got: %v", rep.Err())
	}

	abs := absRectsOfDiagram(diag)
	for _, id := range []string{"svc", "n_new1", "n_new2", "n_new_box"} {
		if !abs["swimlane_data"].ContainsWithPadding(abs[id], 30, 10, 10) {
			t.Fatalf("swimlane_data %+v does not enclose %s %+v", abs["swimlane_data"], id, abs[id])
		}
	}
	for _, id := range []string{"n_new_box_c1", "n_new_box_c2"} {
		if !abs["n_new_box"].ContainsWithPadding(abs[id], 30, 10, 10) {
			t.Fatalf("n_new_box %+v does not enclose %s %+v", abs["n_new_box"], id, abs[id])
		}
	}
}

func TestSync_Regression_SequenceLegendAndPortRatiosAfterExtension(t *testing.T) {
	t.Parallel()

	base := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "Auth Sequence",
			Repo:   "github.com/acme/seq",
			Commit: "s1",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewSequence,
				Title: "Request Flow",
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "gateway", Label: "Gateway", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/gw"}},
					{ID: "policy", Label: "Policy", Role: "controller", Plane: ir.PlaneControl, Provenance: []string{"internal/policy"}},
					{ID: "db", Label: "Database", Role: "database", Plane: ir.PlaneState, Provenance: []string{"deploy/db.yaml"}},
				},
				Steps: []ir.Step{
					{Order: 1, Phase: "Ingress", From: "client", To: "gateway", Label: "POST /login", Protocol: "https", Kind: ir.KindSync},
					{Order: 2, Phase: "Ingress", From: "gateway", To: "policy", Label: "Check", Protocol: "grpc", Kind: ir.KindControl},
				},
			},
		},
	}

	raw := renderIRToDrawio(t, base)
	dwBase, err := render.DecodeDiagramBytes("seq.drawio", raw)
	if err != nil {
		t.Fatalf("DecodeDiagramBytes: %v", err)
	}
	baseAbs := absRectsOfDiagram(dwBase.Diagrams[0])
	if _, ok := baseAbs["legend_box"]; !ok {
		t.Fatal("expected legend_box in base 4-role sequence diagram")
	}
	oldLifelineBottom := baseAbs["client"].Bottom()

	next := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "Auth Sequence",
			Repo:   "github.com/acme/seq",
			Commit: "s2",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewSequence,
				Title: "Request Flow",
				Nodes: slicesCloneNodes(base.Views[0].Nodes),
				Steps: []ir.Step{
					{Order: 1, Phase: "Ingress", From: "client", To: "gateway", Label: "POST /login", Protocol: "https", Kind: ir.KindSync},
					{Order: 2, Phase: "Ingress", From: "gateway", To: "policy", Label: "Check", Protocol: "grpc", Kind: ir.KindControl},
					{Order: 3, Phase: "Auth", From: "policy", To: "db", Label: "Load User", Protocol: "sql", Kind: ir.KindData},
					{Order: 4, Phase: "Auth", From: "db", To: "policy", Label: "User Row", Kind: ir.KindReturn},
					{Order: 5, Phase: "Auth", From: "policy", To: "gateway", Label: "Allow", Kind: ir.KindReturn},
					{Order: 6, Phase: "Auth", From: "gateway", To: "gateway", Label: "Sign Token", Kind: ir.KindSync},
				},
			},
		},
	}

	res, err := syncer.SyncBytes("seq.drawio", raw, next, syncer.Options{})
	if err != nil {
		t.Fatalf("SyncBytes: %v", err)
	}

	diag := res.Workbook.Diagrams[0]
	sv := decodedToSolvedView(diag, ir.ViewSequence)
	if rep := geometry.ValidateView(sv); !rep.Valid() {
		t.Fatalf("expected 0 geometry issues, got: %v", rep.Err())
	}

	abs := absRectsOfDiagram(diag)
	legendRect, ok := abs["legend_box"]
	if !ok {
		t.Fatal("expected legend_box in synced sequence diagram")
	}

	// Lifelines must have extended past old bottom, and legend_box must NOT overlap
	// any full lifeline rect, activation bar, phase band, or step edge.
	lifelineRects := make(map[string]geometry.Rect)
	for _, c := range diag.Cells {
		if !c.Vertex {
			continue
		}
		lower := strings.ToLower(c.Style)
		r := abs[c.ID]
		if strings.Contains(lower, "shape=umllifeline") {
			lifelineRects[c.ID] = r
			if r.Bottom() <= oldLifelineBottom {
				t.Fatalf("lifeline %q did not extend past old bottom (%d <= %d)", c.ID, r.Bottom(), oldLifelineBottom)
			}
			if legendRect.Overlaps(r) {
				t.Fatalf("legend_box %+v overlaps extended lifeline %q %+v", legendRect, c.ID, r)
			}
		} else if strings.Contains(c.ID, "_act_") || strings.HasPrefix(c.ID, "phase_") {
			if legendRect.Overlaps(r) {
				t.Fatalf("legend_box %+v overlaps sequence cell %q %+v", legendRect, c.ID, r)
			}
		}
	}

	// Verify ALL sequence edges (both old and newly added) do not overlap legend_box
	// and have accurate exitY / entryY ratios matching final lifeline heights.
	edgeCount := 0
	for _, c := range diag.Cells {
		if !c.Edge {
			continue
		}
		edgeCount++
		if len(c.Points) == 0 {
			t.Fatalf("sequence edge %q missing Points", c.ID)
		}
		for _, pt := range c.Points {
			if pt.X > legendRect.X && pt.X < legendRect.Right() && pt.Y > legendRect.Y && pt.Y < legendRect.Bottom() {
				t.Fatalf("sequence edge %q point %+v falls inside legend_box %+v", c.ID, pt, legendRect)
			}
		}
		srcR, okSrc := lifelineRects[c.Source]
		dstR, okDst := lifelineRects[c.Target]
		if !okSrc || !okDst {
			t.Fatalf("sequence edge %q endpoints (%q, %q) missing lifeline rects", c.ID, c.Source, c.Target)
		}
		wantExitY := float64(c.Points[0].Y-srcR.Y) / float64(srcR.H)
		wantEntryY := float64(c.Points[len(c.Points)-1].Y-dstR.Y) / float64(dstR.H)

		gotExitY, okExit := parseStyleFloat(c.Style, "exitY")
		gotEntryY, okEntry := parseStyleFloat(c.Style, "entryY")
		if !okExit || !okEntry {
			t.Fatalf("sequence edge %q missing exitY/entryY in style %q", c.ID, c.Style)
		}
		if math.Abs(gotExitY-wantExitY) > 1e-6 {
			t.Fatalf("sequence edge %q exitY = %v, want %v (style=%q)", c.ID, gotExitY, wantExitY, c.Style)
		}
		if math.Abs(gotEntryY-wantEntryY) > 1e-6 {
			t.Fatalf("sequence edge %q entryY = %v, want %v (style=%q)", c.ID, gotEntryY, wantEntryY, c.Style)
		}
	}
	if edgeCount != 6 {
		t.Fatalf("expected 6 sequence edges, got %d", edgeCount)
	}
}

func TestSync_Regression_HeavySwimlaneExpansionAndSiblingShift(t *testing.T) {
	t.Parallel()

	base := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "Heavy Swimlane Expansion",
			Repo:   "github.com/acme/heavy",
			Commit: "h1",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Containers",
				Nodes: []ir.Node{
					{ID: "gw", Label: "Gateway", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/gw"}},
					{ID: "c1", Label: "Ctrl 1", Role: "controller", Plane: ir.PlaneControl, Provenance: []string{"internal/ctrl"}},
					{ID: "d1", Label: "Data 1", Role: "service", Plane: ir.PlaneData, Provenance: []string{"internal/data"}},
					{ID: "s1", Label: "State 1", Role: "database", Plane: ir.PlaneState, Provenance: []string{"deploy/db"}},
					{ID: "o1", Label: "Obs 1", Role: "observer", Plane: ir.PlaneObservability, Provenance: []string{"deploy/obs"}},
				},
				Edges: []ir.Edge{
					{ID: "e_gw_c1", Source: "gw", Target: "c1", Label: "Route", Kind: ir.KindControl},
					{ID: "e_gw_d1", Source: "gw", Target: "d1", Label: "Ingress", Kind: ir.KindData},
					{ID: "e_c1_d1", Source: "c1", Target: "d1", Label: "Policy", Kind: ir.KindControl},
					{ID: "e_d1_s1", Source: "d1", Target: "s1", Label: "SQL", Kind: ir.KindData},
					{ID: "e_c1_s1", Source: "c1", Target: "s1", Label: "Audit", Kind: ir.KindControl},
					{ID: "e_d1_o1", Source: "d1", Target: "o1", Label: "Metrics", Kind: ir.KindObserve},
				},
			},
		},
	}

	raw := renderIRToDrawio(t, base)
	dwBase, err := render.DecodeDiagramBytes("heavy.drawio", raw)
	if err != nil {
		t.Fatalf("DecodeDiagramBytes: %v", err)
	}
	// Set valid manual orthogonal waypoints on e_gw_c1 along the outer left corridor
	// (X=20) so it remains unaffected by swimlane_control/swimlane_data expansion.
	baseAbs := absRectsOfDiagram(dwBase.Diagrams[0])
	gwR := baseAbs["gw"]
	c1R := baseAbs["c1"]
	manualPts := []geometry.Point{
		{X: gwR.X, Y: geometry.Snap(gwR.Y + gwR.H/2)},
		{X: 20, Y: geometry.Snap(gwR.Y + gwR.H/2)},
		{X: 20, Y: geometry.Snap(c1R.Y + c1R.H/2)},
		{X: c1R.X, Y: geometry.Snap(c1R.Y + c1R.H/2)},
	}
	for i := range dwBase.Diagrams[0].Cells {
		c := &dwBase.Diagrams[0].Cells[i]
		if c.ID == "e_gw_c1" {
			c.Points = slices.Clone(manualPts)
			c.Style = "edgeStyle=orthogonalEdgeStyle;rounded=1;html=1;strokeColor=#9673a6;exitX=0;exitY=0.5;entryX=0;entryY=0.5;"
		}
	}
	mutatedRaw, err := render.WriteDrawioFromDecoded(dwBase)
	if err != nil {
		t.Fatalf("WriteDrawioFromDecoded: %v", err)
	}

	nextNodes := slicesCloneNodes(base.Views[0].Nodes)
	nextEdges := slicesCloneEdges(base.Views[0].Edges)
	for i := 2; i <= 6; i++ {
		cID := fmt.Sprintf("c%d", i)
		dID := fmt.Sprintf("d%d", i)
		nextNodes = append(nextNodes,
			ir.Node{ID: cID, Label: fmt.Sprintf("Ctrl %d", i), Role: "controller", Plane: ir.PlaneControl, Provenance: []string{"internal/ctrl"}},
			ir.Node{ID: dID, Label: fmt.Sprintf("Data %d", i), Role: "worker", Plane: ir.PlaneData, Provenance: []string{"internal/data"}},
		)
		nextEdges = append(nextEdges,
			ir.Edge{ID: fmt.Sprintf("e_c%d_d%d", i, i), Source: cID, Target: dID, Label: "Dispatch", Kind: ir.KindControl},
			ir.Edge{ID: fmt.Sprintf("e_d%d_s1", i), Source: dID, Target: "s1", Label: "Write", Kind: ir.KindData},
		)
	}

	next := &ir.DiagramIR{
		Schema:   ir.SchemaV1,
		Metadata: ir.Metadata{Title: "Heavy Swimlane Expansion", Repo: "github.com/acme/heavy", Commit: "h2"},
		Views:    []ir.View{{Type: ir.ViewContainers, Title: "Containers", Nodes: nextNodes, Edges: nextEdges}},
	}

	res, err := syncer.SyncBytes("heavy.drawio", mutatedRaw, next, syncer.Options{})
	if err != nil {
		t.Fatalf("SyncBytes: %v", err)
	}

	diag := res.Workbook.Diagrams[0]
	sv := decodedToSolvedView(diag, ir.ViewContainers)
	if rep := geometry.ValidateView(sv); !rep.Valid() {
		t.Fatalf("expected 0 geometry issues, got: %v", rep.Err())
	}

	cells := indexCells(diag)
	if !reflect.DeepEqual(cells["e_gw_c1"].Points, manualPts) {
		t.Fatalf("unaffected manual edge e_gw_c1 waypoints changed: got %+v, want %+v", cells["e_gw_c1"].Points, manualPts)
	}
}

func TestSync_Regression_ExplicitSwimlaneUpperExpansion(t *testing.T) {
	t.Parallel()

	base := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "Explicit Swimlane Upper Expansion",
			Repo:   "github.com/acme/explicit",
			Commit: "e1",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Containers",
				Nodes: []ir.Node{
					{ID: "swimlane_control", Label: "Control", Role: "container", Plane: ir.PlaneControl, Provenance: []string{"internal/ctrl"}},
					{ID: "ctrl1", Label: "Ctrl 1", Role: "controller", Plane: ir.PlaneControl, Parent: "swimlane_control", Provenance: []string{"internal/ctrl/1.go"}},
					{ID: "swimlane_data", Label: "Data", Role: "container", Plane: ir.PlaneData, Provenance: []string{"internal/data"}},
					{ID: "data1", Label: "Data 1", Role: "service", Plane: ir.PlaneData, Parent: "swimlane_data", Provenance: []string{"internal/data/1.go"}},
					{ID: "swimlane_state", Label: "State", Role: "container", Plane: ir.PlaneState, Provenance: []string{"deploy/state"}},
					{ID: "st1", Label: "State 1", Role: "database", Plane: ir.PlaneState, Parent: "swimlane_state", Provenance: []string{"deploy/state/1.yaml"}},
				},
				Edges: []ir.Edge{
					{ID: "e1", Source: "ctrl1", Target: "data1", Label: "Command", Kind: ir.KindControl},
					{ID: "e_st", Source: "data1", Target: "st1", Label: "Persist", Kind: ir.KindData},
				},
			},
		},
	}

	nextNodes := slicesCloneNodes(base.Views[0].Nodes)
	for i := 2; i <= 7; i++ {
		nextNodes = append(nextNodes, ir.Node{
			ID: fmt.Sprintf("ctrl%d", i), Label: fmt.Sprintf("Ctrl %d", i),
			Role: "controller", Plane: ir.PlaneControl, Parent: "swimlane_control",
			Provenance: []string{"internal/ctrl"},
		})
	}
	for i := 2; i <= 5; i++ {
		nextNodes = append(nextNodes, ir.Node{
			ID: fmt.Sprintf("data%d", i), Label: fmt.Sprintf("Data %d", i),
			Role: "worker", Plane: ir.PlaneData, Parent: "swimlane_data",
			Provenance: []string{"internal/data"},
		})
	}

	next := &ir.DiagramIR{
		Schema:   ir.SchemaV1,
		Metadata: ir.Metadata{Title: "Explicit Swimlane Upper Expansion", Repo: "github.com/acme/explicit", Commit: "e2"},
		Views: []ir.View{{
			Type:  ir.ViewContainers,
			Title: "Containers",
			Nodes: nextNodes,
			Edges: append(slicesCloneEdges(base.Views[0].Edges),
				ir.Edge{ID: "e_c7_d5", Source: "ctrl7", Target: "data5", Label: "Sync", Kind: ir.KindControl},
			),
		}},
	}

	raw := renderIRToDrawio(t, base)
	res, err := syncer.SyncBytes("explicit.drawio", raw, next, syncer.Options{})
	if err != nil {
		t.Fatalf("SyncBytes: %v", err)
	}

	diag := res.Workbook.Diagrams[0]
	sv := decodedToSolvedView(diag, ir.ViewContainers)
	if rep := geometry.ValidateView(sv); !rep.Valid() {
		t.Fatalf("expected 0 geometry issues, got: %v", rep.Err())
	}
}

func TestSync_Regression_DeploymentHeavyExpansionEdges(t *testing.T) {
	t.Parallel()

	base := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "Deployment Heavy Expansion",
			Repo:   "github.com/acme/deploy-heavy",
			Commit: "dh1",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewDeployment,
				Title: "Deployment",
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "vpc", Label: "Main VPC", Role: "vpc", Plane: ir.PlaneData, Provenance: []string{"infra/vpc.tf"}},
					{ID: "sub_pub", Label: "Public Subnet", Role: "subnet", Plane: ir.PlaneEdge, Parent: "vpc", NetworkZone: "public", Provenance: []string{"infra/pub.tf"}},
					{ID: "alb", Label: "ALB", Role: "gateway", Plane: ir.PlaneEdge, Parent: "sub_pub", Provenance: []string{"infra/alb.tf"}},
					{ID: "sub_priv", Label: "Private Subnet", Role: "subnet", Plane: ir.PlaneData, Parent: "vpc", NetworkZone: "private", Provenance: []string{"infra/priv.tf"}},
					{ID: "app", Label: "App", Role: "service", Plane: ir.PlaneData, Parent: "sub_priv", Provenance: []string{"cmd/app"}},
					{ID: "db", Label: "RDS", Role: "database", Plane: ir.PlaneState, Provenance: []string{"infra/rds.tf"}},
					{ID: "obs", Label: "Prometheus", Role: "observer", Plane: ir.PlaneObservability, Provenance: []string{"infra/obs.tf"}},
				},
				Edges: []ir.Edge{
					{ID: "e_client_alb", Source: "client", Target: "alb", Label: "HTTPS", Protocol: "https", Kind: ir.KindData},
					{ID: "e_alb_app", Source: "alb", Target: "app", Label: "Proxy", Kind: ir.KindData},
					{ID: "e_app_db", Source: "app", Target: "db", Label: "SQL", Kind: ir.KindData},
					{ID: "e_alb_obs", Source: "alb", Target: "obs", Label: "Scrape", Kind: ir.KindObserve},
				},
			},
		},
	}

	raw := renderIRToDrawio(t, base)
	dwBase, err := render.DecodeDiagramBytes("deploy-heavy.drawio", raw)
	if err != nil {
		t.Fatalf("DecodeDiagramBytes: %v", err)
	}
	origClientAlbPts := slices.Clone(indexCells(dwBase.Diagrams[0])["e_client_alb"].Points)

	nextNodes := slicesCloneNodes(base.Views[0].Nodes)
	nextEdges := slicesCloneEdges(base.Views[0].Edges)
	for i := 1; i <= 6; i++ {
		pubID := fmt.Sprintf("pub_%d", i)
		privID := fmt.Sprintf("priv_%d", i)
		nextNodes = append(nextNodes,
			ir.Node{ID: pubID, Label: fmt.Sprintf("Pub %d", i), Role: "proxy", Plane: ir.PlaneEdge, Parent: "sub_pub", Provenance: []string{"infra/pub.tf"}},
			ir.Node{ID: privID, Label: fmt.Sprintf("Priv %d", i), Role: "worker", Plane: ir.PlaneData, Parent: "sub_priv", Provenance: []string{"cmd/worker"}},
		)
		nextEdges = append(nextEdges, ir.Edge{
			ID: fmt.Sprintf("e_pub_%d_priv_%d", i, i), Source: pubID, Target: privID, Label: "RPC", Kind: ir.KindData,
		})
	}

	next := &ir.DiagramIR{
		Schema:   ir.SchemaV1,
		Metadata: ir.Metadata{Title: "Deployment Heavy Expansion", Repo: "github.com/acme/deploy-heavy", Commit: "dh2"},
		Views:    []ir.View{{Type: ir.ViewDeployment, Title: "Deployment", Nodes: nextNodes, Edges: nextEdges}},
	}

	res, err := syncer.SyncBytes("deploy-heavy.drawio", raw, next, syncer.Options{})
	if err != nil {
		t.Fatalf("SyncBytes: %v", err)
	}

	diag := res.Workbook.Diagrams[0]
	sv := decodedToSolvedView(diag, ir.ViewDeployment)
	if rep := geometry.ValidateView(sv); !rep.Valid() {
		t.Fatalf("expected 0 geometry issues, got: %v", rep.Err())
	}

	cells := indexCells(diag)
	if !reflect.DeepEqual(cells["e_client_alb"].Points, origClientAlbPts) {
		t.Fatalf("unaffected edge e_client_alb waypoints changed: got %+v, want %+v", cells["e_client_alb"].Points, origClientAlbPts)
	}
}

func slicesCloneNodes(nodes []ir.Node) []ir.Node {
	out := make([]ir.Node, len(nodes))
	copy(out, nodes)
	return out
}

func slicesCloneEdges(edges []ir.Edge) []ir.Edge {
	out := make([]ir.Edge, len(edges))
	copy(out, edges)
	return out
}
