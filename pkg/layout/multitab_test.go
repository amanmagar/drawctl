package layout_test

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amanmagar/drawctl/internal/cli"
	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/layout"
	"github.com/amanmagar/drawctl/pkg/render"
)

func buildMultiTabFixtureIR() *ir.DiagramIR {
	return &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "edge-platform",
			Repo:   "github.com/acme/edge-platform",
			Commit: "12345678",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewContext,
				Title: "System Context",
				Nodes: []ir.Node{
					{ID: "ext_user", Label: "API Consumer", Role: "client", Plane: ir.PlaneExternal},
					{ID: "gw", Label: "Edge Gateway", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/gw"}},
					{ID: "core", Label: "Core Service", Role: "service", Plane: ir.PlaneData, Provenance: []string{"internal/core"}},
					{ID: "ext_db", Label: "Managed Postgres", Role: "database", Plane: ir.PlaneState, Provenance: []string{"infra/db.tf"}},
				},
				Edges: []ir.Edge{
					{ID: "c_e1", Source: "ext_user", Target: "gw", Label: "HTTPS", Protocol: "https", Kind: ir.KindData},
					{ID: "c_e2", Source: "gw", Target: "core", Label: "gRPC", Protocol: "grpc", Kind: ir.KindSync},
					{ID: "c_e3", Source: "core", Target: "ext_db", Label: "SQL", Protocol: "postgres", Kind: ir.KindData},
				},
			},
			{
				Type:  ir.ViewContainers,
				Title: "Runtime Containers",
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "ingress", Label: "Ingress", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/gw"}},
					{ID: "ctrl", Label: "Controller", Role: "controller", Plane: ir.PlaneControl, Provenance: []string{"internal/ctrl"}},
					{ID: "worker", Label: "Worker", Role: "worker", Plane: ir.PlaneData, Provenance: []string{"internal/worker"}},
					{ID: "store", Label: "Redis", Role: "cache", Plane: ir.PlaneState, Provenance: []string{"deploy/redis.yaml"}},
				},
				Edges: []ir.Edge{
					{ID: "ct_e1", Source: "client", Target: "ingress", Label: "HTTPS", Protocol: "https", Kind: ir.KindData},
					{ID: "ct_e2", Source: "ingress", Target: "ctrl", Label: "Authz", Protocol: "grpc", Kind: ir.KindControl},
					{ID: "ct_e3", Source: "ingress", Target: "worker", Label: "Dispatch", Protocol: "grpc", Kind: ir.KindAsync},
					{ID: "ct_e4", Source: "worker", Target: "store", Label: "Cache", Protocol: "redis", Kind: ir.KindData},
				},
			},
			{
				Type:  ir.ViewDeployment,
				Title: "Cloud Deployment",
				Nodes: []ir.Node{
					{ID: "users", Label: "Users", Role: "external", Plane: ir.PlaneExternal},
					{ID: "vpc", Label: "Prod VPC", Role: "vpc", Plane: ir.PlaneData, Provenance: []string{"infra/vpc.tf"}},
					{ID: "pub_sub", Label: "Public Subnet", Role: "subnet", Plane: ir.PlaneEdge, Parent: "vpc", NetworkZone: "public", Provenance: []string{"infra/subnets.tf"}},
					{ID: "lb", Label: "Load Balancer", Role: "gateway", Plane: ir.PlaneEdge, Parent: "pub_sub", Provenance: []string{"infra/alb.tf"}},
					{ID: "priv_sub", Label: "Private Subnet", Role: "subnet", Plane: ir.PlaneData, Parent: "vpc", NetworkZone: "private", Provenance: []string{"infra/subnets.tf"}},
					{ID: "pod_api", Label: "API Pod", Role: "service", Plane: ir.PlaneData, Parent: "priv_sub", Provenance: []string{"deploy/api.yaml"}},
					{ID: "db_sub", Label: "Data Subnet", Role: "subnet", Plane: ir.PlaneState, Parent: "vpc", NetworkZone: "isolated", Provenance: []string{"infra/subnets.tf"}},
					{ID: "rds", Label: "RDS", Role: "database", Plane: ir.PlaneState, Parent: "db_sub", Provenance: []string{"infra/rds.tf"}},
				},
				Edges: []ir.Edge{
					{ID: "d_e1", Source: "users", Target: "lb", Label: "HTTPS :443", Protocol: "https", Kind: ir.KindData},
					{ID: "d_e2", Source: "lb", Target: "pod_api", Label: "HTTP :8080", Protocol: "http", Kind: ir.KindData},
					{ID: "d_e3", Source: "pod_api", Target: "rds", Label: "TLS :5432", Protocol: "postgres", Kind: ir.KindData},
				},
			},
		},
	}
}

