package icons_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/icons"
)

func TestResolve_CloudAndIaCResources(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		icon        string
		role        string
		zone        string
		label       string
		sublabel    string
		isContainer bool
		wantID      string
		wantGroup   bool
	}{
		{name: "aws eks explicit", icon: "aws_eks_cluster", wantID: "aws:eks"},
		{name: "aws vpc container", icon: "aws_vpc", isContainer: true, wantID: "aws:vpc", wantGroup: true},
		{name: "aws public subnet", icon: "aws_subnet", role: "subnet", zone: "public", label: "Public Subnets", isContainer: true, wantID: "aws:public_subnet", wantGroup: true},
		{name: "aws private subnet", icon: "aws_subnet", role: "subnet", zone: "private", label: "Private Subnets", isContainer: true, wantID: "aws:private_subnet", wantGroup: true},
		{name: "aws token in sublabel", label: "Database", sublabel: "aws_rds_cluster", wantID: "aws:rds"},
		{name: "azure aks", icon: "azurerm_kubernetes_cluster", wantID: "azure:aks"},
		{name: "azure vnet group", icon: "azurerm_virtual_network", isContainer: true, wantID: "azure:vnet", wantGroup: true},
		{name: "azure peering", icon: "azurerm_virtual_network_peering", wantID: "azure:peering"},
		{name: "azure nat", icon: "azurerm_nat_gateway", wantID: "azure:nat"},
		{name: "azure ddos", icon: "azurerm_network_ddos_protection_plan", wantID: "azure:ddos"},
		{name: "azure lock", icon: "azurerm_management_lock", wantID: "azure:lock"},
		{name: "gcp gke", icon: "google_container_cluster", wantID: "gcp:gke", wantGroup: true},
		{name: "gcp node pool", icon: "google_container_node_pool", wantID: "gcp:node_pool"},
		{name: "gcp firewall", icon: "google_compute_firewall", wantID: "gcp:firewall"},
		{name: "gcp router nat", icon: "google_compute_router_nat", wantID: "gcp:router"},
		{name: "gcp vpc group", icon: "google_compute_network", isContainer: true, wantID: "gcp:vpc", wantGroup: true},
		{name: "k8s deploy", icon: "kubernetes_deployment", wantID: "k8s:deploy"},
		{name: "cloudflare tunnel", icon: "cloudflare_tunnel", wantID: "cloudflare:tunnel"},
		{name: "terraform module", icon: "terraform", isContainer: true, wantID: "terraform", wantGroup: true},
		{name: "karpenter", icon: "karpenter", wantID: "karpenter"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spec, ok := icons.Resolve(tc.icon, tc.role, tc.zone, tc.label, tc.sublabel, nil, tc.isContainer)
			if !ok {
				t.Fatalf("Resolve() returned ok=false, want %q", tc.wantID)
			}
			if spec.ID != tc.wantID {
				t.Fatalf("Resolve().ID = %q, want %q", spec.ID, tc.wantID)
			}
			if tc.wantGroup && spec.DrawioGroupStyle == "" {
				t.Fatalf("expected non-empty DrawioGroupStyle for %q", spec.ID)
			}
			if !tc.wantGroup && spec.DrawioLeafStyle == "" {
				t.Fatalf("expected non-empty DrawioLeafStyle for %q", spec.ID)
			}
			if strings.Contains(spec.DrawioLeafStyle, "whiteSpace=wrap;") {
				t.Fatalf("pure icon leaf style for %q must omit whiteSpace=wrap;", spec.ID)
			}
		})
	}
}

func TestResolve_GenericNodeStaysBox(t *testing.T) {
	t.Parallel()
	if spec, ok := icons.Resolve("", "service", "", "Order API", "HTTP :8080", nil, false); ok {
		t.Fatalf("expected generic node to return ok=false, got %+v", spec)
	}
	if spec, ok := icons.Resolve("", "worker", "", "Site Build Engine", "Content tree, Goldmark & parser", nil, false); ok {
		t.Fatalf("expected generic worker node to return ok=false, got %+v", spec)
	}
}

func TestSVGHelpers(t *testing.T) {
	t.Parallel()
	spec, ok := icons.LookupByID("aws:vpc")
	if !ok {
		t.Fatal("missing aws:vpc")
	}
	var buf bytes.Buffer
	icons.RenderSVGGroupFrame(&buf, geometry.Rect{X: 10, Y: 10, W: 300, H: 200}, spec, "Prod VPC", "")
	if !strings.Contains(buf.String(), "Prod VPC") || !strings.Contains(buf.String(), spec.StrokeColor) {
		t.Fatalf("unexpected group SVG: %s", buf.String())
	}

	eks, ok := icons.LookupByID("aws:eks")
	if !ok {
		t.Fatal("missing aws:eks")
	}
	buf.Reset()
	icons.RenderSVGLeafIcon(&buf, geometry.Rect{X: 40, Y: 60, W: 60, H: 60}, eks, "")
	if !strings.Contains(buf.String(), eks.FillColor) {
		t.Fatalf("unexpected leaf SVG: %s", buf.String())
	}
	if uri := icons.InlineDataURI("#7B42BC", "terraform"); !strings.HasPrefix(uri, "data:image/svg+xml,") || strings.Contains(uri, ";") {
		t.Fatalf("unexpected Draw.io-safe data URI: %s", uri)
	}
}
