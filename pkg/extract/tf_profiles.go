package extract

import (
	"slices"
	"strings"
	"sync"

	"github.com/amanmagar/drawctl/pkg/ir"
)

// TFResourceClassification describes the architectural classification of a
// Terraform or OpenTofu resource or data source type.
type TFResourceClassification struct {
	Plane         string
	Role          string
	NetworkZone   string
	BindingKind   string
	IsSecretStore bool
	SecretKind    string
}

// TFProviderProfile maps provider-specific resource types to architectural classifications.
type TFProviderProfile interface {
	Prefix() string
	Classify(resType string, isData bool) (TFResourceClassification, bool)
}

type funcProviderProfile struct {
	prefix   string
	classify func(resType string, isData bool) (TFResourceClassification, bool)
}

func (p funcProviderProfile) Prefix() string {
	return p.prefix
}

func (p funcProviderProfile) Classify(resType string, isData bool) (TFResourceClassification, bool) {
	return p.classify(resType, isData)
}

var (
	tfProfileMu sync.RWMutex
	tfProfiles  = map[string]TFProviderProfile{}
)

func init() {
	RegisterProviderProfile(funcProviderProfile{prefix: "aws", classify: classifyAWSResource})
	RegisterProviderProfile(funcProviderProfile{prefix: "google", classify: classifyGoogleResource})
	RegisterProviderProfile(funcProviderProfile{prefix: "azurerm", classify: classifyAzurermResource})
	RegisterProviderProfile(funcProviderProfile{prefix: "kubernetes", classify: classifyKubernetesResource})
	RegisterProviderProfile(funcProviderProfile{prefix: "helm", classify: classifyHelmResource})
	RegisterProviderProfile(funcProviderProfile{prefix: "cloudflare", classify: classifyCloudflareResource})
}

// RegisterProviderProfile registers a Terraform/OpenTofu provider classification profile.
func RegisterProviderProfile(p TFProviderProfile) {
	if p == nil {
		return
	}
	prefix := normalizeTFPrefix(p.Prefix())
	if prefix == "" {
		return
	}
	tfProfileMu.Lock()
	defer tfProfileMu.Unlock()
	tfProfiles[prefix] = p
}