func TestAssembleWorkbook_OrderedMultiTabAndDrawioXML(t *testing.T) {
	t.Parallel()

	doc := buildMultiTabFixtureIR()

	// Request custom order with whitespace & duplicate entry to verify normalization.
	wb, err := layout.AssembleWorkbook(
		doc,
		[]string{" deployment ", "context", "containers", "context"},
		layout.Options{},
	)
	if err != nil {
		t.Fatalf("AssembleWorkbook() failed: %v", err)
	}
	if len(wb.Views) != 3 {
		t.Fatalf("expected 3 solved views, got %d", len(wb.Views))
	}

	wantOrder := []string{ir.ViewDeployment, ir.ViewContext, ir.ViewContainers}
	for i, want := range wantOrder {
		if wb.Views[i].Type != want {
			t.Fatalf("view[%d].Type = %q, want %q", i, wb.Views[i].Type, want)
		}
	}

	tabs := layout.TabDescriptors(wb)
	if len(tabs) != 3 {
		t.Fatalf("expected 3 tab descriptors, got %d", len(tabs))
	}
	if tabs[0].ID != "deployment_1" || tabs[1].ID != "context_2" || tabs[2].ID != "containers_3" {
		t.Fatalf("unexpected tab IDs: %+v", tabs)
	}

	xmlBytes, err := render.WriteDrawio(wb, render.RenderOptions{
		Repo:   doc.Metadata.Repo,
		Commit: doc.Metadata.Commit,
	})
	if err != nil {
		t.Fatalf("render.WriteDrawio() failed: %v", err)
	}

	type diagramTag struct {
		ID   string `xml:"id,attr"`
		Name string `xml:"name,attr"`
	}
	type mxfileDoc struct {
		Diagrams []diagramTag `xml:"diagram"`
	}
	var parsed mxfileDoc
	if err := xml.Unmarshal(xmlBytes, &parsed); err != nil {
		t.Fatalf("xml.Unmarshal failed: %v", err)
	}
	if len(parsed.Diagrams) != 3 {
		t.Fatalf("expected 3 <diagram> tabs in <mxfile>, got %d", len(parsed.Diagrams))
	}
	if parsed.Diagrams[0].ID != "deployment_1" || parsed.Diagrams[1].ID != "context_2" || parsed.Diagrams[2].ID != "containers_3" {
		t.Fatalf("unexpected <diagram> tab order: %+v", parsed.Diagrams)
	}
}

