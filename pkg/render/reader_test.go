package render_test

import (
	"bytes"
	"compress/flate"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/layout"
	"github.com/amanmagar/drawctl/pkg/render"
)

func compressDrawioDesktopPayload(t *testing.T, mxGraphModelXML string) string {
	t.Helper()
	// Draw.io Desktop uses encodeURIComponent(xml) -> pako.deflateRaw -> base64.
	// Note: url.QueryEscape uses '+' for spaces while encodeURIComponent uses '%20';
	// test both '%20' (encodeURIComponent) and '+' (QueryEscape) decoding cleanly.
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

func TestDecodeDiagramBytes_UncompressedSVGAndCompressedIdentical(t *testing.T) {
	t.Parallel()

	doc := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "roundtrip",
			Repo:   "github.com/acme/roundtrip",
			Commit: "c0ffee12",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Containers",
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "gw", Label: "Gateway", Sublabel: "HTTP/gRPC", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/gw"}},
					{ID: "worker", Label: "Worker", Role: "worker", Plane: ir.PlaneData, Provenance: []string{"internal/worker"}},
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

	wb, err := layout.SolveWorkbook(doc, nil, layout.Options{})
	if err != nil {
		t.Fatalf("SolveWorkbook: %v", err)
	}

	opts := render.RenderOptions{
		Repo:   doc.Metadata.Repo,
		Commit: doc.Metadata.Commit,
	}
	rawDrawio, err := render.WriteDrawio(wb, opts)
	if err != nil {
		t.Fatalf("WriteDrawio: %v", err)
	}
	rawSVG, err := render.WriteDrawioSVG(wb, opts)
	if err != nil {
		t.Fatalf("WriteDrawioSVG: %v", err)
	}

	// Build a Draw.io Desktop compressed equivalent of rawDrawio.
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
	if err := xml.Unmarshal(rawDrawio, &parsed); err != nil {
		t.Fatalf("xml.Unmarshal(rawDrawio): %v", err)
	}

	var compBuf bytes.Buffer
	compBuf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	fmt.Fprintf(&compBuf, `<mxfile host="%s" version="1.0">`+"\n", parsed.Host)
	for _, d := range parsed.Diagrams {
		payload := compressDrawioDesktopPayload(t, strings.TrimSpace(d.Inner))
		fmt.Fprintf(&compBuf, `  <diagram id="%s" name="%s">%s</diagram>`+"\n", d.ID, d.Name, payload)
	}
	compBuf.WriteString("</mxfile>\n")
	compressedDrawio := compBuf.Bytes()

	// Also wrap compressed <mxfile> inside an SVG <svg content="..."> like Draw.io Desktop exports.
	var escapedContent bytes.Buffer
	_ = xml.EscapeText(&escapedContent, bytes.TrimSpace(compressedDrawio))
	compressedSVG := []byte(fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100" content="%s"></svg>`,
		escapedContent.String(),
	))

	decRaw, err := render.DecodeDiagramBytes("arch.drawio", rawDrawio)
	if err != nil {
		t.Fatalf("DecodeDiagramBytes(rawDrawio): %v", err)
	}
	decSVG, err := render.DecodeDiagramBytes("arch.drawio.svg", rawSVG)
	if err != nil {
		t.Fatalf("DecodeDiagramBytes(rawSVG): %v", err)
	}
	decComp, err := render.DecodeDiagramBytes("compressed.drawio", compressedDrawio)
	if err != nil {
		t.Fatalf("DecodeDiagramBytes(compressedDrawio): %v", err)
	}
	decCompSVG, err := render.DecodeDiagramBytes("compressed.drawio.svg", compressedSVG)
	if err != nil {
		t.Fatalf("DecodeDiagramBytes(compressedSVG): %v", err)
	}

	if !reflect.DeepEqual(decRaw, decSVG) {
		t.Fatalf("uncompressed .drawio vs .drawio.svg mismatch:\nraw: %+v\nsvg: %+v", decRaw, decSVG)
	}
	if !reflect.DeepEqual(decRaw, decComp) {
		t.Fatalf("uncompressed .drawio vs compressed .drawio mismatch:\nraw:  %+v\ncomp: %+v", decRaw, decComp)
	}
	if !reflect.DeepEqual(decRaw, decCompSVG) {
		t.Fatalf("uncompressed .drawio vs compressed .drawio.svg mismatch:\nraw:     %+v\ncompSVG: %+v", decRaw, decCompSVG)
	}
}

