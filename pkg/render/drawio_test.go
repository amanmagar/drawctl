package render_test

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/layout"
	"github.com/amanmagar/drawctl/pkg/render"
)

func TestWriteDrawio_SemanticAttrsLegendAndXMLValidity(t *testing.T) {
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
				Title: "Runtime",
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "ingress", Label: "gRPC Ingress", Sublabel: "TLS", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/gateway"}},
					{ID: "worker", Label: "Worker", Role: "worker", Plane: ir.PlaneData, Provenance: []string{"internal/worker"}},
					{ID: "db", Label: "Postgres", Role: "database", Plane: ir.PlaneState, Provenance: []string{"deploy/db.yaml"}},
				},
				Edges: []ir.Edge{
					{ID: "e1", Source: "client", Target: "ingress", Label: "Call", Protocol: "grpc", Kind: ir.KindData},
					{ID: "e2", Source: "ingress", Target: "worker", Label: "Dispatch", Kind: ir.KindAsync},
					{ID: "e3", Source: "worker", Target: "db", Label: "Query", Protocol: "sql", Kind: ir.KindData},
				},
			},
		},
	}

	wb, err := layout.SolveWorkbook(doc, nil, layout.Options{})
	if err != nil {
		t.Fatalf("SolveWorkbook: %v", err)
	}

	xmlBytes, err := render.WriteDrawio(wb, render.RenderOptions{
		Repo:   doc.Metadata.Repo,
		Commit: doc.Metadata.Commit,
	})
	if err != nil {
		t.Fatalf("WriteDrawio: %v", err)
	}

	xmlStr := string(xmlBytes)
	var parsed any
	if err := xml.Unmarshal(xmlBytes, &parsed); err != nil {
		t.Fatalf("invalid XML emitted: %v\n%s", err, xmlStr)
	}

	requiredSubstrings := []string{
		`<mxfile host="drawctl"`,
		`<diagram id="containers_1" name="Runtime"`,
		`data-model-id="ingress"`,
		`data-plane="edge"`,
		`data-role="gateway"`,
		`data-provenance="[&#34;cmd/gateway&#34;]"`,
		`data-commit="a1b2c3d4"`,
		"data-source-label=\"gRPC Ingress&#xA;TLS\"",
		`id="legend_box"`,
		`fillColor=#dae8fc`,
		`fillColor=#d5e8d4`,
		`fillColor=#ffe6cc`,
	}
	for _, sub := range requiredSubstrings {
		if !strings.Contains(xmlStr, sub) {
			t.Fatalf("expected emitted XML to contain %q\nXML:\n%s", sub, xmlStr)
		}
	}
}

func TestWriteDrawioFromDecoded_And_RenderToPrefix(t *testing.T) {
	dw := &render.DecodedWorkbook{
		Host: "drawctl",
		Diagrams: []render.DecodedDiagram{
			{
				ID:     "containers_1",
				Name:   "Runtime",
				Width:  800,
				Height: 600,
				Cells: []render.DecodedCell{
					{
						ID:     "svc_a",
						Value:  "Manual Label",
						Style:  "rounded=1;fillColor=#dae8fc;",
						Parent: "1",
						Vertex: true,
						Geometry: &render.DecodedGeometry{
							X: 40, Y: 60, Width: 180, Height: 80,
						},
						DataAttrs: map[string]string{
							"data-model-id":     "svc_a",
							"data-source-label": "Original IR Label",
							"data-provenance":   `["cmd/a"]`,
						},
					},
				},
			},
		},
	}

	tmpDir := t.TempDir()
	prefixInput := filepath.Join(tmpDir, "docs", "arch.drawio.svg")
	written, err := render.RenderDecodedToPrefix(dw, prefixInput)
	if err != nil {
		t.Fatalf("RenderDecodedToPrefix: %v", err)
	}
	if len(written) == 0 || written[0] != filepath.Join(tmpDir, "docs", "arch.drawio") {
		t.Fatalf("unexpected written paths: %v", written)
	}
	content, err := os.ReadFile(written[0])
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !strings.Contains(string(content), `data-source-label="Original IR Label"`) {
		t.Fatalf("expected data-source-label preserved in decoded output:\n%s", string(content))
	}
	if !strings.Contains(string(content), `label="Manual Label"`) {
		t.Fatalf("expected manual label preserved in decoded output:\n%s", string(content))
	}

	// Verify NormalizeOutputPrefix strips .drawio too.
	if got := render.NormalizeOutputPrefix("out/diagram.drawio"); got != "out/diagram" {
		t.Fatalf("NormalizeOutputPrefix(.drawio) = %q", got)
	}
	if got := render.NormalizeOutputPrefix("out/diagram.drawio.svg"); got != "out/diagram" {
		t.Fatalf("NormalizeOutputPrefix(.drawio.svg) = %q", got)
	}
}

