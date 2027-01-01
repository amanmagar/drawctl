variable "environment" {
  type    = string
  default = "production"
}

variable "db_password" {
  type      = string
  sensitive = true
  default   = "CANARY_TF_SENSITIVE_DEFAULT_9911"
}

variable "api_secret_token" {
  type      = string
  sensitive = true
  default   = "CANARY_TF_SENSITIVE_TOKEN_8822"
}

output "cluster_endpoint" {
  value = aws_eks_cluster.main.endpoint
}

output "db_connection_secret" {
  value     = aws_secretsmanager_secret.db.arn
  sensitive = true
}