func TestReadDiagramFile_DrawioDesktopUserObjectDataAttrsAndPoints(t *testing.T) {
	t.Parallel()

	// Build a Draw.io Desktop <mxGraphModel> using <UserObject> + <object> + <mxCell>
	// with all semantic data-* attributes, Geometry, and <Array as="points">.
	modelXML := `<mxGraphModel dx="1422" dy="762" grid="1" gridSize="10" page="1" pageScale="1" pageWidth="1000" pageHeight="700">
  <root>
    <mxCell id="0"/>
    <mxCell id="1" parent="0"/>
    <UserObject id="api_gw" label="API Gateway" data-model-id="api_gw" data-plane="edge" data-role="gateway" data-provenance="[&quot;cmd/api/main.go&quot;]" data-commit="abc999" data-source-label="API Gateway">
      <mxCell style="rounded=1;whiteSpace=wrap;html=1;fillColor=#dae8fc;" vertex="1" parent="1">
        <mxGeometry x="60" y="80" width="180" height="80" as="geometry"/>
      </mxCell>
    </UserObject>
    <object id="worker_pool" label="Worker Pool" data-model-id="worker_pool" data-plane="data" data-role="worker" data-provenance="[&quot;internal/worker&quot;]" data-commit="abc999" data-source-label="Worker Pool">
      <mxCell style="rounded=1;whiteSpace=wrap;html=1;fillColor=#d5e8d4;" vertex="1" parent="1">
        <mxGeometry x="380" y="80" width="180" height="80" as="geometry"/>
      </mxCell>
    </object>
    <object id="edge_dispatch" label="Dispatch (grpc)" data-model-id="edge_dispatch" data-source-label="Dispatch (grpc)">
      <mxCell style="edgeStyle=orthogonalEdgeStyle;rounded=1;html=1;" edge="1" parent="1" source="api_gw" target="worker_pool">
        <mxGeometry relative="1" as="geometry">
          <Array as="points">
            <mxPoint x="280" y="120"/>
            <mxPoint x="280" y="140"/>
          </Array>
        </mxGeometry>
      </mxCell>
    </object>
  </root>
</mxGraphModel>`

	compressed := compressDrawioDesktopPayload(t, modelXML)
	fileContent := fmt.Sprintf(
		"<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<mxfile host=\"Electron\" version=\"24.7.17\">\n  <diagram id=\"tab_desktop\" name=\"Desktop View\">%s</diagram>\n</mxfile>\n",
		compressed,
	)

	tmpPath := filepath.Join(t.TempDir(), "desktop.drawio")
	if err := os.WriteFile(tmpPath, []byte(fileContent), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	dw, err := render.ReadDiagramFile(tmpPath)
	if err != nil {
		t.Fatalf("ReadDiagramFile: %v", err)
	}
	if dw.Host != "Electron" {
		t.Fatalf("Host = %q, want Electron", dw.Host)
	}
	if dw.Metadata.Commit != "abc999" {
		t.Fatalf("Metadata.Commit = %q, want abc999", dw.Metadata.Commit)
	}
	if len(dw.Diagrams) != 1 {
		t.Fatalf("len(Diagrams) = %d, want 1", len(dw.Diagrams))
	}
	diag := dw.Diagrams[0]
	if diag.Width != 1000 || diag.Height != 700 {
		t.Fatalf("diag dims = %dx%d, want 1000x700", diag.Width, diag.Height)
	}

	cellByID := make(map[string]render.DecodedCell, len(diag.Cells))
	for _, c := range diag.Cells {
		cellByID[c.ID] = c
	}

	gw, ok := cellByID["api_gw"]
	if !ok {
		t.Fatalf("missing decoded cell api_gw")
	}
	if gw.Value != "API Gateway" || !gw.Vertex || gw.Parent != "1" {
		t.Fatalf("unexpected api_gw cell: %+v", gw)
	}
	if gw.Geometry == nil || gw.Geometry.X != 60 || gw.Geometry.Y != 80 || gw.Geometry.Width != 180 || gw.Geometry.Height != 80 {
		t.Fatalf("unexpected api_gw geometry: %+v", gw.Geometry)
	}
	wantAttrs := map[string]string{
		"data-model-id":     "api_gw",
		"data-plane":        "edge",
		"data-role":         "gateway",
		"data-provenance":   `["cmd/api/main.go"]`,
		"data-commit":       "abc999",
		"data-source-label": "API Gateway",
	}
	for k, wantVal := range wantAttrs {
		if got := gw.DataAttrs[k]; got != wantVal {
			t.Fatalf("api_gw DataAttrs[%q] = %q, want %q", k, got, wantVal)
		}
	}

	edge, ok := cellByID["edge_dispatch"]
	if !ok {
		t.Fatalf("missing decoded edge edge_dispatch")
	}
	if !edge.Edge || edge.Source != "api_gw" || edge.Target != "worker_pool" {
		t.Fatalf("unexpected edge_dispatch: %+v", edge)
	}
	wantPts := []geometry.Point{{X: 280, Y: 120}, {X: 280, Y: 140}}
	if !reflect.DeepEqual(edge.Points, wantPts) {
		t.Fatalf("edge_dispatch Points = %+v, want %+v", edge.Points, wantPts)
	}
}

func TestReadDiagramFile_StaticCompressedFixture(t *testing.T) {
	t.Parallel()

	fixturePath := filepath.Join("testdata", "desktop_compressed.drawio")
	dw, err := render.ReadDiagramFile(fixturePath)
	if err != nil {
		t.Fatalf("ReadDiagramFile(%s): %v", fixturePath, err)
	}
	if len(dw.Diagrams) != 1 {
		t.Fatalf("len(Diagrams) = %d, want 1", len(dw.Diagrams))
	}
	var foundSvc bool
	for _, c := range dw.Diagrams[0].Cells {
		if c.ID == "ingress_svc" {
			foundSvc = true
			if c.DataAttrs["data-model-id"] != "ingress_svc" {
				t.Fatalf("missing data-model-id on ingress_svc: %+v", c.DataAttrs)
			}
			if c.DataAttrs["data-provenance"] != `["cmd/ingress"]` {
				t.Fatalf("unexpected data-provenance: %q", c.DataAttrs["data-provenance"])
			}
		}
	}
	if !foundSvc {
		t.Fatal("expected ingress_svc cell in static fixture")
	}
}

func TestDecodeDiagramBytes_ErrorCases(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		data []byte
	}{
		{
			name: "empty input",
			data: []byte("   \n"),
		},
		{
			name: "unsupported XML root",
			data: []byte(`<html><body>not a diagram</body></html>`),
		},
		{
			name: "svg missing content attribute",
			data: []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="100"></svg>`),
		},
		{
			name: "corrupt base64 in diagram",
			data: []byte(`<mxfile><diagram id="d1" name="D1">!!!not-base64!!!</diagram></mxfile>`),
		},
		{
			name: "corrupt deflate bytes in diagram",
			data: []byte(`<mxfile><diagram id="d1" name="D1">` + base64.StdEncoding.EncodeToString([]byte("invalid-deflate")) + `</diagram></mxfile>`),
		},
		{
			name: "missing mxGraphModel after decompression",
			data: []byte(`<mxfile><diagram id="d1" name="D1">` + compressDrawioDesktopPayload(t, `<notamodel/>`) + `</diagram></mxfile>`),
		},
		{
			name: "malformed XML",
			data: []byte(`<mxfile><diagram id="d1"`),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := render.DecodeDiagramBytes(tt.name, tt.data); err == nil {
				t.Fatalf("expected error for %s, got nil", tt.name)
			}
		})
	}
}
