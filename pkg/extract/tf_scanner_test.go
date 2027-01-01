package extract_test

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/amanmagar/drawctl/pkg/extract"
	"github.com/amanmagar/drawctl/pkg/facts"
	"github.com/amanmagar/drawctl/pkg/ir"
)

func TestTFScanner_MultiProviderCompactAndFull(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	fixtureDir := filepath.Join("testdata", "tfrepo")
	absFixture, err := filepath.Abs(fixtureDir)
	if err != nil {
		t.Fatalf("filepath.Abs: %v", err)
	}

	// 1. Compact mode (default) + determinism check.
	rf1, err := extract.Extract(ctx, fixtureDir, extract.ExtractOptions{
		Now: "2026-12-28T14:30:00Z",
	})
	if err != nil {
		t.Fatalf("Extract(compact) failed: %v", err)
	}
	rf2, err := extract.Extract(ctx, fixtureDir, extract.ExtractOptions{
		Detail: "compact",
		Now:    "2026-12-28T14:30:00Z",
	})
	if err != nil {
		t.Fatalf("Extract(compact explicit) failed: %v", err)
	}

	b1, err := json.MarshalIndent(rf1, "", "  ")
	if err != nil {
		t.Fatalf("json.MarshalIndent 1: %v", err)
	}
	b2, err := json.MarshalIndent(rf2, "", "  ")
	if err != nil {
		t.Fatalf("json.MarshalIndent 2: %v", err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatalf("Terraform extraction is not deterministic across compact runs")
	}

	if !slices.Contains(rf1.Languages, "terraform") {
		t.Fatalf("expected terraform in Languages, got %v", rf1.Languages)
	}
	if rf1.Terraform == nil {
		t.Fatalf("expected non-nil TerraformFacts")
	}

	// Verify providers from required_providers + standalone provider block.
	for _, wantProvider := range []string{
		"hashicorp/aws",
		"hashicorp/google",
		"hashicorp/azurerm",
		"hashicorp/kubernetes",
		"hashicorp/helm",
		"cloudflare/cloudflare",
		"hashicorp/vault",
		"datadog",
	} {
		if !slices.Contains(rf1.Terraform.Providers, wantProvider) {
			t.Fatalf("missing provider %q in %v", wantProvider, rf1.Terraform.Providers)
		}
	}

	// Verify module extraction.
	if !slices.ContainsFunc(rf1.Terraform.Modules, func(m facts.TFModuleFact) bool {
		return m.Name == "network_core" &&
			m.Source == "./modules/vpc" &&
			m.Path == "aws_infra.tf:1"
	}) {
		t.Fatalf("missing module network_core in %+v", rf1.Terraform.Modules)
	}

	// Verify variables (sensitive flag + provenance, NO default value).
	if !slices.ContainsFunc(rf1.Terraform.Variables, func(v facts.TFVariableFact) bool {
		return v.Name == "environment" && !v.Sensitive && strings.HasPrefix(v.Path, "variables.tf:")
	}) {
		t.Fatalf("missing non-sensitive variable environment in %+v", rf1.Terraform.Variables)
	}
	if !slices.ContainsFunc(rf1.Terraform.Variables, func(v facts.TFVariableFact) bool {
		return v.Name == "db_password" && v.Sensitive && strings.HasPrefix(v.Path, "variables.tf:")
	}) {
		t.Fatalf("missing sensitive variable db_password in %+v", rf1.Terraform.Variables)
	}

	// Verify outputs.
	if !slices.ContainsFunc(rf1.Terraform.Outputs, func(o facts.TFOutputFact) bool {
		return o.Name == "cluster_endpoint" && !o.Sensitive && strings.HasPrefix(o.Path, "variables.tf:")
	}) || !slices.ContainsFunc(rf1.Terraform.Outputs, func(o facts.TFOutputFact) bool {
		return o.Name == "db_connection_secret" && o.Sensitive && strings.HasPrefix(o.Path, "variables.tf:")
	}) {
		t.Fatalf("missing expected Terraform outputs in %+v", rf1.Terraform.Outputs)
	}

	// Verify OpenTofu (.tofu) resource + data source + provenance HasPath.
	if !slices.ContainsFunc(rf1.Terraform.Resources, func(r facts.TFResourceFact) bool {
		return r.Address == "aws_s3_bucket.tofu_artifacts" && r.Path == "open_tofu.tofu:1"
	}) {
		t.Fatalf("missing .tofu resource aws_s3_bucket.tofu_artifacts in %+v", rf1.Terraform.Resources)
	}
	if !slices.ContainsFunc(rf1.Terraform.Resources, func(r facts.TFResourceFact) bool {
		return r.Address == "data.aws_caller_identity.current" && r.Role == "data_source"
	}) {
		t.Fatalf("missing data.aws_caller_identity.current in %+v", rf1.Terraform.Resources)
	}
	for _, r := range rf1.Terraform.Resources {
		if !rf1.HasPath(r.Path) {
			t.Fatalf("RepoFacts.HasPath(%q) returned false for resource %s", r.Path, r.Address)
		}
	}

	// Verify DependsOn, References, NetworkZone inference, and Layer 2 classifications.
	assertTFResource(t, rf1.Terraform.Resources, "aws_subnet.public_a", func(r facts.TFResourceFact) bool {
		return r.NetworkZone == "public" && r.Plane == ir.PlaneEdge && r.Role == "subnet"
	})
	assertTFResource(t, rf1.Terraform.Resources, "aws_subnet.private_a", func(r facts.TFResourceFact) bool {
		return r.NetworkZone == "private" && r.Plane == ir.PlaneEdge && r.Role == "subnet"
	})
	assertTFResource(t, rf1.Terraform.Resources, "aws_db_instance.postgres", func(r facts.TFResourceFact) bool {
		return r.Plane == ir.PlaneState &&
			r.Role == "database" &&
			r.NetworkZone == "private" &&
			slices.Contains(r.DependsOn, "aws_kms_key.app") &&
			slices.Contains(r.References, "aws_subnet.private_a") &&
			slices.Contains(r.References, "var.db_password")
	})
	assertTFResource(t, rf1.Terraform.Resources, "google_cloud_run_service.api", func(r facts.TFResourceFact) bool {
		return r.Provider == "google" && r.Plane == ir.PlaneData && r.Role == "serverless" &&
			slices.Contains(r.DependsOn, "google_secret_manager_secret.stripe")
	})
	assertTFResource(t, rf1.Terraform.Resources, "azurerm_kubernetes_cluster.aks", func(r facts.TFResourceFact) bool {
		return r.Provider == "azurerm" && r.Plane == ir.PlaneData && r.Role == "cluster"
	})
	assertTFResource(t, rf1.Terraform.Resources, "helm_release.ingress_nginx", func(r facts.TFResourceFact) bool {
		return r.Provider == "helm" && r.Plane == ir.PlaneData && r.Role == "service"
	})
	assertTFResource(t, rf1.Terraform.Resources, "cloudflare_workers_script.edge_auth", func(r facts.TFResourceFact) bool {
		return r.Provider == "cloudflare" && r.Plane == ir.PlaneData && r.Role == "serverless"
	})
	assertTFResource(t, rf1.Terraform.Resources, "datadog_monitor.api_latency", func(r facts.TFResourceFact) bool {
		return r.Provider == "datadog" && r.Plane == ir.PlaneObservability && r.Role == "observability"
	})
	assertTFResource(t, rf1.Terraform.Resources, "custom_service_iam_binding.internal", func(r facts.TFResourceFact) bool {
		return r.Provider == "custom" && r.Plane == ir.PlaneControl && r.BindingKind == "iam"
	})

	// Verify Zero-Loss Binding Promotion into RepoFacts.Bindings.
	wantBindings := []struct {
		kind   string
		source string
		target string
	}{
		{kind: "iam", source: "aws_iam_role.eks_node", target: "aws_iam_policy.secrets_read"},
		{kind: "security_group", source: "aws_security_group.alb", target: "aws_security_group.app"},
		{kind: "route", source: "aws_subnet.private_a", target: "aws_route_table.private"},
		{kind: "listener", source: "aws_lb.public", target: "aws_lb_target_group.app"},
		{kind: "listener", source: "aws_lb_target_group_attachment.app", target: "aws_lb_target_group.app"},
		{kind: "iam", source: "google_service_account.cloud_run_sa", target: "google_project_iam_member.run_secret_accessor"},
		{kind: "security_group", source: "0.0.0.0/0", target: "google_compute_network.main"},
		{kind: "security_group", source: "azurerm_network_security_group.aks", target: "azurerm_subnet.aks"},
		{kind: "iam", source: "azurerm_role_assignment.aks_acr", target: "azurerm_kubernetes_cluster.aks"},
		{kind: "route", source: "cloudflare_zone.primary", target: "aws_lb.public"},
		{kind: "secret_ref", source: "aws_db_instance.postgres", target: "db_password"},
		{kind: "secret_ref", source: "aws_lambda_function.worker", target: "aws_secretsmanager_secret.db"},
		{kind: "secret_ref", source: "aws_lambda_function.worker", target: "api_secret_token"},
	}
	for _, wb := range wantBindings {
		if !slices.ContainsFunc(rf1.Bindings, func(b facts.BindingFact) bool {
			return b.Kind == wb.kind &&
				((b.Source == wb.source && b.Target == wb.target) ||
					(b.Source == wb.target && b.Target == wb.source))
		}) {
			t.Fatalf("missing promoted binding %+v in %+v", wb, rf1.Bindings)
		}
	}

	// Verify listener endpoints & ports on LB listener.
	if !slices.ContainsFunc(rf1.Listeners, func(l facts.EndpointFact) bool {
		return l.Component == "aws_lb.public" && l.Port == "443" && l.Protocol == "https"
	}) {
		t.Fatalf("missing aws_lb.public listener endpoint on 443/https in %+v", rf1.Listeners)
	}

	// Verify SecretRefs for sensitive vars, cloud secret stores, KMS, K8s secret, and Vault.
	for _, wantSec := range []struct {
		name     string
		kind     string
		consumer string
	}{
		{name: "db_password", kind: "tf_sensitive_var", consumer: "aws_db_instance.postgres"},
		{name: "api_secret_token", kind: "tf_sensitive_var", consumer: "aws_lambda_function.worker"},
		{name: "aws_secretsmanager_secret.db", kind: "secret_store", consumer: "aws_lambda_function.worker"},
		{name: "aws_ssm_parameter.api_key", kind: "secret_store"},
		{name: "aws_kms_key.app", kind: "kms", consumer: "aws_eks_cluster.main"},
		{name: "google_secret_manager_secret.stripe", kind: "secret_store"},
		{name: "google_kms_crypto_key.gcp_kms", kind: "kms"},
		{name: "azurerm_key_vault.main", kind: "secret_store"},
		{name: "azurerm_key_vault_secret.db_conn", kind: "secret_store"},
		{name: "kubernetes_secret_v1.app_env", kind: "secret_store"},
		{name: "vault_generic_secret.runtime", kind: "secret_store"},
	} {
		if !slices.ContainsFunc(rf1.Secrets, func(sec facts.SecretRef) bool {
			if sec.Name != wantSec.name || sec.Kind != wantSec.kind || !sec.Sensitive {
				return false
			}
			if wantSec.consumer != "" && !slices.Contains(sec.Consumers, wantSec.consumer) {
				return false
			}
			return true
		}) {
			t.Fatalf("missing SecretRef %+v in %+v", wantSec, rf1.Secrets)
		}
	}

	// Compact mode MUST NOT materialize tf_binding_resource entries into Workloads.
	if slices.ContainsFunc(rf1.Workloads, func(w facts.WorkloadFact) bool {
		return w.Kind == "tf_binding_resource"
	}) {
		t.Fatalf("compact mode should not emit tf_binding_resource workloads, got %+v", rf1.Workloads)
	}

	// 2. Full mode MUST materialize binding resources as explicit tf_binding_resource Workloads.
	rfFull, err := extract.Extract(ctx, fixtureDir, extract.ExtractOptions{
		Detail: "full",
		Now:    "2026-12-28T14:30:00Z",
	})
	if err != nil {
		t.Fatalf("Extract(full) failed: %v", err)
	}

	for _, wantBindingNode := range []string{
		"aws_iam_role_policy_attachment.eks_secrets",
		"aws_vpc_security_group_ingress_rule.app_from_alb",
		"aws_route_table_association.private_a",
		"aws_lb_listener.https",
		"google_compute_firewall.allow_https",
		"azurerm_role_assignment.aks_acr",
		"cloudflare_ruleset.waf",
	} {
		if !slices.ContainsFunc(rfFull.Workloads, func(w facts.WorkloadFact) bool {
			return w.Kind == "tf_binding_resource" && w.Name == wantBindingNode
		}) {
			t.Fatalf("full mode missing explicit binding workload %q in %+v", wantBindingNode, rfFull.Workloads)
		}
	}
	if rfFull.Summary.WorkloadsCount <= rf1.Summary.WorkloadsCount {
		t.Fatalf("expected full mode WorkloadsCount (%d) > compact mode (%d)", rfFull.Summary.WorkloadsCount, rf1.Summary.WorkloadsCount)
	}

	// 3. Secret-Leakage Canary Redline Check across BOTH compact and full outputs.
	fullJSON, err := json.MarshalIndent(rfFull, "", "  ")
	if err != nil {
		t.Fatalf("json.MarshalIndent full: %v", err)
	}

	canaries := []string{
		"CANARY_TF_SENSITIVE_DEFAULT_9911",
		"CANARY_TF_SENSITIVE_TOKEN_8822",
		"CANARY_TF_SSM_VALUE_7733",
		"CANARY_TF_KEYVAULT_VALUE_6644",
		"CANARY_TF_K8S_SECRET_5555",
		"CANARY_TF_VAULT_SECRET_4466",
		"CANARY_TFVARS_BLOCKED_1111",
		"CANARY_TFVARS_BLOCKED_1112",
		"CANARY_TFVARS_JSON_BLOCKED_2222",
		"CANARY_TFSTATE_BLOCKED_3333",
		absFixture,
		"/Users/",
		"/tmp/",
		"/var/folders/",
	}

	for mode, payload := range map[string]string{
		"compact": string(b1),
		"full":    string(fullJSON),
	} {
		for _, canary := range canaries {
			if strings.Contains(payload, canary) {
				t.Fatalf("REDLINE VIOLATION (%s): RepoFacts leaked forbidden string %q", mode, canary)
			}
		}
	}
}

func TestClassifyTFResource_ExtensibilityAndFallback(t *testing.T) {
	t.Parallel()

	// Verify built-in profile prefixes are registered.
	profiles := extract.RegisteredProviderProfiles()
	for _, want := range []string{"aws", "azurerm", "cloudflare", "google", "helm", "kubernetes"} {
		if !slices.Contains(profiles, want) {
			t.Fatalf("expected provider profile %q in %v", want, profiles)
		}
	}

	// Register a custom provider profile and verify ClassifyTFResource picks it up.
	extract.RegisterProviderProfile(customTestProfile{})
	clsCustom := extract.ClassifyTFResource("acme_edge_router", false)
	if clsCustom.Plane != ir.PlaneEdge || clsCustom.Role != "gateway" || clsCustom.BindingKind != "route" {
		t.Fatalf("unexpected custom profile classification: %+v", clsCustom)
	}

	tests := []struct {
		name        string
		resType     string
		isData      bool
		wantPlane   string
		wantBinding string
		wantSecret  bool
	}{
		{
			name:        "generic iam heuristic",
			resType:     "okta_app_group_iam_assignment",
			wantPlane:   ir.PlaneControl,
			wantBinding: "iam",
		},
		{
			name:        "generic firewall heuristic",
			resType:     "digitalocean_firewall",
			wantPlane:   ir.PlaneEdge,
			wantBinding: "security_group",
		},
		{
			name:        "generic route attachment heuristic",
			resType:     "alicloud_route_table_attachment",
			wantPlane:   ir.PlaneEdge,
			wantBinding: "route",
		},
		{
			name:       "generic vault secret store",
			resType:    "vault_kv_secret_v2",
			wantPlane:  ir.PlaneControl,
			wantSecret: true,
		},
		{
			name:      "generic database heuristic",
			resType:   "aiven_pg_database",
			wantPlane: ir.PlaneState,
		},
		{
			name:      "generic data source fallback",
			resType:   "external_program",
			isData:    true,
			wantPlane: ir.PlaneControl,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extract.ClassifyTFResource(tt.resType, tt.isData)
			if got.Plane != tt.wantPlane {
				t.Errorf("Plane = %q, want %q (got %+v)", got.Plane, tt.wantPlane, got)
			}
			if got.BindingKind != tt.wantBinding {
				t.Errorf("BindingKind = %q, want %q (got %+v)", got.BindingKind, tt.wantBinding, got)
			}
			if got.IsSecretStore != tt.wantSecret {
				t.Errorf("IsSecretStore = %v, want %v (got %+v)", got.IsSecretStore, tt.wantSecret, got)
			}
		})
	}
}

