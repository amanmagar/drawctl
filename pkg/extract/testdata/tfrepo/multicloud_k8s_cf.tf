# GCP Resources
resource "google_compute_network" "main" {
  name = "gcp-vpc"
}

resource "google_compute_subnetwork" "app" {
  name    = "gcp-app-subnet"
  network = google_compute_network.main.id
}

resource "google_compute_firewall" "allow_https" {
  name          = "allow-https"
  network       = google_compute_network.main.name
  source_ranges = ["0.0.0.0/0"]

  allow {
    protocol = "tcp"
    ports    = ["443"]
  }
}

resource "google_secret_manager_secret" "stripe" {
  secret_id = "stripe-api-key"
}

resource "google_kms_crypto_key" "gcp_kms" {
  name = "gcp-app-key"
}

resource "google_service_account" "cloud_run_sa" {
  account_id = "cloud-run-api"
}

resource "google_project_iam_member" "run_secret_accessor" {
  project = "drawctl-prod"
  role    = "roles/secretmanager.secretAccessor"
  member  = google_service_account.cloud_run_sa.email
}

resource "google_container_cluster" "gke" {
  name       = "prod-gke"
  network    = google_compute_network.main.id
  subnetwork = google_compute_subnetwork.app.id
}

resource "google_sql_database_instance" "pg" {
  name = "gcp-pg"
}

resource "google_cloud_run_service" "api" {
  name = "gcp-api"

  template {
    spec {
      service_account_name = google_service_account.cloud_run_sa.email
    }
  }

  depends_on = [google_secret_manager_secret.stripe]
}

# Azure Resources
resource "azurerm_resource_group" "core" {
  name = "rg-prod"
}

resource "azurerm_virtual_network" "vnet" {
  name                = "vnet-prod"
  resource_group_name = azurerm_resource_group.core.name
}

resource "azurerm_subnet" "aks" {
  name                 = "snet-aks-private"
  resource_group_name  = azurerm_resource_group.core.name
  virtual_network_name = azurerm_virtual_network.vnet.name
}

resource "azurerm_network_security_group" "aks" {
  name                = "nsg-aks"
  resource_group_name = azurerm_resource_group.core.name
}

resource "azurerm_network_security_rule" "allow_tls" {
  name                        = "AllowTLS"
  direction                   = "Inbound"
  access                      = "Allow"
  protocol                    = "Tcp"
  destination_port_range      = "443"
  network_security_group_name = azurerm_network_security_group.aks.name
}

resource "azurerm_subnet_network_security_group_association" "aks" {
  subnet_id                 = azurerm_subnet.aks.id
  network_security_group_id = azurerm_network_security_group.aks.id
}

resource "azurerm_role_assignment" "aks_acr" {
  scope                = azurerm_kubernetes_cluster.aks.id
  role_definition_name = "AcrPull"
  principal_id         = azurerm_kubernetes_cluster.aks.identity[0].principal_id
}

resource "azurerm_key_vault" "main" {
  name                = "kv-drawctl-prod"
  resource_group_name = azurerm_resource_group.core.name
}

resource "azurerm_key_vault_secret" "db_conn" {
  name         = "db-conn"
  value        = "CANARY_TF_KEYVAULT_VALUE_6644"
  key_vault_id = azurerm_key_vault.main.id
}

resource "azurerm_kubernetes_cluster" "aks" {
  name                = "aks-prod"
  resource_group_name = azurerm_resource_group.core.name
}

resource "azurerm_postgresql_flexible_server" "db" {
  name                = "psql-prod"
  resource_group_name = azurerm_resource_group.core.name
}

# Kubernetes & Helm Providers
resource "kubernetes_secret_v1" "app_env" {
  metadata {
    name = "app-env"
  }
  data = {
    TOKEN = "CANARY_TF_K8S_SECRET_5555"
  }
}

resource "kubernetes_deployment_v1" "api" {
  metadata {
    name = "tf-k8s-api"
  }
  depends_on = [kubernetes_secret_v1.app_env]
}

resource "kubernetes_service_v1" "api" {
  metadata {
    name = "tf-k8s-api-svc"
  }
}

resource "kubernetes_ingress_v1" "edge" {
  metadata {
    name = "tf-k8s-ingress"
  }
}

resource "kubernetes_network_policy_v1" "api_netpol" {
  metadata {
    name = "api-netpol"
  }
}

resource "helm_release" "ingress_nginx" {
  name  = "ingress-nginx"
  chart = "ingress-nginx"
}

# Cloudflare Provider
resource "cloudflare_zone" "primary" {
  zone = "example.com"
}

resource "cloudflare_tunnel" "edge" {
  name = "prod-tunnel"
}

resource "cloudflare_record" "api" {
  zone_id  = cloudflare_zone.primary.id
  hostname = "api.example.com"
  name     = "api"
  value    = aws_lb.public.dns_name
  type     = "CNAME"
}

resource "cloudflare_access_application" "admin" {
  zone_id = cloudflare_zone.primary.id
  name    = "admin-portal"
}

resource "cloudflare_access_policy" "admin_allow" {
  application_id = cloudflare_access_application.admin.id
  zone_id        = cloudflare_zone.primary.id
  name           = "allow-staff"
}

resource "cloudflare_ruleset" "waf" {
  zone_id = cloudflare_zone.primary.id
  name    = "prod-waf"
}

resource "cloudflare_workers_script" "edge_auth" {
  name = "edge-auth-worker"
}

# Generic / Vault / Observability / Custom Providers
resource "vault_generic_secret" "runtime" {
  path      = "secret/data/runtime"
  data_json = "{\"token\":\"CANARY_TF_VAULT_SECRET_4466\"}"
}

resource "datadog_monitor" "api_latency" {
  name = "API High Latency"
}

resource "custom_service_iam_binding" "internal" {
  service = "billing"
}
