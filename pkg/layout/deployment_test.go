package layout_test

import (
	"testing"

	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/layout"
)

func TestDeploymentSolver_MultiLevelNestedTopologyAndZoneGrouping(t *testing.T) {
	t.Parallel()

	doc := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "prod-infra",
			Repo:   "github.com/acme/prod-infra",
			Commit: "c0ffee12",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewDeployment,
				Title: "AWS Production Deployment",
				Nodes: []ir.Node{
					// Standalone external caller
					{ID: "internet_user", Label: "Public Users", Role: "external", Plane: ir.PlaneExternal},

					// 5-level hierarchy: cloud -> vpc -> subnets -> pod -> containers
					{ID: "aws_acct", Label: "AWS us-east-1", Role: "cloud", Plane: ir.PlaneControl, Provenance: []string{"infra/main.tf"}},
					{ID: "prod_vpc", Label: "Production VPC", Sublabel: "10.20.0.0/16", Role: "vpc", Plane: ir.PlaneData, Parent: "aws_acct", Provenance: []string{"infra/vpc.tf"}},

					{ID: "pub_subnet", Label: "Public Subnet", Sublabel: "10.20.1.0/24", Role: "subnet", Plane: ir.PlaneEdge, Parent: "prod_vpc", NetworkZone: "public", Provenance: []string{"infra/subnets.tf"}},
					{ID: "alb_node", Label: "Application LB", Sublabel: "443/tcp", Role: "gateway", Plane: ir.PlaneEdge, Parent: "pub_subnet", NetworkZone: "public", Provenance: []string{"infra/alb.tf"}},

					{ID: "priv_subnet", Label: "Private App Subnet", Sublabel: "10.20.10.0/24", Role: "subnet", Plane: ir.PlaneData, Parent: "prod_vpc", NetworkZone: "private", Provenance: []string{"infra/subnets.tf"}},
					{ID: "api_pod", Label: "API Pod", Role: "pod", Plane: ir.PlaneData, Parent: "priv_subnet", NetworkZone: "private", Provenance: []string{"deploy/k8s/api.yaml"}},
					{ID: "envoy_sidecar", Label: "Envoy Proxy", Sublabel: ":8443", Role: "proxy", Plane: ir.PlaneData, Parent: "api_pod", Provenance: []string{"deploy/k8s/api.yaml"}},
					{ID: "app_container", Label: "Core API Container", Sublabel: ":8080", Role: "service", Plane: ir.PlaneData, Parent: "api_pod", Provenance: []string{"Dockerfile"}},
					{ID: "worker_vm", Label: "Batch Worker", Role: "worker", Plane: ir.PlaneData, Parent: "priv_subnet", NetworkZone: "private", Provenance: []string{"deploy/k8s/worker.yaml"}},

					{ID: "data_subnet", Label: "Isolated Data Subnet", Sublabel: "10.20.20.0/24", Role: "subnet", Plane: ir.PlaneState, Parent: "prod_vpc", NetworkZone: "isolated", Provenance: []string{"infra/subnets.tf"}},
					{ID: "rds_pg", Label: "RDS PostgreSQL", Sublabel: "5432/tcp", Role: "database", Plane: ir.PlaneState, Parent: "data_subnet", NetworkZone: "isolated", Provenance: []string{"infra/rds.tf"}},

					// Unparented internal nodes sharing a NetworkZone -> synthesized zone container
					{ID: "prom_node", Label: "Prometheus", Sublabel: "9090/tcp", Role: "observer", Plane: ir.PlaneObservability, NetworkZone: "observability", Provenance: []string{"deploy/prom.yaml"}},

					// Standalone external dependency
					{ID: "pagerduty", Label: "PagerDuty SaaS", Role: "third_party", Plane: ir.PlaneExternal},
				},
				Edges: []ir.Edge{
					{ID: "e_user_alb", Source: "internet_user", Target: "alb_node", Label: "HTTPS :443", Protocol: "https", Kind: ir.KindData},
					{ID: "e_alb_envoy", Source: "alb_node", Target: "envoy_sidecar", Label: "mTLS :8443", Protocol: "https", Kind: ir.KindData},
					{ID: "e_envoy_app", Source: "envoy_sidecar", Target: "app_container", Label: "HTTP :8080", Protocol: "http", Kind: ir.KindSync},
					{ID: "e_app_worker", Source: "app_container", Target: "worker_vm", Label: "Queue", Protocol: "grpc", Kind: ir.KindAsync},
					{ID: "e_app_rds", Source: "app_container", Target: "rds_pg", Label: "TLS :5432", Protocol: "postgres", Kind: ir.KindData},
					{ID: "e_worker_rds", Source: "worker_vm", Target: "rds_pg", Label: "TLS :5432", Protocol: "postgres", Kind: ir.KindData},
					{ID: "e_app_prom", Source: "app_container", Target: "prom_node", Label: "Scrape :9090", Protocol: "http", Kind: ir.KindObserve},
					{ID: "e_prom_pd", Source: "prom_node", Target: "pagerduty", Label: "Alert Webhook", Protocol: "https", Kind: ir.KindObserve},
				},
			},
		},
	}

	wb, err := layout.SolveWorkbook(doc, []string{ir.ViewDeployment}, layout.Options{Detail: "full"})
	if err != nil {
		t.Fatalf("SolveWorkbook() failed: %v", err)
	}
	sv := wb.Views[0]

	rep := geometry.ValidateView(&sv)
	if !rep.Valid() {
		t.Fatalf("expected valid deployment geometry, got: %v", rep.Err())
	}

	containerByID := make(map[string]geometry.ContainerBox, len(sv.Containers))
	for _, c := range sv.Containers {
		containerByID[c.ID] = c
	}
	nodeByID := make(map[string]geometry.PositionedNode, len(sv.Nodes))
	for _, n := range sv.Nodes {
		nodeByID[n.ID] = n
	}

	// Verify 5-level containment chain.
	for _, pair := range [][2]string{
		{"prod_vpc", "aws_acct"},
		{"pub_subnet", "prod_vpc"},
		{"priv_subnet", "prod_vpc"},
		{"data_subnet", "prod_vpc"},
		{"api_pod", "priv_subnet"},
	} {
		child := containerByID[pair[0]]
		parent := containerByID[pair[1]]
		if !parent.Rect.ContainsWithPadding(child.Rect, 30, 10, 10) {
			t.Fatalf("container %q %+v not enclosed in %q %+v", pair[0], child.Rect, pair[1], parent.Rect)
		}
	}

	// Verify leaf nodes inside nested containers.
	for _, pair := range [][2]string{
		{"alb_node", "pub_subnet"},
		{"envoy_sidecar", "api_pod"},
		{"app_container", "api_pod"},
		{"worker_vm", "priv_subnet"},
		{"rds_pg", "data_subnet"},
	} {
		leaf := nodeByID[pair[0]]
		parent := containerByID[pair[1]]
		if !parent.Rect.ContainsWithPadding(leaf.Rect, 30, 10, 10) {
			t.Fatalf("leaf %q %+v not enclosed in %q %+v", pair[0], leaf.Rect, pair[1], parent.Rect)
		}
	}

	// Verify subnet zone vertical flow: public -> private -> isolated.
	pubRect := containerByID["pub_subnet"].Rect
	privRect := containerByID["priv_subnet"].Rect
	dataRect := containerByID["data_subnet"].Rect
	if !(pubRect.Bottom() < privRect.Y && privRect.Bottom() < dataRect.Y) {
		t.Fatalf("expected public (%+v) < private (%+v) < isolated (%+v) vertical flow", pubRect, privRect, dataRect)
	}

	// Verify synthesized zone container for unparented prom_node with NetworkZone="observability".
	promNode := nodeByID["prom_node"]
	if promNode.Parent == "" {
		t.Fatalf("expected prom_node with NetworkZone to be placed inside a zone container")
	}
	if _, ok := containerByID[promNode.Parent]; !ok {
		t.Fatalf("prom_node parent %q missing from containers", promNode.Parent)
	}

	// Verify protocols/labels preserved and ports distributed for dual-entry RDS node.
	rdsEntries := make(map[float64]bool)
	for _, e := range sv.Edges {
		if e.Target == "rds_pg" {
			rdsEntries[e.EntryX] = true
			if e.Protocol != "postgres" {
				t.Fatalf("edge %q protocol = %q, want postgres", e.ID, e.Protocol)
			}
		}
	}
	if len(rdsEntries) != 2 {
		t.Fatalf("expected 2 distinct entry ports on rds_pg, got %v", rdsEntries)
	}

	if sv.LegendRect == nil || len(sv.Legend) < 3 {
		t.Fatalf("expected legend generated, got items=%d rect=%v", len(sv.Legend), sv.LegendRect)
	}
}