// RegisteredProviderProfiles returns the sorted list of registered provider prefixes.
func RegisteredProviderProfiles() []string {
	tfProfileMu.RLock()
	defer tfProfileMu.RUnlock()
	out := make([]string, 0, len(tfProfiles))
	for k := range tfProfiles {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// ClassifyTFResource classifies a Terraform resource or data source type using
// registered provider profiles and falls back to generic provider-agnostic heuristics.
func ClassifyTFResource(resType string, isData bool) TFResourceClassification {
	normType := strings.ToLower(strings.TrimSpace(resType))
	prefix := tfProviderPrefix(normType)

	if prefix != "" {
		tfProfileMu.RLock()
		profile, ok := tfProfiles[prefix]
		tfProfileMu.RUnlock()
		if ok {
			if cls, matched := profile.Classify(normType, isData); matched {
				return cls
			}
		}
	}

	return classifyGenericHeuristic(normType, isData)
}

func normalizeTFPrefix(prefix string) string {
	p := strings.ToLower(strings.TrimSpace(prefix))
	return strings.TrimSuffix(p, "_")
}

func tfProviderPrefix(resType string) string {
	norm := strings.ToLower(strings.TrimSpace(resType))
	if idx := strings.IndexByte(norm, '_'); idx > 0 {
		return norm[:idx]
	}
	return norm
}

func classifyAWSResource(resType string, isData bool) (TFResourceClassification, bool) {
	switch resType {
	// Secrets & KMS
	case "aws_secretsmanager_secret", "aws_secretsmanager_secret_version", "aws_ssm_parameter":
		return TFResourceClassification{
			Plane:         ir.PlaneControl,
			Role:          "secret_store",
			IsSecretStore: true,
			SecretKind:    "secret_store",
		}, true
	case "aws_kms_key", "aws_kms_alias":
		return TFResourceClassification{
			Plane:         ir.PlaneControl,
			Role:          "kms",
			IsSecretStore: true,
			SecretKind:    "kms",
		}, true
	case "aws_secretsmanager_secret_policy", "aws_kms_key_policy":
		return TFResourceClassification{
			Plane:       ir.PlaneControl,
			Role:        "iam",
			BindingKind: "iam",
		}, true

	// Network & Zones
	case "aws_vpc":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "vpc",
			NetworkZone: "vpc",
		}, true
	case "aws_subnet":
		return TFResourceClassification{
			Plane: ir.PlaneEdge,
			Role:  "subnet",
		}, true
	case "aws_internet_gateway", "aws_nat_gateway", "aws_egress_only_internet_gateway":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "gateway",
			NetworkZone: "public",
		}, true
	case "aws_vpc_endpoint":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "gateway",
			NetworkZone: "private",
		}, true

	// Routing & Associations (promoted bindings)
	case "aws_route_table", "aws_route", "aws_route_table_association",
		"aws_main_route_table_association", "aws_vpc_peering_connection",
		"aws_ec2_transit_gateway_vpc_attachment":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "route",
			BindingKind: "route",
		}, true

	// Security Groups & Network ACLs (promoted bindings)
	case "aws_security_group", "aws_security_group_rule",
		"aws_vpc_security_group_ingress_rule", "aws_vpc_security_group_egress_rule",
		"aws_network_acl", "aws_network_acl_rule":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "security_group",
			BindingKind: "security_group",
		}, true

	// Load Balancing, Listeners & Edge Ingress
	case "aws_lb", "aws_alb":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "load_balancer",
			NetworkZone: "public",
		}, true
	case "aws_lb_target_group", "aws_alb_target_group":
		return TFResourceClassification{
			Plane: ir.PlaneEdge,
			Role:  "load_balancer",
		}, true
	case "aws_lb_listener", "aws_lb_listener_rule", "aws_lb_target_group_attachment",
		"aws_alb_listener", "aws_alb_listener_rule", "aws_alb_target_group_attachment":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "listener",
			BindingKind: "listener",
		}, true
	case "aws_cloudfront_distribution", "aws_api_gateway_rest_api", "aws_apigatewayv2_api":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "ingress",
			NetworkZone: "edge",
		}, true
	case "aws_route53_zone", "aws_route53_record":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "dns",
			NetworkZone: "edge",
		}, true
	case "aws_wafv2_web_acl", "aws_wafv2_web_acl_association":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "waf",
			NetworkZone: "edge",
			BindingKind: "security_group",
		}, true

	// IAM (promoted bindings)
	case "aws_iam_role", "aws_iam_policy", "aws_iam_user", "aws_iam_group",
		"aws_iam_instance_profile", "aws_iam_openid_connect_provider",
		"aws_iam_role_policy", "aws_iam_role_policy_attachment",
		"aws_iam_policy_attachment", "aws_iam_user_policy_attachment",
		"aws_iam_group_policy_attachment", "aws_iam_policy_document":
		return TFResourceClassification{
			Plane:       ir.PlaneControl,
			Role:        "iam",
			BindingKind: "iam",
		}, true

	// Compute & Clusters
	case "aws_eks_cluster", "aws_eks_node_group", "aws_ecs_cluster":
		return TFResourceClassification{
			Plane:       ir.PlaneData,
			Role:        "cluster",
			NetworkZone: "private",
		}, true
	case "aws_ecs_service", "aws_ecs_task_definition":
		return TFResourceClassification{
			Plane:       ir.PlaneData,
			Role:        "service",
			NetworkZone: "private",
		}, true
	case "aws_lambda_function":
		return TFResourceClassification{
			Plane: ir.PlaneData,
			Role:  "serverless",
		}, true
	case "aws_lambda_permission":
		return TFResourceClassification{
			Plane:       ir.PlaneControl,
			Role:        "iam",
			BindingKind: "iam",
		}, true
	case "aws_lambda_event_source_mapping":
		return TFResourceClassification{
			Plane:       ir.PlaneControl,
			Role:        "route",
			BindingKind: "route",
		}, true
	case "aws_instance", "aws_launch_template", "aws_autoscaling_group":
		return TFResourceClassification{
			Plane:       ir.PlaneData,
			Role:        "compute",
			NetworkZone: "private",
		}, true

	// State, Databases, Storage & Queues
	case "aws_db_instance", "aws_rds_cluster", "aws_rds_cluster_instance",
		"aws_dynamodb_table":
		return TFResourceClassification{
			Plane:       ir.PlaneState,
			Role:        "database",
			NetworkZone: "private",
		}, true
	case "aws_elasticache_cluster", "aws_elasticache_replication_group":
		return TFResourceClassification{
			Plane:       ir.PlaneState,
			Role:        "cache",
			NetworkZone: "private",
		}, true
	case "aws_s3_bucket", "aws_efs_file_system", "aws_ebs_volume":
		return TFResourceClassification{
			Plane: ir.PlaneState,
			Role:  "storage",
		}, true
	case "aws_s3_bucket_policy", "aws_s3_bucket_public_access_block":
		return TFResourceClassification{
			Plane:       ir.PlaneControl,
			Role:        "iam",
			BindingKind: "iam",
		}, true
	case "aws_sqs_queue", "aws_sns_topic", "aws_kinesis_stream", "aws_msk_cluster":
		return TFResourceClassification{
			Plane: ir.PlaneData,
			Role:  "queue",
		}, true
	case "aws_sns_topic_subscription", "aws_cloudwatch_event_target":
		return TFResourceClassification{
			Plane:       ir.PlaneControl,
			Role:        "route",
			BindingKind: "route",
		}, true

	// Observability
	case "aws_cloudwatch_log_group", "aws_cloudwatch_metric_alarm",
		"aws_cloudwatch_dashboard", "aws_xray_sampling_rule":
		return TFResourceClassification{
			Plane: ir.PlaneObservability,
			Role:  "observability",
		}, true
	}

	if isData {
		switch resType {
		case "aws_caller_identity", "aws_region", "aws_availability_zones", "aws_ami", "aws_partition":
			return TFResourceClassification{
				Plane: ir.PlaneControl,
				Role:  "data_source",
			}, true
		}
	}

	return TFResourceClassification{}, false
}