func TestTFScanner_LocalsModuleRefsAndErrors(t *testing.T) {
	t.Parallel()

	t.Run("locals expansion, module secret consumer, internal alb", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		writeTestFile(t, filepath.Join(repo, "main.tf"), `
variable "admin_token" {
  sensitive = true
  default   = "CANARY_LOCAL_VAR_TEST_0001"
}

locals {
  vpc_ref = aws_vpc.core.id
}

resource "aws_vpc" "core" {
  cidr_block = "10.1.0.0/16"
}

resource "aws_lb" "internal_api" {
  internal = true
  vpc_id   = local.vpc_ref
}

module "billing" {
  source = "./modules/billing"
  vpc_id = local.vpc_ref
  token  = var.admin_token
}
`)
		rf, err := extract.Extract(context.Background(), repo, extract.ExtractOptions{
			Now: "2026-12-28T14:30:00Z",
		})
		if err != nil {
			t.Fatalf("Extract failed: %v", err)
		}

		raw, _ := json.Marshal(rf)
		if strings.Contains(string(raw), "CANARY_LOCAL_VAR_TEST_0001") {
			t.Fatalf("leaked sensitive variable default into RepoFacts")
		}

		assertTFResource(t, rf.Terraform.Resources, "aws_lb.internal_api", func(r facts.TFResourceFact) bool {
			return r.NetworkZone == "private" && slices.Contains(r.References, "local.vpc_ref")
		})

		if !slices.ContainsFunc(rf.Dependencies, func(d facts.DependencyEdge) bool {
			return d.From == "aws_lb.internal_api" && d.To == "aws_vpc.core"
		}) {
			t.Fatalf("expected expanded local dependency aws_lb.internal_api -> aws_vpc.core in %+v", rf.Dependencies)
		}
		if !slices.ContainsFunc(rf.Secrets, func(s facts.SecretRef) bool {
			return s.Name == "admin_token" && slices.Contains(s.Consumers, "module.billing")
		}) {
			t.Fatalf("expected module.billing to consume admin_token in %+v", rf.Secrets)
		}
	})

	t.Run("invalid HCL returns error", func(t *testing.T) {
		t.Parallel()
		repo := t.TempDir()
		writeTestFile(t, filepath.Join(repo, "broken.tf"), `resource "aws_vpc" "bad" {`)

		_, err := extract.Extract(context.Background(), repo, extract.ExtractOptions{})
		if err == nil {
			t.Fatalf("expected error for invalid HCL syntax, got nil")
		}
	})
}

type customTestProfile struct{}

func (customTestProfile) Prefix() string { return "acme" }

func (customTestProfile) Classify(resType string, _ bool) (extract.TFResourceClassification, bool) {
	if resType == "acme_edge_router" {
		return extract.TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "gateway",
			NetworkZone: "edge",
			BindingKind: "route",
		}, true
	}
	return extract.TFResourceClassification{}, false
}

func assertTFResource(t *testing.T, resources []facts.TFResourceFact, addr string, pred func(facts.TFResourceFact) bool) {
	t.Helper()
	for _, r := range resources {
		if r.Address == addr {
			if !pred(r) {
				t.Fatalf("TFResource %q failed predicate: %+v", addr, r)
			}
			return
		}
	}
	t.Fatalf("TFResource %q not found in %+v", addr, resources)
}
