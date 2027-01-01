module "network_core" {
  source = "./modules/vpc"
  env    = var.environment
}

data "aws_caller_identity" "current" {}

resource "aws_vpc" "main" {
  cidr_block = "10.0.0.0/16"
}

resource "aws_internet_gateway" "igw" {
  vpc_id = aws_vpc.main.id
}

resource "aws_subnet" "public_a" {
  vpc_id                  = aws_vpc.main.id
  cidr_block              = "10.0.1.0/24"
  map_public_ip_on_launch = true
}

resource "aws_subnet" "private_a" {
  vpc_id     = aws_vpc.main.id
  cidr_block = "10.0.10.0/24"
}

resource "aws_nat_gateway" "nat" {
  subnet_id = aws_subnet.public_a.id
}

resource "aws_route_table" "public" {
  vpc_id = aws_vpc.main.id

  route {
    cidr_block = "0.0.0.0/0"
    gateway_id = aws_internet_gateway.igw.id
  }
}

resource "aws_route_table" "private" {
  vpc_id = aws_vpc.main.id

  route {
    cidr_block     = "0.0.0.0/0"
    nat_gateway_id = aws_nat_gateway.nat.id
  }
}

resource "aws_route_table_association" "public_a" {
  subnet_id      = aws_subnet.public_a.id
  route_table_id = aws_route_table.public.id
}

resource "aws_route_table_association" "private_a" {
  subnet_id      = aws_subnet.private_a.id
  route_table_id = aws_route_table.private.id
}

resource "aws_security_group" "alb" {
  vpc_id = aws_vpc.main.id

  ingress {
    from_port   = 443
    to_port     = 443
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }
}

resource "aws_security_group" "app" {
  vpc_id = aws_vpc.main.id
}

resource "aws_vpc_security_group_ingress_rule" "app_from_alb" {
  security_group_id            = aws_security_group.app.id
  referenced_security_group_id = aws_security_group.alb.id
  from_port                    = 8080
  to_port                      = 8080
  ip_protocol                  = "tcp"
  protocol                     = "tcp"
}

resource "aws_lb" "public" {
  internal           = false
  security_groups    = [aws_security_group.alb.id]
  subnets            = [aws_subnet.public_a.id]
}

resource "aws_lb_target_group" "app" {
  port     = 8080
  protocol = "HTTP"
  vpc_id   = aws_vpc.main.id
}

resource "aws_lb_listener" "https" {
  load_balancer_arn = aws_lb.public.arn
  port              = 443
  protocol          = "HTTPS"

  default_action {
    type             = "forward"
    target_group_arn = aws_lb_target_group.app.arn
  }
}

resource "aws_lb_target_group_attachment" "app" {
  target_group_arn = aws_lb_target_group.app.arn
  target_id        = aws_eks_cluster.main.id
  port             = 8080
}

resource "aws_iam_role" "eks_node" {
  name = "eks-node-role"
}

resource "aws_iam_policy" "secrets_read" {
  name = "secrets-read-policy"
}

resource "aws_iam_role_policy_attachment" "eks_secrets" {
  role       = aws_iam_role.eks_node.name
  policy_arn = aws_iam_policy.secrets_read.arn
}

resource "aws_secretsmanager_secret" "db" {
  name = "prod/db/credentials"
}

resource "aws_ssm_parameter" "api_key" {
  name  = "/prod/api_key"
  type  = "SecureString"
  value = "CANARY_TF_SSM_VALUE_7733"
}

resource "aws_kms_key" "app" {
  description = "App encryption key"
}

resource "aws_eks_cluster" "main" {
  name     = "prod-eks"
  role_arn = aws_iam_role.eks_node.arn

  vpc_config {
    subnet_ids         = [aws_subnet.private_a.id]
    security_group_ids = [aws_security_group.app.id]
  }

  encryption_config {
    provider {
      key_arn = aws_kms_key.app.arn
    }
  }
}

resource "aws_db_instance" "postgres" {
  identifier             = "prod-pg"
  engine                 = "postgres"
  subnet_id              = aws_subnet.private_a.id
  vpc_security_group_ids = [aws_security_group.app.id]
  password               = var.db_password
  kms_key_id             = aws_kms_key.app.arn
  depends_on             = [aws_kms_key.app]
}

resource "aws_s3_bucket" "assets" {
  bucket = "drawctl-prod-assets"
}

resource "aws_lambda_function" "worker" {
  function_name = "secret-sync-worker"
  role          = aws_iam_role.eks_node.arn

  environment {
    variables = {
      SECRET_ARN = aws_secretsmanager_secret.db.arn
      API_TOKEN  = var.api_secret_token
    }
  }
}