func classifyGoogleResource(resType string, isData bool) (TFResourceClassification, bool) {
	switch resType {
	// Secrets & KMS
	case "google_secret_manager_secret", "google_secret_manager_secret_version":
		return TFResourceClassification{
			Plane:         ir.PlaneControl,
			Role:          "secret_store",
			IsSecretStore: true,
			SecretKind:    "secret_store",
		}, true
	case "google_kms_crypto_key", "google_kms_key_ring":
		return TFResourceClassification{
			Plane:         ir.PlaneControl,
			Role:          "kms",
			IsSecretStore: true,
			SecretKind:    "kms",
		}, true

	// Network & Zones
	case "google_compute_network":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "vpc",
			NetworkZone: "vpc",
		}, true
	case "google_compute_subnetwork":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "subnet",
			NetworkZone: "private",
		}, true
	case "google_compute_firewall":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "security_group",
			BindingKind: "security_group",
		}, true
	case "google_compute_router", "google_compute_router_nat",
		"google_compute_route", "google_vpc_access_connector":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "route",
			BindingKind: "route",
		}, true

	// Edge / Load Balancing / DNS
	case "google_compute_forwarding_rule", "google_compute_global_forwarding_rule",
		"google_compute_target_http_proxy", "google_compute_target_https_proxy",
		"google_compute_url_map":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "listener",
			BindingKind: "listener",
		}, true
	case "google_compute_backend_service", "google_compute_global_address":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "load_balancer",
			NetworkZone: "public",
		}, true
	case "google_dns_managed_zone", "google_dns_record_set":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "dns",
			NetworkZone: "edge",
		}, true

	// IAM
	case "google_project_iam_member", "google_project_iam_binding", "google_project_iam_policy",
		"google_service_account", "google_service_account_iam_member",
		"google_service_account_iam_binding", "google_storage_bucket_iam_member",
		"google_secret_manager_secret_iam_member", "google_cloud_run_service_iam_member",
		"google_cloud_run_v2_service_iam_member", "google_iam_policy":
		return TFResourceClassification{
			Plane:       ir.PlaneControl,
			Role:        "iam",
			BindingKind: "iam",
		}, true

	// Compute & Serverless
	case "google_container_cluster", "google_container_node_pool":
		return TFResourceClassification{
			Plane:       ir.PlaneData,
			Role:        "cluster",
			NetworkZone: "private",
		}, true
	case "google_cloud_run_service", "google_cloud_run_v2_service",
		"google_cloudfunctions_function", "google_cloudfunctions2_function":
		return TFResourceClassification{
			Plane: ir.PlaneData,
			Role:  "serverless",
		}, true
	case "google_compute_instance", "google_compute_instance_template":
		return TFResourceClassification{
			Plane:       ir.PlaneData,
			Role:        "compute",
			NetworkZone: "private",
		}, true

	// State & Storage & Messaging
	case "google_sql_database_instance", "google_sql_database",
		"google_spanner_instance", "google_bigquery_dataset":
		return TFResourceClassification{
			Plane:       ir.PlaneState,
			Role:        "database",
			NetworkZone: "private",
		}, true
	case "google_redis_instance":
		return TFResourceClassification{
			Plane:       ir.PlaneState,
			Role:        "cache",
			NetworkZone: "private",
		}, true
	case "google_storage_bucket":
		return TFResourceClassification{
			Plane: ir.PlaneState,
			Role:  "storage",
		}, true
	case "google_pubsub_topic", "google_pubsub_subscription":
		return TFResourceClassification{
			Plane: ir.PlaneData,
			Role:  "queue",
		}, true

	// Observability
	case "google_monitoring_alert_policy", "google_monitoring_dashboard",
		"google_logging_project_sink":
		return TFResourceClassification{
			Plane: ir.PlaneObservability,
			Role:  "observability",
		}, true
	}

	if isData && (resType == "google_client_config" || resType == "google_project") {
		return TFResourceClassification{
			Plane: ir.PlaneControl,
			Role:  "data_source",
		}, true
	}

	return TFResourceClassification{}, false
}