func TestComputePanelStack_SingleAndMultiPanelMetadata(t *testing.T) {
	t.Parallel()

	doc := buildMultiTabFixtureIR()

	t.Run("single view stack", func(t *testing.T) {
		wb, err := layout.AssembleWorkbook(doc, []string{ir.ViewContext}, layout.Options{})
		if err != nil {
			t.Fatalf("AssembleWorkbook failed: %v", err)
		}
		stack, err := layout.ComputePanelStack(wb, layout.PanelStackOptions{})
		if err != nil {
			t.Fatalf("ComputePanelStack failed: %v", err)
		}
		if len(stack.Panels) != 1 {
			t.Fatalf("expected 1 panel, got %d", len(stack.Panels))
		}
		p := stack.Panels[0]
		if p.OffsetX != 0 || p.OffsetY != 0 {
			t.Fatalf("expected zero offset for single panel, got (%d, %d)", p.OffsetX, p.OffsetY)
		}
		if !geometry.IsSnapped(stack.TotalWidth) || !geometry.IsSnapped(stack.TotalHeight) {
			t.Fatalf("unsnapped stack bounds: %dx%d", stack.TotalWidth, stack.TotalHeight)
		}
	})

	t.Run("multi view stacked panels are non-overlapping and grid-snapped", func(t *testing.T) {
		wb, err := layout.AssembleWorkbook(doc, []string{ir.ViewContext, ir.ViewContainers, ir.ViewDeployment}, layout.Options{})
		if err != nil {
			t.Fatalf("AssembleWorkbook failed: %v", err)
		}
		stack, err := layout.ComputePanelStack(wb, layout.PanelStackOptions{})
		if err != nil {
			t.Fatalf("ComputePanelStack failed: %v", err)
		}
		if len(stack.Panels) != 3 {
			t.Fatalf("expected 3 panels, got %d", len(stack.Panels))
		}
		if !geometry.IsSnapped(stack.TotalWidth) || !geometry.IsSnapped(stack.TotalHeight) {
			t.Fatalf("unsnapped multi-panel bounds: %dx%d", stack.TotalWidth, stack.TotalHeight)
		}

		for i, p := range stack.Panels {
			if p.Type != wb.Views[i].Type {
				t.Fatalf("panel[%d].Type = %q, want %q", i, p.Type, wb.Views[i].Type)
			}
			if !geometry.IsSnapped(p.OffsetX) || !geometry.IsSnapped(p.OffsetY) ||
				!geometry.IsSnapped(p.PanelRect.X) || !geometry.IsSnapped(p.PanelRect.Y) ||
				!geometry.IsSnapped(p.PanelRect.W) || !geometry.IsSnapped(p.PanelRect.H) {
				t.Fatalf("panel[%d] has unsnapped geometry: %+v", i, p)
			}
			if i > 0 {
				prev := stack.Panels[i-1]
				if prev.PanelRect.Overlaps(p.PanelRect) {
					t.Fatalf("panel[%d] %+v overlaps panel[%d] %+v", i-1, prev.PanelRect, i, p.PanelRect)
				}
				if p.PanelRect.Y <= prev.PanelRect.Bottom() {
					t.Fatalf("expected vertical gap between panel[%d] bottom=%d and panel[%d] y=%d", i-1, prev.PanelRect.Bottom(), i, p.PanelRect.Y)
				}
			}
		}
	})
}

func TestRenderCLI_MultiTabContextContainersDeployment(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	irPath := filepath.Join(tmpDir, "multi.ir.json")
	outPrefix := filepath.Join(tmpDir, "out", "platform")

	doc := buildMultiTabFixtureIR()
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if err := os.WriteFile(irPath, raw, 0o644); err != nil {
		t.Fatalf("os.WriteFile: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := cli.Main(
		[]string{"render", irPath, "--types", "context,containers,deployment", "-o", outPrefix},
		&stdout,
		&stderr,
	)
	if code != cli.ExitOK {
		t.Fatalf("drawctl render exit=%d, stderr=%s", code, stderr.String())
	}

	drawioBytes, err := os.ReadFile(outPrefix + ".drawio")
	if err != nil {
		t.Fatalf("read .drawio: %v", err)
	}
	xmlStr := string(drawioBytes)
	for _, want := range []string{
		`<diagram id="context_1" name="System Context"`,
		`<diagram id="containers_2" name="Runtime Containers"`,
		`<diagram id="deployment_3" name="Cloud Deployment"`,
	} {
		if !strings.Contains(xmlStr, want) {
			t.Fatalf("expected %s in emitted .drawio:\n%s", want, xmlStr)
		}
	}
}
