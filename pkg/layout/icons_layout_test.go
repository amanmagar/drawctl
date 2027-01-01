package layout_test

import (
	"encoding/xml"
	"strings"
	"testing"

	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/layout"
	"github.com/amanmagar/drawctl/pkg/render"
	"github.com/amanmagar/drawctl/pkg/syncer"
)

func TestAWSIcons_LayoutValidateDrawioSVGSyncRoundTrip(t *testing.T) {
	t.Parallel()

	doc := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "AWS EKS Reference",
			Repo:   "github.com/acme/eks-infra",
			Commit: "deadbeef",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewDeployment,
				Title: "AWS Deployment",
				Nodes: []ir.Node{
					{ID: "client", Label: "Operator", Sublabel: "kubectl CLI", Role: "client", Icon: "aws:client", Plane: ir.PlaneExternal},
					{ID: "vpc", Label: "Prod VPC", Sublabel: "10.0.0.0/16", Role: "vpc", Icon: "aws_vpc", Plane: ir.PlaneData, Provenance: []string{"main.tf"}},
					{ID: "pub_sub", Label: "Public Subnets", Role: "subnet", Icon: "aws_subnet", Plane: ir.PlaneEdge, Parent: "vpc", NetworkZone: "public", Provenance: []string{"main.tf"}},
					{ID: "eks_cp", Label: "EKS Cluster", Sublabel: "aws_eks_cluster", Role: "control", Icon: "aws_eks_cluster", Plane: ir.PlaneControl, Parent: "pub_sub", Provenance: []string{"main.tf"}},
					{ID: "priv_sub", Label: "Private Subnets", Role: "subnet", Icon: "aws_subnet", Plane: ir.PlaneData, Parent: "vpc", NetworkZone: "private", Provenance: []string{"node_groups.tf"}},
					{ID: "mng", Label: "Managed Nodes", Sublabel: "aws_eks_node_group", Role: "worker", Icon: "aws_eks_node_group", Plane: ir.PlaneData, Parent: "priv_sub", Provenance: []string{"node_groups.tf"}},
					{ID: "rds", Label: "Orders DB", Sublabel: "aws_rds_cluster", Role: "database", Icon: "aws_rds_cluster", Plane: ir.PlaneState, Parent: "priv_sub", Provenance: []string{"rds.tf"}},
					{ID: "sqs", Label: "Drain Queue", Sublabel: "aws_sqs_queue", Role: "queue", Icon: "aws_sqs_queue", Plane: ir.PlaneData, Parent: "priv_sub", Provenance: []string{"karpenter.tf"}},
					{ID: "kms", Label: "KMS Key", Sublabel: "aws_kms_key", Role: "secret_store", Icon: "aws_kms_key", Plane: ir.PlaneState, Provenance: []string{"main.tf"}},
					{ID: "s3", Label: "Audit Bucket", Sublabel: "aws_s3_bucket", Role: "store", Icon: "aws_s3_bucket", Plane: ir.PlaneState, Provenance: []string{"main.tf"}},
				},
				Edges: []ir.Edge{
					{ID: "e_cli_eks", Source: "client", Target: "eks_cp", Label: "HTTPS", Protocol: "tls", Kind: ir.KindData},
					{ID: "e_eks_mng", Source: "eks_cp", Target: "mng", Label: "Register", Protocol: "https", Kind: ir.KindControl},
					{ID: "e_mng_rds", Source: "mng", Target: "rds", Label: "SQL", Protocol: "postgres", Kind: ir.KindData},
					{ID: "e_sqs_mng", Source: "sqs", Target: "mng", Label: "Interrupt", Protocol: "sqs", Kind: ir.KindAsync},
					{ID: "e_eks_kms", Source: "eks_cp", Target: "kms", Label: "Encrypt", Protocol: "kms", Kind: ir.KindConfig},
					{ID: "e_mng_s3", Source: "mng", Target: "s3", Label: "Logs", Protocol: "https", Kind: ir.KindObserve},
				},
			},
		},
	}

	wb, err := layout.SolveWorkbook(doc, nil, layout.Options{})
	if err != nil {
		t.Fatalf("SolveWorkbook() failed: %v", err)
	}
	sv := wb.Views[0]
	if rep := geometry.ValidateView(&sv); !rep.Valid() {
		t.Fatalf("ValidateView failed: %v", rep.Err())
	}

	for _, n := range sv.Nodes {
		if n.Rect.W != 60 || n.Rect.H != 60 {
			t.Fatalf("expected 60x60 icon rect for %q, got %+v", n.ID, n.Rect)
		}
		if n.LabelRect == nil {
			t.Fatalf("expected reserved bottom LabelRect for icon node %q", n.ID)
		}
		if !geometry.IsSnapped(n.Rect.X) || !geometry.IsSnapped(n.Rect.Y) || !geometry.IsSnapped(n.LabelRect.X) || !geometry.IsSnapped(n.LabelRect.Y) {
			t.Fatalf("unsnapped icon/label rect on %q: rect=%+v label=%+v", n.ID, n.Rect, *n.LabelRect)
		}
	}

	drawioBytes, err := render.WriteDrawio(wb, render.RenderOptions{Repo: doc.Metadata.Repo, Commit: doc.Metadata.Commit})
	if err != nil {
		t.Fatalf("WriteDrawio: %v", err)
	}
	xmlStr := string(drawioBytes)
	var parsed any
	if err := xml.Unmarshal(drawioBytes, &parsed); err != nil {
		t.Fatalf("invalid drawio XML: %v", err)
	}
	for _, want := range []string{
		"grIcon=mxgraph.aws4.group_vpc2",
		"resIcon=mxgraph.aws4.eks",
		`data-icon="aws:eks"`,
		`data-icon="aws:vpc"`,
		`data-icon="aws:public_subnet"`,
		`data-icon="aws:private_subnet"`,
	} {
		if !strings.Contains(xmlStr, want) {
			t.Fatalf("expected drawio XML to contain %q\nXML:\n%s", want, xmlStr)
		}
	}

	svgBytes, err := render.WriteDrawioSVG(wb, render.RenderOptions{Repo: doc.Metadata.Repo, Commit: doc.Metadata.Commit})
	if err != nil {
		t.Fatalf("WriteDrawioSVG: %v", err)
	}
	var parsedSVG any
	if err := xml.Unmarshal(svgBytes, &parsedSVG); err != nil {
		t.Fatalf("invalid SVG XML: %v", err)
	}
	if !strings.Contains(string(svgBytes), "#ED7100") || !strings.Contains(string(svgBytes), "#8C4FFF") {
		t.Fatalf("expected AWS category colors in rendered SVG")
	}

	// Verify syncer round-trips cloud icon diagrams with zero false label conflicts.
	syncRes, err := syncer.SyncBytes("aws.drawio", drawioBytes, doc, syncer.Options{Repo: doc.Metadata.Repo, Commit: doc.Metadata.Commit})
	if err != nil {
		t.Fatalf("SyncBytes: %v", err)
	}
	if len(syncRes.Conflicts) != 0 {
		t.Fatalf("expected 0 false label conflicts on icon sync round-trip, got %+v", syncRes.Conflicts)
	}
}