func classifyAzurermResource(resType string, isData bool) (TFResourceClassification, bool) {
	switch resType {
	// Secrets & KMS
	case "azurerm_key_vault", "azurerm_key_vault_secret":
		return TFResourceClassification{
			Plane:         ir.PlaneControl,
			Role:          "secret_store",
			IsSecretStore: true,
			SecretKind:    "secret_store",
		}, true
	case "azurerm_key_vault_key":
		return TFResourceClassification{
			Plane:         ir.PlaneControl,
			Role:          "kms",
			IsSecretStore: true,
			SecretKind:    "kms",
		}, true
	case "azurerm_key_vault_access_policy":
		return TFResourceClassification{
			Plane:       ir.PlaneControl,
			Role:        "iam",
			BindingKind: "iam",
		}, true

	// Resource Group & Network
	case "azurerm_resource_group":
		return TFResourceClassification{
			Plane: ir.PlaneControl,
			Role:  "namespace",
		}, true
	case "azurerm_virtual_network":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "vpc",
			NetworkZone: "vpc",
		}, true
	case "azurerm_subnet":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "subnet",
			NetworkZone: "private",
		}, true
	case "azurerm_network_security_group", "azurerm_network_security_rule",
		"azurerm_subnet_network_security_group_association":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "security_group",
			BindingKind: "security_group",
		}, true
	case "azurerm_route_table", "azurerm_route",
		"azurerm_subnet_route_table_association", "azurerm_virtual_network_peering":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "route",
			BindingKind: "route",
		}, true

	// Edge & Load Balancing & DNS
	case "azurerm_lb", "azurerm_application_gateway", "azurerm_public_ip", "azurerm_frontdoor":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "load_balancer",
			NetworkZone: "public",
		}, true
	case "azurerm_lb_rule", "azurerm_lb_backend_address_pool",
		"azurerm_network_interface_backend_address_pool_association":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "listener",
			BindingKind: "listener",
		}, true
	case "azurerm_dns_zone", "azurerm_dns_a_record", "azurerm_dns_cname_record",
		"azurerm_private_dns_zone":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "dns",
			NetworkZone: "edge",
		}, true

	// IAM
	case "azurerm_role_assignment", "azurerm_role_definition", "azurerm_user_assigned_identity":
		return TFResourceClassification{
			Plane:       ir.PlaneControl,
			Role:        "iam",
			BindingKind: "iam",
		}, true

	// Compute
	case "azurerm_kubernetes_cluster", "azurerm_kubernetes_cluster_node_pool":
		return TFResourceClassification{
			Plane:       ir.PlaneData,
			Role:        "cluster",
			NetworkZone: "private",
		}, true
	case "azurerm_linux_web_app", "azurerm_windows_web_app",
		"azurerm_function_app", "azurerm_linux_function_app", "azurerm_container_app":
		return TFResourceClassification{
			Plane: ir.PlaneData,
			Role:  "serverless",
		}, true
	case "azurerm_linux_virtual_machine", "azurerm_windows_virtual_machine",
		"azurerm_virtual_machine", "azurerm_network_interface":
		return TFResourceClassification{
			Plane:       ir.PlaneData,
			Role:        "compute",
			NetworkZone: "private",
		}, true

	// State & Storage & Queues
	case "azurerm_postgresql_flexible_server", "azurerm_postgresql_server",
		"azurerm_mssql_server", "azurerm_mssql_database", "azurerm_cosmosdb_account":
		return TFResourceClassification{
			Plane:       ir.PlaneState,
			Role:        "database",
			NetworkZone: "private",
		}, true
	case "azurerm_redis_cache":
		return TFResourceClassification{
			Plane:       ir.PlaneState,
			Role:        "cache",
			NetworkZone: "private",
		}, true
	case "azurerm_storage_account", "azurerm_storage_container":
		return TFResourceClassification{
			Plane: ir.PlaneState,
			Role:  "storage",
		}, true
	case "azurerm_servicebus_namespace", "azurerm_servicebus_queue", "azurerm_eventhub_namespace":
		return TFResourceClassification{
			Plane: ir.PlaneData,
			Role:  "queue",
		}, true

	// Observability
	case "azurerm_log_analytics_workspace", "azurerm_application_insights",
		"azurerm_monitor_diagnostic_setting":
		return TFResourceClassification{
			Plane: ir.PlaneObservability,
			Role:  "observability",
		}, true
	}

	if isData && resType == "azurerm_client_config" {
		return TFResourceClassification{
			Plane: ir.PlaneControl,
			Role:  "data_source",
		}, true
	}

	return TFResourceClassification{}, false
}