func TestRenderToPrefix_WritesDrawio(t *testing.T) {
	wb := &geometry.SolvedWorkbook{
		Metadata: ir.Metadata{Commit: "abc123"},
		Views: []geometry.SolvedView{
			{
				Type:   ir.ViewContainers,
				Title:  "Test",
				Width:  400,
				Height: 300,
				Nodes: []geometry.PositionedNode{
					{
						ID:         "svc",
						Label:      "Service",
						Plane:      ir.PlaneData,
						Role:       "service",
						Provenance: []string{"cmd/svc"},
						Rect:       geometry.Rect{X: 40, Y: 40, W: 180, H: 80},
					},
				},
			},
		},
	}

	tmpDir := t.TempDir()
	written, err := render.RenderToPrefix(wb, filepath.Join(tmpDir, "arch.drawio"), render.RenderOptions{})
	if err != nil {
		t.Fatalf("RenderToPrefix: %v", err)
	}
	if len(written) == 0 {
		t.Fatalf("expected at least 1 written file")
	}
	if _, err := os.Stat(filepath.Join(tmpDir, "arch.drawio")); err != nil {
		t.Fatalf("expected arch.drawio to exist: %v", err)
	}
}

func TestWriteDrawio_StandaloneSequencePreservesRepoAndLifelinePorts(t *testing.T) {
	doc := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "auth-seq",
			Repo:   "github.com/acme/auth-service",
			Commit: "deadc0de",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewSequence,
				Title: "Token Flow",
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "auth", Label: "Auth Service", Role: "service", Plane: ir.PlaneControl, Provenance: []string{"cmd/auth"}},
				},
				Steps: []ir.Step{
					{Order: 1, Phase: "Auth", From: "client", To: "auth", Label: "Login", Protocol: "https", Kind: ir.KindSync},
					{Order: 2, Phase: "Auth", From: "auth", To: "auth", Label: "Sign JWT", Kind: ir.KindSync},
					{Order: 3, Phase: "Auth", From: "auth", To: "client", Label: "Token", Kind: ir.KindReturn},
				},
			},
		},
	}

	wb, err := layout.SolveWorkbook(doc, nil, layout.Options{})
	if err != nil {
		t.Fatalf("SolveWorkbook: %v", err)
	}

	xmlBytes, err := render.WriteDrawio(wb, render.RenderOptions{
		Repo:   doc.Metadata.Repo,
		Commit: doc.Metadata.Commit,
	})
	if err != nil {
		t.Fatalf("WriteDrawio: %v", err)
	}
	xmlStr := string(xmlBytes)
	if !strings.Contains(xmlStr, `data-repo="github.com/acme/auth-service"`) {
		t.Fatalf("expected data-repo on sequence lifeline cells:\n%s", xmlStr)
	}
	if strings.Contains(xmlStr, "exitY=1;") || strings.Contains(xmlStr, "entryY=1;") {
		t.Fatalf("unexpected bottom-anchored exitY=1/entryY=1 on sequence edges:\n%s", xmlStr)
	}

	decoded, err := render.DecodeDiagramBytes("seq.drawio", xmlBytes)
	if err != nil {
		t.Fatalf("DecodeDiagramBytes: %v", err)
	}
	if decoded.Metadata.Repo != doc.Metadata.Repo {
		t.Fatalf("decoded.Metadata.Repo = %q, want %q", decoded.Metadata.Repo, doc.Metadata.Repo)
	}
}