func TestDeploymentSolver_StandaloneNodesAndNegativeChecks(t *testing.T) {
	t.Parallel()

	view := ir.View{
		Type:  ir.ViewDeployment,
		Title: "Hybrid Standalone Deployment",
		Nodes: []ir.Node{
			{ID: "cli_user", Label: "Operator CLI", Role: "client", Plane: ir.PlaneExternal},
			{ID: "edge_gw", Label: "Ingress Proxy", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/proxy"}},
			{ID: "empty_vpc", Label: "DR VPC", Role: "vpc", Plane: ir.PlaneControl, Provenance: []string{"infra/dr.tf"}},
			{ID: "standalone_db", Label: "Audit Store", Role: "database", Plane: ir.PlaneState, Provenance: []string{"infra/audit.tf"}},
		},
		Edges: []ir.Edge{
			{ID: "e1", Source: "cli_user", Target: "edge_gw", Label: "HTTPS :443", Protocol: "https", Kind: ir.KindControl},
			{ID: "e2", Source: "edge_gw", Target: "standalone_db", Label: "Write :5432", Protocol: "postgres", Kind: ir.KindData},
		},
	}

	sv, err := layout.SolveView(view, layout.Options{})
	if err != nil {
		t.Fatalf("SolveView failed: %v", err)
	}
	if rep := geometry.ValidateView(sv); !rep.Valid() {
		t.Fatalf("expected valid geometry, got: %v", rep.Err())
	}
	if len(sv.Containers) != 1 || sv.Containers[0].ID != "empty_vpc" {
		t.Fatalf("expected empty_vpc rendered as empty ContainerBox, got %+v", sv.Containers)
	}

	t.Run("negative validator rejects unsnapped container", func(t *testing.T) {
		broken := *sv
		broken.Containers = append([]geometry.ContainerBox(nil), sv.Containers...)
		broken.Containers[0].Rect.X += 5
		if rep := geometry.ValidateView(&broken); rep.Valid() {
			t.Fatalf("expected unsnapped validation failure")
		}
	})

	t.Run("negative validator rejects legend overlap", func(t *testing.T) {
		broken := *sv
		r := broken.Nodes[0].Rect
		broken.LegendRect = &r
		if rep := geometry.ValidateView(&broken); rep.Valid() {
			t.Fatalf("expected legend overlap validation failure")
		}
	})
}

func TestDeploymentSolver_DenseMultiZoneFullDetailTopology(t *testing.T) {
	t.Parallel()

	doc := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Views: []ir.View{
			{
				Type:  ir.ViewDeployment,
				Title: "Dense Multi-AZ Topology",
				Nodes: []ir.Node{
					{ID: "ext_web", Label: "Browser Users", Role: "client", Plane: ir.PlaneExternal},
					{ID: "ext_ops", Label: "SRE CLI", Role: "client", Plane: ir.PlaneExternal},
					{ID: "k8s_cluster", Label: "EKS Cluster", Role: "cluster", Plane: ir.PlaneControl, Provenance: []string{"infra/eks.tf"}},
					{ID: "ns_ingress", Label: "Ingress Namespace", Role: "namespace", Plane: ir.PlaneEdge, Parent: "k8s_cluster", NetworkZone: "public", Provenance: []string{"deploy/ingress.yaml"}},
					{ID: "ing_alb", Label: "ALB Controller", Sublabel: "443/tcp", Role: "ingress", Plane: ir.PlaneEdge, Parent: "ns_ingress", Provenance: []string{"deploy/ingress.yaml"}},
					{ID: "ing_waf", Label: "WAF Filter", Sublabel: "443/tcp", Role: "gateway", Plane: ir.PlaneEdge, Parent: "ns_ingress", Provenance: []string{"infra/waf.tf"}},
					{ID: "ns_apps", Label: "Apps Namespace", Role: "namespace", Plane: ir.PlaneData, Parent: "k8s_cluster", NetworkZone: "private", Provenance: []string{"deploy/apps.yaml"}},
					{ID: "ctrl_mgr", Label: "Operator Controller", Role: "controller", Plane: ir.PlaneControl, Parent: "ns_apps", Provenance: []string{"cmd/operator"}},
					{ID: "svc_auth", Label: "Auth Service", Sublabel: ":8081", Role: "service", Plane: ir.PlaneData, Parent: "ns_apps", Provenance: []string{"cmd/auth"}},
					{ID: "svc_orders", Label: "Orders Service", Sublabel: ":8082", Role: "service", Plane: ir.PlaneData, Parent: "ns_apps", Provenance: []string{"cmd/orders"}},
					{ID: "svc_billing", Label: "Billing Worker", Sublabel: ":8083", Role: "worker", Plane: ir.PlaneData, Parent: "ns_apps", Provenance: []string{"cmd/billing"}},
					{ID: "vault_secrets", Label: "Vault Secret Store", Role: "secret_store", Plane: ir.PlaneControl, Parent: "ns_apps", Provenance: []string{"deploy/vault.yaml"}},
					{ID: "ns_data", Label: "Data Tier", Role: "namespace", Plane: ir.PlaneState, Parent: "k8s_cluster", NetworkZone: "isolated", Provenance: []string{"infra/data.tf"}},
					{ID: "pg_orders", Label: "Orders Postgres", Sublabel: ":5432", Role: "database", Plane: ir.PlaneState, Parent: "ns_data", Provenance: []string{"infra/rds.tf"}},
					{ID: "redis_cache", Label: "Session Redis", Sublabel: ":6379", Role: "cache", Plane: ir.PlaneState, Parent: "ns_data", Provenance: []string{"infra/redis.tf"}},
					{ID: "kafka_bus", Label: "Event Bus", Sublabel: ":9092", Role: "broker", Plane: ir.PlaneData, Parent: "ns_data", Provenance: []string{"infra/msk.tf"}},
					{ID: "ext_siem", Label: "Datadog SIEM", Role: "observer", Plane: ir.PlaneExternal},
				},
				Edges: []ir.Edge{
					{ID: "e1", Source: "ext_web", Target: "ing_waf", Label: "HTTPS", Protocol: "https", Kind: ir.KindData},
					{ID: "e2", Source: "ext_ops", Target: "ctrl_mgr", Label: "KubeAPI", Protocol: "https", Kind: ir.KindControl},
					{ID: "e3", Source: "ing_waf", Target: "ing_alb", Label: "Inspect", Protocol: "https", Kind: ir.KindData},
					{ID: "e4", Source: "ing_alb", Target: "svc_auth", Label: "Auth", Protocol: "grpc", Kind: ir.KindSync},
					{ID: "e5", Source: "ing_alb", Target: "svc_orders", Label: "Orders", Protocol: "grpc", Kind: ir.KindSync},
					{ID: "e6", Source: "ctrl_mgr", Target: "vault_secrets", Label: "Rotate", Protocol: "https", Kind: ir.KindConfig},
					{ID: "e7", Source: "svc_auth", Target: "redis_cache", Label: "Session", Protocol: "redis", Kind: ir.KindData},
					{ID: "e8", Source: "svc_orders", Target: "pg_orders", Label: "SQL", Protocol: "postgres", Kind: ir.KindData},
					{ID: "e9", Source: "svc_orders", Target: "kafka_bus", Label: "Publish", Protocol: "kafka", Kind: ir.KindAsync},
					{ID: "e10", Source: "svc_billing", Target: "kafka_bus", Label: "Consume", Protocol: "kafka", Kind: ir.KindAsync},
					{ID: "e11", Source: "svc_billing", Target: "ext_siem", Label: "Audit", Protocol: "https", Kind: ir.KindObserve},
				},
			},
		},
	}

	wb, err := layout.AssembleWorkbook(doc, []string{ir.ViewDeployment}, layout.Options{Detail: "full"})
	if err != nil {
		t.Fatalf("AssembleWorkbook dense failed: %v", err)
	}
	if rep := geometry.ValidateWorkbook(wb); !rep.Valid() {
		t.Fatalf("expected zero geometry violations on dense topology, got: %v", rep.Err())
	}
}