func classifyKubernetesResource(resType string, _ bool) (TFResourceClassification, bool) {
	switch resType {
	case "kubernetes_secret", "kubernetes_secret_v1":
		return TFResourceClassification{
			Plane:         ir.PlaneControl,
			Role:          "secret_store",
			IsSecretStore: true,
			SecretKind:    "secret_store",
		}, true
	case "kubernetes_deployment", "kubernetes_deployment_v1",
		"kubernetes_stateful_set", "kubernetes_stateful_set_v1",
		"kubernetes_daemonset", "kubernetes_job", "kubernetes_cron_job_v1":
		return TFResourceClassification{
			Plane:       ir.PlaneData,
			Role:        "service",
			NetworkZone: "cluster",
		}, true
	case "kubernetes_service", "kubernetes_service_v1":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "service",
			NetworkZone: "cluster",
		}, true
	case "kubernetes_ingress", "kubernetes_ingress_v1":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "ingress",
			NetworkZone: "edge",
		}, true
	case "kubernetes_network_policy", "kubernetes_network_policy_v1":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "security_group",
			BindingKind: "security_group",
		}, true
	case "kubernetes_role", "kubernetes_role_binding",
		"kubernetes_cluster_role", "kubernetes_cluster_role_binding",
		"kubernetes_service_account", "kubernetes_service_account_v1":
		return TFResourceClassification{
			Plane:       ir.PlaneControl,
			Role:        "iam",
			BindingKind: "iam",
		}, true
	case "kubernetes_config_map", "kubernetes_config_map_v1",
		"kubernetes_namespace", "kubernetes_namespace_v1":
		return TFResourceClassification{
			Plane: ir.PlaneControl,
			Role:  "config",
		}, true
	case "kubernetes_persistent_volume_claim", "kubernetes_persistent_volume":
		return TFResourceClassification{
			Plane: ir.PlaneState,
			Role:  "storage",
		}, true
	}
	return TFResourceClassification{}, false
}

func classifyHelmResource(resType string, _ bool) (TFResourceClassification, bool) {
	if resType == "helm_release" {
		return TFResourceClassification{
			Plane:       ir.PlaneData,
			Role:        "service",
			NetworkZone: "cluster",
		}, true
	}
	return TFResourceClassification{}, false
}

func classifyCloudflareResource(resType string, _ bool) (TFResourceClassification, bool) {
	switch resType {
	case "cloudflare_zone", "cloudflare_zone_settings_override":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "dns",
			NetworkZone: "edge",
		}, true
	case "cloudflare_record", "cloudflare_dns_record":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "dns",
			NetworkZone: "edge",
			BindingKind: "route",
		}, true
	case "cloudflare_tunnel", "cloudflare_zero_trust_tunnel_cloudflared",
		"cloudflare_tunnel_config", "cloudflare_zero_trust_tunnel_cloudflared_config":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "gateway",
			NetworkZone: "edge",
		}, true
	case "cloudflare_access_application", "cloudflare_zero_trust_access_application":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "ingress",
			NetworkZone: "edge",
		}, true
	case "cloudflare_access_policy", "cloudflare_zero_trust_access_policy",
		"cloudflare_access_group", "cloudflare_zero_trust_access_group":
		return TFResourceClassification{
			Plane:       ir.PlaneControl,
			Role:        "iam",
			NetworkZone: "edge",
			BindingKind: "iam",
		}, true
	case "cloudflare_ruleset", "cloudflare_firewall_rule", "cloudflare_filter", "cloudflare_ip_list":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "waf",
			NetworkZone: "edge",
			BindingKind: "security_group",
		}, true
	case "cloudflare_workers_script", "cloudflare_worker_script":
		return TFResourceClassification{
			Plane:       ir.PlaneData,
			Role:        "serverless",
			NetworkZone: "edge",
		}, true
	case "cloudflare_workers_route", "cloudflare_worker_route", "cloudflare_page_rule":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "route",
			NetworkZone: "edge",
			BindingKind: "route",
		}, true
	case "cloudflare_load_balancer", "cloudflare_load_balancer_pool", "cloudflare_load_balancer_monitor":
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "load_balancer",
			NetworkZone: "edge",
		}, true
	case "cloudflare_r2_bucket", "cloudflare_workers_kv_namespace":
		return TFResourceClassification{
			Plane: ir.PlaneState,
			Role:  "storage",
		}, true
	case "cloudflare_d1_database":
		return TFResourceClassification{
			Plane: ir.PlaneState,
			Role:  "database",
		}, true
	}
	return TFResourceClassification{}, false
}

func classifyGenericHeuristic(resType string, isData bool) TFResourceClassification {
	lower := strings.ToLower(resType)

	// 1. IAM / Policy / Role bindings (check before secret stores so *_secret_iam_member -> iam).
	if containsAny(lower, "_iam_", "iam_", "_role_assignment", "_role_binding",
		"_policy_attachment", "_access_policy", "_permission", "_acl",
		"_service_account", "role_policy") || strings.HasSuffix(lower, "_policy") {
		return TFResourceClassification{
			Plane:       ir.PlaneControl,
			Role:        "iam",
			BindingKind: "iam",
		}
	}

	// 2. Security Groups / Firewalls / Rulesets.
	if containsAny(lower, "security_group", "firewall", "network_policy",
		"ruleset", "waf", "nsg", "security_rule") {
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "security_group",
			BindingKind: "security_group",
		}
	}

	// 3. Listeners / Target Groups / Forwarding Rules.
	if containsAny(lower, "listener", "target_group", "forwarding_rule") {
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "listener",
			BindingKind: "listener",
		}
	}

	// 4. Routes / Associations / Attachments / Peerings.
	if containsAny(lower, "route_table", "_route", "route_", "_association",
		"_attachment", "peering") {
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "route",
			BindingKind: "route",
		}
	}

	// 5. Secret Stores & KMS (including vault_*).
	if containsAny(lower, "kms", "crypto_key", "transit_secret") {
		return TFResourceClassification{
			Plane:         ir.PlaneControl,
			Role:          "kms",
			IsSecretStore: true,
			SecretKind:    "kms",
		}
	}
	if strings.HasPrefix(lower, "vault_") ||
		containsAny(lower, "secret", "ssm_parameter", "key_vault") {
		return TFResourceClassification{
			Plane:         ir.PlaneControl,
			Role:          "secret_store",
			IsSecretStore: true,
			SecretKind:    "secret_store",
		}
	}

	// 6. Networks & Subnets.
	if containsAny(lower, "vpc", "virtual_network") {
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "vpc",
			NetworkZone: "vpc",
		}
	}
	if containsAny(lower, "subnet", "_network") {
		return TFResourceClassification{
			Plane: ir.PlaneEdge,
			Role:  "subnet",
		}
	}

	// 7. Observability.
	if strings.HasPrefix(lower, "datadog_") ||
		strings.HasPrefix(lower, "newrelic_") ||
		strings.HasPrefix(lower, "pagerduty_") ||
		strings.HasPrefix(lower, "grafana_") ||
		containsAny(lower, "monitor", "alert", "metric", "dashboard", "log_group", "tracing") {
		return TFResourceClassification{
			Plane: ir.PlaneObservability,
			Role:  "observability",
		}
	}

	// 8. State / Storage / Databases.
	if containsAny(lower, "database", "_db_", "_db", "sql", "postgres", "mysql",
		"redis", "mongo", "dynamo", "cosmos", "spanner") {
		return TFResourceClassification{
			Plane:       ir.PlaneState,
			Role:        "database",
			NetworkZone: "private",
		}
	}
	if containsAny(lower, "bucket", "storage", "volume", "filesystem", "efs", "ebs") {
		return TFResourceClassification{
			Plane: ir.PlaneState,
			Role:  "storage",
		}
	}

	// 9. Edge / Ingress / DNS / LB / CDN.
	if containsAny(lower, "load_balancer", "_lb", "alb", "nlb", "ingress",
		"gateway", "dns", "cdn", "tunnel", "_zone") {
		return TFResourceClassification{
			Plane:       ir.PlaneEdge,
			Role:        "edge",
			NetworkZone: "edge",
		}
	}

	// 10. Compute / Clusters / Serverless.
	if containsAny(lower, "cluster", "eks", "gke", "aks") {
		return TFResourceClassification{
			Plane:       ir.PlaneData,
			Role:        "cluster",
			NetworkZone: "private",
		}
	}
	if containsAny(lower, "lambda", "function", "worker", "serverless") {
		return TFResourceClassification{
			Plane: ir.PlaneData,
			Role:  "serverless",
		}
	}
	if containsAny(lower, "instance", "server", "vm", "container", "deployment", "release") {
		return TFResourceClassification{
			Plane:       ir.PlaneData,
			Role:        "compute",
			NetworkZone: "private",
		}
	}

	if isData {
		return TFResourceClassification{
			Plane: ir.PlaneControl,
			Role:  "data_source",
		}
	}
	return TFResourceClassification{
		Plane: ir.PlaneData,
		Role:  "resource",
	}
}

func containsAny(s string, substrs ...string) bool {
	for _, sub := range substrs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
