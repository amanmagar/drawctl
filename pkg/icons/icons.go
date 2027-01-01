package icons

import (
	"regexp"
	"strings"
)

// IconSpec describes a cloud or IaC stencil for both Draw.io XML and pure-Go SVG rendering.
type IconSpec struct {
	ID               string // canonical ID, e.g. "aws:eks", "aws:vpc", "azure:aks", "k8s:pod", "terraform"
	Provider         string // "aws", "azure", "gcp", "k8s", "terraform", "cloudflare", "generic"
	FillColor        string // official service category hex
	StrokeColor      string // border/group stroke hex
	GroupFillColor   string // container fill ("none", "#E6F6F7", "#F2F6E8", etc.)
	FontColor        string // group title color
	GroupDashed      bool
	Glyph            string // pure-Go SVG glyph key
	DrawioLeafStyle  string // complete Draw.io vertex style for 60x60 pure icon with bottom label
	DrawioGroupStyle string // complete Draw.io container style when used as a container/group
}

var tfResourceTokenRe = regexp.MustCompile(`\b(aws_[a-z0-9_]+|azurerm_[a-z0-9_]+|google_[a-z0-9_]+|kubernetes_[a-z0-9_]+|cloudflare_[a-z0-9_]+|helm_release|module\.kms)\b`)

func awsResIcon(resIcon, fillHex string) string {
	return "sketch=0;points=[[0,0,0],[0.25,0,0],[0.5,0,0],[0.75,0,0],[1,0,0],[0,1,0],[0.25,1,0],[0.5,1,0],[0.75,1,0],[1,1,0],[0,0.25,0],[0,0.5,0],[0,0.75,0],[1,0.25,0],[1,0.5,0],[1,0.75,0]];outlineConnect=0;fontColor=#232F3E;fillColor=" +
		fillHex +
		";strokeColor=#ffffff;dashed=0;verticalLabelPosition=bottom;verticalAlign=top;align=center;html=1;fontSize=11;fontStyle=0;aspect=fixed;shape=mxgraph.aws4.resourceIcon;resIcon=mxgraph.aws4." +
		resIcon +
		";labelBackgroundColor=#ffffff;spacingTop=4;"
}

func awsDirectIcon(shapeName, fillHex string) string {
	return "sketch=0;outlineConnect=0;fontColor=#232F3E;gradientColor=none;fillColor=" +
		fillHex +
		";strokeColor=none;dashed=0;verticalLabelPosition=bottom;verticalAlign=top;align=center;html=1;fontSize=11;fontStyle=0;aspect=fixed;pointerEvents=1;shape=mxgraph.aws4." +
		shapeName +
		";labelBackgroundColor=#ffffff;spacingTop=4;"
}

func awsGroupStyle(grIcon, strokeHex, fillVal, fontHex string, dashed bool) string {
	d := "0"
	if dashed {
		d = "1"
	}
	return "points=[[0,0],[0.25,0],[0.5,0],[0.75,0],[1,0],[1,0.25],[1,0.5],[1,0.75],[1,1],[0.75,1],[0.5,1],[0.25,1],[0,1],[0,0.75],[0,0.5],[0,0.25]];outlineConnect=0;gradientColor=none;html=1;whiteSpace=wrap;fontSize=12;fontStyle=1;container=1;pointerEvents=0;collapsible=0;recursiveResize=0;shape=mxgraph.aws4.group;grIcon=mxgraph.aws4." +
		grIcon +
		";grStroke=1;strokeColor=" + strokeHex +
		";fillColor=" + fillVal +
		";verticalAlign=top;align=left;spacingLeft=32;spacingTop=4;fontColor=" + fontHex +
		";dashed=" + d + ";"
}

func awsSecurityGroupContainerStyle() string {
	return "fillColor=none;strokeColor=#DD344C;dashed=1;rounded=1;arcSize=4;container=1;pointerEvents=0;collapsible=0;recursiveResize=0;verticalAlign=top;align=left;spacingLeft=12;spacingTop=4;fontSize=12;fontStyle=1;fontColor=#DD344C;whiteSpace=wrap;html=1;"
}

func azure2Icon(svgRelPath string) string {
	return "image;aspect=fixed;html=1;points=[];align=center;fontSize=11;fontColor=#1f2328;verticalLabelPosition=bottom;verticalAlign=top;labelBackgroundColor=#ffffff;spacingTop=4;image=img/lib/azure2/" +
		svgRelPath + ";"
}

func k8sIcon(prIcon string) string {
	return "aspect=fixed;sketch=0;html=1;dashed=0;verticalLabelPosition=bottom;verticalAlign=top;align=center;fillColor=#326CE5;strokeColor=#ffffff;fontColor=#1f2328;fontSize=11;labelBackgroundColor=#ffffff;spacingTop=4;points=[[0.005,0.63,0],[0.1,0.2,0],[0.9,0.2,0],[0.5,0,0],[0.995,0.63,0],[0.72,0.99,0],[0.5,1,0],[0.28,0.99,0]];shape=mxgraph.kubernetes.icon2;prIcon=" +
		prIcon + ";"
}

func inlineBadgeDrawioStyle(bgHex, glyph string) string {
	return "shape=image;verticalLabelPosition=bottom;verticalAlign=top;align=center;html=1;fontSize=11;fontColor=#1f2328;aspect=fixed;imageAspect=0;labelBackgroundColor=#ffffff;spacingTop=4;image=" +
		InlineDataURI(bgHex, glyph) + ";"
}

func labelCornerGroupStyle(imageURI, strokeHex, fillVal, fontHex string, dashed bool) string {
	d := "0"
	if dashed {
		d = "1"
	}
	return "shape=label;image=" + imageURI +
		";imageWidth=22;imageHeight=22;imageAlign=left;imageVerticalAlign=top;" +
		"container=1;pointerEvents=0;collapsible=0;recursiveResize=0;html=1;whiteSpace=wrap;" +
		"verticalAlign=top;align=left;spacingLeft=32;spacingTop=4;fontSize=12;fontStyle=1;" +
		"rounded=1;arcSize=4;strokeColor=" + strokeHex + ";fillColor=" + fillVal +
		";fontColor=" + fontHex + ";dashed=" + d + ";"
}

// LookupByID returns the IconSpec for a canonical ID, alias, or Terraform resource type.
func LookupByID(raw string) (IconSpec, bool) {
	key := strings.ToLower(strings.TrimSpace(raw))
	if key == "" {
		return IconSpec{}, false
	}

	// Normalize separators and check canonical aliases/prefixes.
	switch key {
	// Generic / IaC tools
	case "terraform", "opentofu", "tf:module", "terraform:module":
		return IconSpec{
			ID:               "terraform",
			Provider:         "terraform",
			FillColor:        "#7B42BC",
			StrokeColor:      "#7B42BC",
			GroupFillColor:   "#F5F0FA",
			FontColor:        "#5B2E91",
			GroupDashed:      false,
			Glyph:            "terraform",
			DrawioLeafStyle:  inlineBadgeDrawioStyle("#7B42BC", "terraform"),
			DrawioGroupStyle: labelCornerGroupStyle(InlineDataURI("#7B42BC", "terraform"), "#7B42BC", "#F5F0FA", "#5B2E91", false),
		}, true
	case "helm", "helm_release":
		return IconSpec{
			ID:              "helm",
			Provider:        "k8s",
			FillColor:       "#0F1689",
			StrokeColor:     "#0F1689",
			GroupFillColor:  "none",
			FontColor:       "#0F1689",
			Glyph:           "container",
			DrawioLeafStyle: inlineBadgeDrawioStyle("#0F1689", "container"),
		}, true
	case "karpenter":
		return IconSpec{
			ID:              "karpenter",
			Provider:        "k8s",
			FillColor:       "#0D9488",
			StrokeColor:     "#0D9488",
			GroupFillColor:  "none",
			FontColor:       "#0F766E",
			Glyph:           "asg",
			DrawioLeafStyle: inlineBadgeDrawioStyle("#0D9488", "asg"),
		}, true

	// AWS Groups & Boundaries
	case "aws:cloud", "aws_cloud":
		return IconSpec{
			ID:               "aws:cloud",
			Provider:         "aws",
			FillColor:        "#232F3E",
			StrokeColor:      "#232F3E",
			GroupFillColor:   "none",
			FontColor:        "#232F3E",
			Glyph:            "cloud",
			DrawioLeafStyle:  inlineBadgeDrawioStyle("#232F3E", "cloud"),
			DrawioGroupStyle: awsGroupStyle("group_aws_cloud_alt", "#232F3E", "none", "#232F3E", false),
		}, true
	case "aws:region", "aws_region":
		return IconSpec{
			ID:               "aws:region",
			Provider:         "aws",
			FillColor:        "#00A4A6",
			StrokeColor:      "#00A4A6",
			GroupFillColor:   "none",
			FontColor:        "#147EBA",
			GroupDashed:      true,
			Glyph:            "cloud",
			DrawioLeafStyle:  inlineBadgeDrawioStyle("#00A4A6", "cloud"),
			DrawioGroupStyle: awsGroupStyle("group_region", "#00A4A6", "none", "#147EBA", true),
		}, true
	case "aws:account", "aws_account":
		return IconSpec{
			ID:               "aws:account",
			Provider:         "aws",
			FillColor:        "#CD2264",
			StrokeColor:      "#CD2264",
			GroupFillColor:   "none",
			FontColor:        "#CD2264",
			Glyph:            "cloud",
			DrawioLeafStyle:  inlineBadgeDrawioStyle("#CD2264", "cloud"),
			DrawioGroupStyle: awsGroupStyle("group_account", "#CD2264", "none", "#CD2264", false),
		}, true
	case "aws:az", "aws_availability_zone", "aws_availability_zones":
		return IconSpec{
			ID:               "aws:az",
			Provider:         "aws",
			FillColor:        "#147EBA",
			StrokeColor:      "#147EBA",
			GroupFillColor:   "none",
			FontColor:        "#147EBA",
			GroupDashed:      true,
			Glyph:            "vpc",
			DrawioLeafStyle:  inlineBadgeDrawioStyle("#147EBA", "vpc"),
			DrawioGroupStyle: awsGroupStyle("group_availability_zone", "#147EBA", "none", "#147EBA", true),
		}, true
	case "aws:vpc", "aws_vpc":
		return IconSpec{
			ID:               "aws:vpc",
			Provider:         "aws",
			FillColor:        "#8C4FFF",
			StrokeColor:      "#8C4FFF",
			GroupFillColor:   "none",
			FontColor:        "#232F3E",
			Glyph:            "vpc",
			DrawioLeafStyle:  awsResIcon("vpc", "#8C4FFF"),
			DrawioGroupStyle: awsGroupStyle("group_vpc2", "#8C4FFF", "none", "#232F3E", false),
		}, true
	case "aws:public_subnet":
		return IconSpec{
			ID:               "aws:public_subnet",
			Provider:         "aws",
			FillColor:        "#7AA116",
			StrokeColor:      "#7AA116",
			GroupFillColor:   "#F2F6E8",
			FontColor:        "#248814",
			Glyph:            "subnet_pub",
			DrawioLeafStyle:  awsResIcon("vpc", "#7AA116"),
			DrawioGroupStyle: awsGroupStyle("group_security_group", "#7AA116", "#F2F6E8", "#248814", false),
		}, true
	case "aws:private_subnet", "aws:subnet", "aws_subnet":
		return IconSpec{
			ID:               "aws:private_subnet",
			Provider:         "aws",
			FillColor:        "#00A4A6",
			StrokeColor:      "#00A4A6",
			GroupFillColor:   "#E6F6F7",
			FontColor:        "#0F6B99",
			Glyph:            "subnet_priv",
			DrawioLeafStyle:  awsResIcon("vpc", "#00A4A6"),
			DrawioGroupStyle: awsGroupStyle("group_security_group", "#00A4A6", "#E6F6F7", "#0F6B99", false),
		}, true

	// AWS General Resources
	case "aws:client", "aws:user":
		return IconSpec{
			ID:              "aws:client",
			Provider:        "aws",
			FillColor:       "#232F3E",
			StrokeColor:     "#232F3E",
			Glyph:           "client",
			DrawioLeafStyle: awsDirectIcon("client", "#232F3E"),
		}, true
	case "aws:users":
		return IconSpec{
			ID:              "aws:users",
			Provider:        "aws",
			FillColor:       "#232F3E",
			StrokeColor:     "#232F3E",
			Glyph:           "client",
			DrawioLeafStyle: awsDirectIcon("users", "#232F3E"),
		}, true

	// AWS Compute & Containers
	case "aws:eks", "aws_eks_cluster", "aws_eks_access_entry", "aws_eks_addon", "aws_eks_identity_provider_config", "aws_eks_pod_identity_association":
		return IconSpec{
			ID:              "aws:eks",
			Provider:        "aws",
			FillColor:       "#ED7100",
			StrokeColor:     "#ED7100",
			Glyph:           "eks",
			DrawioLeafStyle: awsResIcon("eks", "#ED7100"),
		}, true
	case "aws:ecs", "aws_ecs_cluster", "aws_ecs_service", "aws_ecs_task_definition":
		return IconSpec{
			ID:              "aws:ecs",
			Provider:        "aws",
			FillColor:       "#ED7100",
			StrokeColor:     "#ED7100",
			Glyph:           "container",
			DrawioLeafStyle: awsResIcon("ecs", "#ED7100"),
		}, true
	case "aws:fargate", "aws_eks_fargate_profile":
		return IconSpec{
			ID:              "aws:fargate",
			Provider:        "aws",
			FillColor:       "#ED7100",
			StrokeColor:     "#ED7100",
			Glyph:           "container",
			DrawioLeafStyle: awsResIcon("fargate", "#ED7100"),
		}, true
	case "aws:ec2", "aws_ec2", "aws_instance", "aws_launch_template", "aws_eks_node_group":
		return IconSpec{
			ID:              "aws:ec2",
			Provider:        "aws",
			FillColor:       "#ED7100",
			StrokeColor:     "#ED7100",
			Glyph:           "compute",
			DrawioLeafStyle: awsResIcon("ec2", "#ED7100"),
		}, true
	case "aws:asg", "aws_autoscaling_group":
		return IconSpec{
			ID:               "aws:asg",
			Provider:         "aws",
			FillColor:        "#ED7100",
			StrokeColor:      "#D86613",
			GroupFillColor:   "none",
			FontColor:        "#D86613",
			GroupDashed:      true,
			Glyph:            "asg",
			DrawioLeafStyle:  awsResIcon("auto_scaling3", "#ED7100"),
			DrawioGroupStyle: awsGroupStyle("group_auto_scaling_group", "#D86613", "none", "#D86613", true),
		}, true
	case "aws:lambda", "aws_lambda_function":
		return IconSpec{
			ID:              "aws:lambda",
			Provider:        "aws",
			FillColor:       "#ED7100",
			StrokeColor:     "#ED7100",
			Glyph:           "lambda",
			DrawioLeafStyle: awsResIcon("lambda", "#ED7100"),
		}, true
	case "aws:batch":
		return IconSpec{
			ID:              "aws:batch",
			Provider:        "aws",
			FillColor:       "#ED7100",
			StrokeColor:     "#ED7100",
			Glyph:           "compute",
			DrawioLeafStyle: awsResIcon("batch", "#ED7100"),
		}, true

	// AWS Security, Identity & Compliance
	case "aws:iam", "aws_iam_role", "aws_iam_policy", "aws_iam_user", "aws_iam_group", "aws_iam_instance_profile", "aws_iam_openid_connect_provider", "aws_iam_role_policy", "aws_iam_role_policy_attachment", "aws_iam_policy_document":
		return IconSpec{
			ID:              "aws:iam",
			Provider:        "aws",
			FillColor:       "#DD344C",
			StrokeColor:     "#DD344C",
			Glyph:           "iam",
			DrawioLeafStyle: awsResIcon("identity_and_access_management", "#DD344C"),
		}, true
	case "aws:role":
		return IconSpec{
			ID:              "aws:role",
			Provider:        "aws",
			FillColor:       "#DD344C",
			StrokeColor:     "#DD344C",
			Glyph:           "iam",
			DrawioLeafStyle: awsDirectIcon("role", "#DD344C"),
		}, true
	case "aws:kms", "aws_kms_key", "aws_kms_alias", "aws_kms_key_policy", "module.kms":
		return IconSpec{
			ID:              "aws:kms",
			Provider:        "aws",
			FillColor:       "#DD344C",
			StrokeColor:     "#DD344C",
			Glyph:           "kms",
			DrawioLeafStyle: awsResIcon("key_management_service", "#DD344C"),
		}, true
	case "aws:secrets_manager", "aws_secretsmanager_secret", "aws_secretsmanager_secret_version":
		return IconSpec{
			ID:              "aws:secrets_manager",
			Provider:        "aws",
			FillColor:       "#DD344C",
			StrokeColor:     "#DD344C",
			Glyph:           "kms",
			DrawioLeafStyle: awsDirectIcon("secrets_manager", "#DD344C"),
		}, true
	case "aws:security_group", "aws_security_group", "aws_security_group_rule", "aws_vpc_security_group_ingress_rule", "aws_vpc_security_group_egress_rule", "aws_network_acl":
		return IconSpec{
			ID:               "aws:security_group",
			Provider:         "aws",
			FillColor:        "#DD344C",
			StrokeColor:      "#DD344C",
			GroupFillColor:   "none",
			FontColor:        "#DD344C",
			GroupDashed:      true,
			Glyph:            "shield",
			DrawioLeafStyle:  awsResIcon("network_firewall", "#DD344C"),
			DrawioGroupStyle: awsSecurityGroupContainerStyle(),
		}, true
	case "aws:waf", "aws_wafv2_web_acl":
		return IconSpec{
			ID:              "aws:waf",
			Provider:        "aws",
			FillColor:       "#DD344C",
			StrokeColor:     "#DD344C",
			Glyph:           "shield",
			DrawioLeafStyle: awsDirectIcon("waf", "#DD344C"),
		}, true
	case "aws:shield":
		return IconSpec{
			ID:              "aws:shield",
			Provider:        "aws",
			FillColor:       "#DD344C",
			StrokeColor:     "#DD344C",
			Glyph:           "shield",
			DrawioLeafStyle: awsResIcon("shield", "#DD344C"),
		}, true
	case "aws:cognito", "aws_cognito_user_pool":
		return IconSpec{
			ID:              "aws:cognito",
			Provider:        "aws",
			FillColor:       "#DD344C",
			StrokeColor:     "#DD344C",
			Glyph:           "iam",
			DrawioLeafStyle: awsResIcon("cognito", "#DD344C"),
		}, true

	// AWS Networking
	case "aws:elb", "aws_lb", "aws_lb_target_group":
		return IconSpec{
			ID:              "aws:elb",
			Provider:        "aws",
			FillColor:       "#8C4FFF",
			StrokeColor:     "#8C4FFF",
			Glyph:           "lb",
			DrawioLeafStyle: awsResIcon("elastic_load_balancing", "#8C4FFF"),
		}, true
	case "aws:alb", "aws_alb":
		return IconSpec{
			ID:              "aws:alb",
			Provider:        "aws",
			FillColor:       "#8C4FFF",
			StrokeColor:     "#8C4FFF",
			Glyph:           "lb",
			DrawioLeafStyle: awsDirectIcon("application_load_balancer", "#8C4FFF"),
		}, true
	case "aws:nlb":
		return IconSpec{
			ID:              "aws:nlb",
			Provider:        "aws",
			FillColor:       "#8C4FFF",
			StrokeColor:     "#8C4FFF",
			Glyph:           "lb",
			DrawioLeafStyle: awsDirectIcon("network_load_balancer", "#8C4FFF"),
		}, true
	case "aws:igw", "aws_internet_gateway", "aws_egress_only_internet_gateway":
		return IconSpec{
			ID:              "aws:igw",
			Provider:        "aws",
			FillColor:       "#8C4FFF",
			StrokeColor:     "#8C4FFF",
			Glyph:           "gateway",
			DrawioLeafStyle: awsDirectIcon("internet_gateway", "#8C4FFF"),
		}, true
	case "aws:nat", "aws_nat_gateway":
		return IconSpec{
			ID:              "aws:nat",
			Provider:        "aws",
			FillColor:       "#8C4FFF",
			StrokeColor:     "#8C4FFF",
			Glyph:           "gateway",
			DrawioLeafStyle: awsDirectIcon("nat_gateway", "#8C4FFF"),
		}, true
	case "aws:endpoint", "aws_vpc_endpoint":
		return IconSpec{
			ID:              "aws:endpoint",
			Provider:        "aws",
			FillColor:       "#8C4FFF",
			StrokeColor:     "#8C4FFF",
			Glyph:           "gateway",
			DrawioLeafStyle: awsResIcon("vpc_privatelink", "#8C4FFF"),
		}, true
	case "aws:route53", "aws_route53_zone", "aws_route53_record":
		return IconSpec{
			ID:              "aws:route53",
			Provider:        "aws",
			FillColor:       "#8C4FFF",
			StrokeColor:     "#8C4FFF",
			Glyph:           "dns",
			DrawioLeafStyle: awsResIcon("route_53", "#8C4FFF"),
		}, true
	case "aws:cloudfront", "aws_cloudfront_distribution":
		return IconSpec{
			ID:              "aws:cloudfront",
			Provider:        "aws",
			FillColor:       "#8C4FFF",
			StrokeColor:     "#8C4FFF",
			Glyph:           "cdn",
			DrawioLeafStyle: awsResIcon("cloudfront", "#8C4FFF"),
		}, true
	case "aws:api_gateway", "aws_api_gateway_rest_api", "aws_apigatewayv2_api":
		return IconSpec{
			ID:              "aws:api_gateway",
			Provider:        "aws",
			FillColor:       "#E7157B",
			StrokeColor:     "#E7157B",
			Glyph:           "gateway",
			DrawioLeafStyle: awsResIcon("api_gateway", "#E7157B"),
		}, true
	case "aws:route_table", "aws_route_table", "aws_route":
		return IconSpec{
			ID:              "aws:route_table",
			Provider:        "aws",
			FillColor:       "#8C4FFF",
			StrokeColor:     "#8C4FFF",
			Glyph:           "gateway",
			DrawioLeafStyle: awsDirectIcon("route_table", "#8C4FFF"),
		}, true
	case "aws:transit_gateway", "aws_ec2_transit_gateway":
		return IconSpec{
			ID:              "aws:transit_gateway",
			Provider:        "aws",
			FillColor:       "#8C4FFF",
			StrokeColor:     "#8C4FFF",
			Glyph:           "gateway",
			DrawioLeafStyle: awsResIcon("transit_gateway", "#8C4FFF"),
		}, true

	// AWS Application Integration & Management / Observability
	case "aws:sqs", "aws_sqs_queue", "aws_sqs_queue_policy":
		return IconSpec{
			ID:              "aws:sqs",
			Provider:        "aws",
			FillColor:       "#E7157B",
			StrokeColor:     "#E7157B",
			Glyph:           "queue",
			DrawioLeafStyle: awsResIcon("sqs", "#E7157B"),
		}, true
	case "aws:sns", "aws_sns_topic":
		return IconSpec{
			ID:              "aws:sns",
			Provider:        "aws",
			FillColor:       "#E7157B",
			StrokeColor:     "#E7157B",
			Glyph:           "queue",
			DrawioLeafStyle: awsResIcon("sns", "#E7157B"),
		}, true
	case "aws:eventbridge", "aws_cloudwatch_event_rule", "aws_cloudwatch_event_target":
		return IconSpec{
			ID:              "aws:eventbridge",
			Provider:        "aws",
			FillColor:       "#E7157B",
			StrokeColor:     "#E7157B",
			Glyph:           "event",
			DrawioLeafStyle: awsResIcon("eventbridge", "#E7157B"),
		}, true
	case "aws:cloudwatch", "aws_cloudwatch_log_group", "aws_cloudwatch_metric_alarm", "aws_cloudwatch_dashboard":
		return IconSpec{
			ID:              "aws:cloudwatch",
			Provider:        "aws",
			FillColor:       "#E7157B",
			StrokeColor:     "#E7157B",
			Glyph:           "logs",
			DrawioLeafStyle: awsResIcon("cloudwatch_2", "#E7157B"),
		}, true
	case "aws:ssm", "aws_ssm_parameter":
		return IconSpec{
			ID:              "aws:ssm",
			Provider:        "aws",
			FillColor:       "#E7157B",
			StrokeColor:     "#E7157B",
			Glyph:           "kms",
			DrawioLeafStyle: awsResIcon("systems_manager", "#E7157B"),
		}, true
	case "aws:cloudtrail":
		return IconSpec{
			ID:              "aws:cloudtrail",
			Provider:        "aws",
			FillColor:       "#E7157B",
			StrokeColor:     "#E7157B",
			Glyph:           "logs",
			DrawioLeafStyle: awsResIcon("cloudtrail", "#E7157B"),
		}, true
	case "aws:xray", "aws_xray_sampling_rule":
		return IconSpec{
			ID:              "aws:xray",
			Provider:        "aws",
			FillColor:       "#8C4FFF",
			StrokeColor:     "#8C4FFF",
			Glyph:           "logs",
			DrawioLeafStyle: awsResIcon("xray", "#8C4FFF"),
		}, true

	// AWS Databases & Analytics
	case "aws:rds", "aws_db_instance", "aws_rds_cluster", "aws_rds_cluster_instance":
		return IconSpec{
			ID:              "aws:rds",
			Provider:        "aws",
			FillColor:       "#C925D1",
			StrokeColor:     "#C925D1",
			Glyph:           "db",
			DrawioLeafStyle: awsResIcon("rds", "#C925D1"),
		}, true
	case "aws:aurora":
		return IconSpec{
			ID:              "aws:aurora",
			Provider:        "aws",
			FillColor:       "#C925D1",
			StrokeColor:     "#C925D1",
			Glyph:           "db",
			DrawioLeafStyle: awsResIcon("aurora", "#C925D1"),
		}, true
	case "aws:dynamodb", "aws_dynamodb_table":
		return IconSpec{
			ID:              "aws:dynamodb",
			Provider:        "aws",
			FillColor:       "#C925D1",
			StrokeColor:     "#C925D1",
			Glyph:           "db",
			DrawioLeafStyle: awsResIcon("dynamodb", "#C925D1"),
		}, true
	case "aws:elasticache", "aws_elasticache_cluster", "aws_elasticache_replication_group":
		return IconSpec{
			ID:              "aws:elasticache",
			Provider:        "aws",
			FillColor:       "#C925D1",
			StrokeColor:     "#C925D1",
			Glyph:           "cache",
			DrawioLeafStyle: awsResIcon("elasticache", "#C925D1"),
		}, true
	case "aws:kinesis", "aws_kinesis_stream":
		return IconSpec{
			ID:              "aws:kinesis",
			Provider:        "aws",
			FillColor:       "#8C4FFF",
			StrokeColor:     "#8C4FFF",
			Glyph:           "event",
			DrawioLeafStyle: awsResIcon("kinesis", "#8C4FFF"),
		}, true
	case "aws:msk", "aws_msk_cluster":
		return IconSpec{
			ID:              "aws:msk",
			Provider:        "aws",
			FillColor:       "#8C4FFF",
			StrokeColor:     "#8C4FFF",
			Glyph:           "queue",
			DrawioLeafStyle: awsResIcon("managed_streaming_for_kafka", "#8C4FFF"),
		}, true

	// AWS Storage
	case "aws:s3", "aws_s3_bucket":
		return IconSpec{
			ID:              "aws:s3",
			Provider:        "aws",
			FillColor:       "#7AA116",
			StrokeColor:     "#7AA116",
			Glyph:           "storage",
			DrawioLeafStyle: awsResIcon("s3", "#7AA116"),
		}, true
	case "aws:efs", "aws_efs_file_system":
		return IconSpec{
			ID:              "aws:efs",
			Provider:        "aws",
			FillColor:       "#7AA116",
			StrokeColor:     "#7AA116",
			Glyph:           "storage",
			DrawioLeafStyle: awsResIcon("elastic_file_system", "#7AA116"),
		}, true
	case "aws:ebs", "aws_ebs_volume":
		return IconSpec{
			ID:              "aws:ebs",
			Provider:        "aws",
			FillColor:       "#7AA116",
			StrokeColor:     "#7AA116",
			Glyph:           "storage",
			DrawioLeafStyle: awsResIcon("elastic_block_store", "#7AA116"),
		}, true
	case "aws:fsx":
		return IconSpec{
			ID:              "aws:fsx",
			Provider:        "aws",
			FillColor:       "#7AA116",
			StrokeColor:     "#7AA116",
			Glyph:           "storage",
			DrawioLeafStyle: awsResIcon("fsx", "#7AA116"),
		}, true
	case "aws:backup":
		return IconSpec{
			ID:              "aws:backup",
			Provider:        "aws",
			FillColor:       "#7AA116",
			StrokeColor:     "#7AA116",
			Glyph:           "storage",
			DrawioLeafStyle: awsResIcon("backup", "#7AA116"),
		}, true

	// Azure2
	case "azure:client":
		return IconSpec{
			ID:              "azure:client",
			Provider:        "azure",
			FillColor:       "#232F3E",
			StrokeColor:     "#232F3E",
			Glyph:           "client",
			DrawioLeafStyle: azure2Icon("general/Dev_Console.svg"),
		}, true
	case "azure:subscription", "azurerm_subscription":
		return IconSpec{
			ID:               "azure:subscription",
			Provider:         "azure",
			FillColor:        "#0078D4",
			StrokeColor:      "#0078D4",
			GroupFillColor:   "none",
			FontColor:        "#004578",
			GroupDashed:      true,
			Glyph:            "cloud",
			DrawioLeafStyle:  azure2Icon("general/Subscriptions.svg"),
			DrawioGroupStyle: labelCornerGroupStyle("img/lib/azure2/general/Subscriptions.svg", "#0078D4", "none", "#004578", true),
		}, true
	case "azure:aks", "azurerm_kubernetes_cluster", "azurerm_kubernetes_cluster_node_pool":
		return IconSpec{
			ID:              "azure:aks",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "k8s",
			DrawioLeafStyle: azure2Icon("containers/Kubernetes_Services.svg"),
		}, true
	case "azure:vm", "azurerm_linux_virtual_machine", "azurerm_windows_virtual_machine", "azurerm_virtual_machine":
		return IconSpec{
			ID:              "azure:vm",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "compute",
			DrawioLeafStyle: azure2Icon("compute/Virtual_Machine.svg"),
		}, true
	case "azure:functions", "azurerm_function_app", "azurerm_linux_function_app":
		return IconSpec{
			ID:              "azure:functions",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "lambda",
			DrawioLeafStyle: azure2Icon("compute/Function_Apps.svg"),
		}, true
	case "azure:app_service", "azurerm_linux_web_app", "azurerm_windows_web_app":
		return IconSpec{
			ID:              "azure:app_service",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "container",
			DrawioLeafStyle: azure2Icon("app_services/App_Services.svg"),
		}, true
	case "azure:container_app", "azurerm_container_app":
		return IconSpec{
			ID:              "azure:container_app",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "container",
			DrawioLeafStyle: azure2Icon("containers/Container_Instances.svg"),
		}, true
	case "azure:vnet", "azurerm_virtual_network":
		return IconSpec{
			ID:               "azure:vnet",
			Provider:         "azure",
			FillColor:        "#0078D4",
			StrokeColor:      "#0078D4",
			GroupFillColor:   "#EFF6FC",
			FontColor:        "#004578",
			Glyph:            "vpc",
			DrawioLeafStyle:  azure2Icon("networking/Virtual_Networks.svg"),
			DrawioGroupStyle: labelCornerGroupStyle("img/lib/azure2/networking/Virtual_Networks.svg", "#0078D4", "#EFF6FC", "#004578", false),
		}, true
	case "azure:subnet", "azurerm_subnet":
		return IconSpec{
			ID:               "azure:subnet",
			Provider:         "azure",
			FillColor:        "#005A9E",
			StrokeColor:      "#005A9E",
			GroupFillColor:   "#F3F9FD",
			FontColor:        "#004578",
			GroupDashed:      true,
			Glyph:            "subnet_priv",
			DrawioLeafStyle:  azure2Icon("networking/Subnet.svg"),
			DrawioGroupStyle: labelCornerGroupStyle("img/lib/azure2/networking/Subnet.svg", "#005A9E", "#F3F9FD", "#004578", true),
		}, true
	case "azure:peering", "azurerm_virtual_network_peering":
		return IconSpec{
			ID:              "azure:peering",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "gateway",
			DrawioLeafStyle: azure2Icon("networking/Connections.svg"),
		}, true
	case "azure:route_table", "azurerm_route_table", "azurerm_route", "azurerm_subnet_route_table_association":
		return IconSpec{
			ID:              "azure:route_table",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "gateway",
			DrawioLeafStyle: azure2Icon("networking/Route_Tables.svg"),
		}, true
	case "azure:nat", "azurerm_nat_gateway", "azurerm_subnet_nat_gateway_association":
		return IconSpec{
			ID:              "azure:nat",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "gateway",
			DrawioLeafStyle: azure2Icon("networking/NAT.svg"),
		}, true
	case "azure:bastion", "azurerm_bastion_host":
		return IconSpec{
			ID:              "azure:bastion",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "shield",
			DrawioLeafStyle: azure2Icon("networking/Bastions.svg"),
		}, true
	case "azure:private_endpoint", "azurerm_private_endpoint", "azurerm_private_link_service":
		return IconSpec{
			ID:              "azure:private_endpoint",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "gateway",
			DrawioLeafStyle: azure2Icon("networking/Private_Endpoint.svg"),
		}, true
	case "azure:private_dns", "azurerm_private_dns_zone", "azurerm_private_dns_zone_virtual_network_link":
		return IconSpec{
			ID:              "azure:private_dns",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "dns",
			DrawioLeafStyle: azure2Icon("networking/DNS_Private_Resolver.svg"),
		}, true
	case "azure:public_ip", "azurerm_public_ip", "azurerm_public_ip_prefix":
		return IconSpec{
			ID:              "azure:public_ip",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "dns",
			DrawioLeafStyle: azure2Icon("networking/Public_IP_Addresses.svg"),
		}, true
	case "azure:vnet_gateway", "azurerm_virtual_network_gateway", "azurerm_express_route_circuit":
		return IconSpec{
			ID:              "azure:vnet_gateway",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "gateway",
			DrawioLeafStyle: azure2Icon("networking/Virtual_Network_Gateways.svg"),
		}, true
	case "azure:resource_group", "azurerm_resource_group":
		return IconSpec{
			ID:               "azure:resource_group",
			Provider:         "azure",
			FillColor:        "#0078D4",
			StrokeColor:      "#0078D4",
			GroupFillColor:   "none",
			FontColor:        "#004578",
			GroupDashed:      true,
			Glyph:            "cloud",
			DrawioLeafStyle:  azure2Icon("general/Resource_Groups.svg"),
			DrawioGroupStyle: labelCornerGroupStyle("img/lib/azure2/general/Resource_Groups.svg", "#0078D4", "none", "#004578", true),
		}, true
	case "azure:nsg", "azurerm_network_security_group", "azurerm_network_security_rule", "azurerm_subnet_network_security_group_association":
		return IconSpec{
			ID:              "azure:nsg",
			Provider:        "azure",
			FillColor:       "#D83B01",
			StrokeColor:     "#D83B01",
			Glyph:           "shield",
			DrawioLeafStyle: azure2Icon("networking/Network_Security_Groups.svg"),
		}, true
	case "azure:ddos", "azurerm_network_ddos_protection_plan":
		return IconSpec{
			ID:              "azure:ddos",
			Provider:        "azure",
			FillColor:       "#D83B01",
			StrokeColor:     "#D83B01",
			Glyph:           "shield",
			DrawioLeafStyle: azure2Icon("networking/DDoS_Protection_Plans.svg"),
		}, true
	case "azure:firewall", "azurerm_firewall", "azurerm_firewall_policy":
		return IconSpec{
			ID:              "azure:firewall",
			Provider:        "azure",
			FillColor:       "#D83B01",
			StrokeColor:     "#D83B01",
			Glyph:           "shield",
			DrawioLeafStyle: azure2Icon("networking/Firewalls.svg"),
		}, true
	case "azure:lb", "azurerm_lb":
		return IconSpec{
			ID:              "azure:lb",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "lb",
			DrawioLeafStyle: azure2Icon("networking/Load_Balancers.svg"),
		}, true
	case "azure:app_gateway", "azurerm_application_gateway":
		return IconSpec{
			ID:              "azure:app_gateway",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "gateway",
			DrawioLeafStyle: azure2Icon("networking/Application_Gateways.svg"),
		}, true
	case "azure:frontdoor", "azurerm_frontdoor":
		return IconSpec{
			ID:              "azure:frontdoor",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "cdn",
			DrawioLeafStyle: azure2Icon("networking/Front_Doors.svg"),
		}, true
	case "azure:dns", "azurerm_dns_zone", "azurerm_dns_a_record", "azurerm_dns_cname_record":
		return IconSpec{
			ID:              "azure:dns",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "dns",
			DrawioLeafStyle: azure2Icon("networking/DNS_Zones.svg"),
		}, true
	case "azure:key_vault", "azurerm_key_vault", "azurerm_key_vault_secret", "azurerm_key_vault_key":
		return IconSpec{
			ID:              "azure:key_vault",
			Provider:        "azure",
			FillColor:       "#D83B01",
			StrokeColor:     "#D83B01",
			Glyph:           "kms",
			DrawioLeafStyle: azure2Icon("security/Key_Vaults.svg"),
		}, true
	case "azure:lock", "azurerm_management_lock":
		return IconSpec{
			ID:              "azure:lock",
			Provider:        "azure",
			FillColor:       "#D83B01",
			StrokeColor:     "#D83B01",
			Glyph:           "shield",
			DrawioLeafStyle: azure2Icon("management_governance/Compliance.svg"),
		}, true
	case "azure:policy", "azurerm_policy_assignment", "azurerm_policy_definition":
		return IconSpec{
			ID:              "azure:policy",
			Provider:        "azure",
			FillColor:       "#D83B01",
			StrokeColor:     "#D83B01",
			Glyph:           "iam",
			DrawioLeafStyle: azure2Icon("management_governance/Policy.svg"),
		}, true
	case "azure:storage", "azurerm_storage_account", "azurerm_storage_container":
		return IconSpec{
			ID:              "azure:storage",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "storage",
			DrawioLeafStyle: azure2Icon("storage/Storage_Accounts.svg"),
		}, true
	case "azure:postgres", "azurerm_postgresql_flexible_server", "azurerm_postgresql_server":
		return IconSpec{
			ID:              "azure:postgres",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "db",
			DrawioLeafStyle: azure2Icon("databases/Azure_Database_PostgreSQL_Server.svg"),
		}, true
	case "azure:sql", "azurerm_mssql_server", "azurerm_mssql_database":
		return IconSpec{
			ID:              "azure:sql",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "db",
			DrawioLeafStyle: azure2Icon("databases/SQL_Database.svg"),
		}, true
	case "azure:cosmos", "azurerm_cosmosdb_account":
		return IconSpec{
			ID:              "azure:cosmos",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "db",
			DrawioLeafStyle: azure2Icon("databases/Azure_Cosmos_DB.svg"),
		}, true
	case "azure:redis", "azurerm_redis_cache":
		return IconSpec{
			ID:              "azure:redis",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "cache",
			DrawioLeafStyle: azure2Icon("databases/Cache_Redis.svg"),
		}, true
	case "azure:service_bus", "azurerm_servicebus_namespace", "azurerm_servicebus_queue":
		return IconSpec{
			ID:              "azure:service_bus",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "queue",
			DrawioLeafStyle: azure2Icon("integration/Service_Bus.svg"),
		}, true
	case "azure:event_hub", "azurerm_eventhub_namespace":
		return IconSpec{
			ID:              "azure:event_hub",
			Provider:        "azure",
			FillColor:       "#0078D4",
			StrokeColor:     "#0078D4",
			Glyph:           "event",
			DrawioLeafStyle: azure2Icon("analytics/Event_Hubs.svg"),
		}, true
	case "azure:diagnostics", "azurerm_monitor_diagnostic_setting":
		return IconSpec{
			ID:              "azure:diagnostics",
			Provider:        "azure",
			FillColor:       "#107C10",
			StrokeColor:     "#107C10",
			Glyph:           "logs",
			DrawioLeafStyle: azure2Icon("management_governance/Diagnostics_Settings.svg"),
		}, true
	case "azure:monitor":
		return IconSpec{
			ID:              "azure:monitor",
			Provider:        "azure",
			FillColor:       "#107C10",
			StrokeColor:     "#107C10",
			Glyph:           "logs",
			DrawioLeafStyle: azure2Icon("management_governance/Monitor.svg"),
		}, true
	case "azure:log_analytics", "azurerm_log_analytics_workspace":
		return IconSpec{
			ID:              "azure:log_analytics",
			Provider:        "azure",
			FillColor:       "#107C10",
			StrokeColor:     "#107C10",
			Glyph:           "logs",
			DrawioLeafStyle: azure2Icon("management_governance/Log_Analytics_Workspaces.svg"),
		}, true
	case "azure:app_insights", "azurerm_application_insights":
		return IconSpec{
			ID:              "azure:app_insights",
			Provider:        "azure",
			FillColor:       "#107C10",
			StrokeColor:     "#107C10",
			Glyph:           "logs",
			DrawioLeafStyle: azure2Icon("management_governance/Application_Insights.svg"),
		}, true
	case "azure:entra", "azurerm_user_assigned_identity", "azurerm_role_assignment", "azurerm_role_definition":
		return IconSpec{
			ID:              "azure:entra",
			Provider:        "azure",
			FillColor:       "#5C2D91",
			StrokeColor:     "#5C2D91",
			Glyph:           "iam",
			DrawioLeafStyle: azure2Icon("identity/Managed_Identities.svg"),
		}, true

	// Kubernetes
	case "k8s:deploy", "kubernetes_deployment", "kubernetes_deployment_v1":
		return IconSpec{ID: "k8s:deploy", Provider: "k8s", FillColor: "#326CE5", StrokeColor: "#326CE5", Glyph: "k8s", DrawioLeafStyle: k8sIcon("deploy")}, true
	case "k8s:sts", "kubernetes_stateful_set", "kubernetes_stateful_set_v1":
		return IconSpec{ID: "k8s:sts", Provider: "k8s", FillColor: "#326CE5", StrokeColor: "#326CE5", Glyph: "k8s", DrawioLeafStyle: k8sIcon("sts")}, true
	case "k8s:ds", "kubernetes_daemonset":
		return IconSpec{ID: "k8s:ds", Provider: "k8s", FillColor: "#326CE5", StrokeColor: "#326CE5", Glyph: "k8s", DrawioLeafStyle: k8sIcon("ds")}, true
	case "k8s:svc", "kubernetes_service", "kubernetes_service_v1":
		return IconSpec{ID: "k8s:svc", Provider: "k8s", FillColor: "#326CE5", StrokeColor: "#326CE5", Glyph: "gateway", DrawioLeafStyle: k8sIcon("svc")}, true
	case "k8s:ing", "kubernetes_ingress", "kubernetes_ingress_v1":
		return IconSpec{ID: "k8s:ing", Provider: "k8s", FillColor: "#326CE5", StrokeColor: "#326CE5", Glyph: "lb", DrawioLeafStyle: k8sIcon("ing")}, true
	case "k8s:secret", "kubernetes_secret", "kubernetes_secret_v1":
		return IconSpec{ID: "k8s:secret", Provider: "k8s", FillColor: "#326CE5", StrokeColor: "#326CE5", Glyph: "kms", DrawioLeafStyle: k8sIcon("secret")}, true
	case "k8s:cm", "kubernetes_config_map", "kubernetes_config_map_v1":
		return IconSpec{ID: "k8s:cm", Provider: "k8s", FillColor: "#326CE5", StrokeColor: "#326CE5", Glyph: "storage", DrawioLeafStyle: k8sIcon("cm")}, true
	case "k8s:pvc", "kubernetes_persistent_volume_claim":
		return IconSpec{ID: "k8s:pvc", Provider: "k8s", FillColor: "#326CE5", StrokeColor: "#326CE5", Glyph: "storage", DrawioLeafStyle: k8sIcon("pvc")}, true
	case "k8s:pv", "kubernetes_persistent_volume":
		return IconSpec{ID: "k8s:pv", Provider: "k8s", FillColor: "#326CE5", StrokeColor: "#326CE5", Glyph: "storage", DrawioLeafStyle: k8sIcon("pv")}, true
	case "k8s:sa", "kubernetes_service_account", "kubernetes_service_account_v1":
		return IconSpec{ID: "k8s:sa", Provider: "k8s", FillColor: "#326CE5", StrokeColor: "#326CE5", Glyph: "iam", DrawioLeafStyle: k8sIcon("sa")}, true
	case "k8s:role", "kubernetes_role", "kubernetes_role_binding":
		return IconSpec{ID: "k8s:role", Provider: "k8s", FillColor: "#326CE5", StrokeColor: "#326CE5", Glyph: "iam", DrawioLeafStyle: k8sIcon("role")}, true
	case "k8s:c_role", "kubernetes_cluster_role", "kubernetes_cluster_role_binding":
		return IconSpec{ID: "k8s:c_role", Provider: "k8s", FillColor: "#326CE5", StrokeColor: "#326CE5", Glyph: "iam", DrawioLeafStyle: k8sIcon("c_role")}, true
	case "k8s:netpol", "kubernetes_network_policy", "kubernetes_network_policy_v1":
		return IconSpec{ID: "k8s:netpol", Provider: "k8s", FillColor: "#326CE5", StrokeColor: "#326CE5", Glyph: "shield", DrawioLeafStyle: k8sIcon("netpol")}, true
	case "k8s:cronjob", "kubernetes_cron_job_v1":
		return IconSpec{ID: "k8s:cronjob", Provider: "k8s", FillColor: "#326CE5", StrokeColor: "#326CE5", Glyph: "event", DrawioLeafStyle: k8sIcon("cronjob")}, true
	case "k8s:job", "kubernetes_job":
		return IconSpec{ID: "k8s:job", Provider: "k8s", FillColor: "#326CE5", StrokeColor: "#326CE5", Glyph: "compute", DrawioLeafStyle: k8sIcon("job")}, true
	case "k8s:ns", "kubernetes_namespace", "kubernetes_namespace_v1":
		return IconSpec{
			ID:               "k8s:ns",
			Provider:         "k8s",
			FillColor:        "#326CE5",
			StrokeColor:      "#326CE5",
			GroupFillColor:   "#F0F5FF",
			FontColor:        "#1D4ED8",
			GroupDashed:      true,
			Glyph:            "k8s",
			DrawioLeafStyle:  k8sIcon("ns"),
			DrawioGroupStyle: labelCornerGroupStyle(InlineDataURI("#326CE5", "k8s"), "#326CE5", "#F0F5FF", "#1D4ED8", true),
		}, true
	case "k8s:cluster":
		return IconSpec{
			ID:               "k8s:cluster",
			Provider:         "k8s",
			FillColor:        "#326CE5",
			StrokeColor:      "#326CE5",
			GroupFillColor:   "none",
			FontColor:        "#1D4ED8",
			Glyph:            "k8s",
			DrawioLeafStyle:  k8sIcon("control_plane"),
			DrawioGroupStyle: labelCornerGroupStyle(InlineDataURI("#326CE5", "k8s"), "#326CE5", "none", "#1D4ED8", false),
		}, true
	case "k8s:pod":
		return IconSpec{ID: "k8s:pod", Provider: "k8s", FillColor: "#326CE5", StrokeColor: "#326CE5", Glyph: "container", DrawioLeafStyle: k8sIcon("pod")}, true
	case "k8s:node":
		return IconSpec{ID: "k8s:node", Provider: "k8s", FillColor: "#326CE5", StrokeColor: "#326CE5", Glyph: "compute", DrawioLeafStyle: k8sIcon("node")}, true
	case "k8s:control_plane":
		return IconSpec{ID: "k8s:control_plane", Provider: "k8s", FillColor: "#326CE5", StrokeColor: "#326CE5", Glyph: "k8s", DrawioLeafStyle: k8sIcon("control_plane")}, true
	case "k8s:api":
		return IconSpec{ID: "k8s:api", Provider: "k8s", FillColor: "#326CE5", StrokeColor: "#326CE5", Glyph: "gateway", DrawioLeafStyle: k8sIcon("api")}, true
	case "k8s:etcd":
		return IconSpec{ID: "k8s:etcd", Provider: "k8s", FillColor: "#326CE5", StrokeColor: "#326CE5", Glyph: "db", DrawioLeafStyle: k8sIcon("etcd")}, true
	case "k8s:hpa":
		return IconSpec{ID: "k8s:hpa", Provider: "k8s", FillColor: "#326CE5", StrokeColor: "#326CE5", Glyph: "asg", DrawioLeafStyle: k8sIcon("hpa")}, true

	// GCP (crisp inline SVG badges with Google 4-color category palette)
	case "gcp:client":
		return IconSpec{ID: "gcp:client", Provider: "gcp", FillColor: "#232F3E", StrokeColor: "#232F3E", Glyph: "client", DrawioLeafStyle: inlineBadgeDrawioStyle("#232F3E", "client")}, true
	case "gcp:project", "google_project":
		return IconSpec{
			ID:               "gcp:project",
			Provider:         "gcp",
			FillColor:        "#4285F4",
			StrokeColor:      "#4285F4",
			GroupFillColor:   "none",
			FontColor:        "#174EA6",
			GroupDashed:      true,
			Glyph:            "cloud",
			DrawioLeafStyle:  inlineBadgeDrawioStyle("#4285F4", "cloud"),
			DrawioGroupStyle: labelCornerGroupStyle(InlineDataURI("#4285F4", "cloud"), "#4285F4", "none", "#174EA6", true),
		}, true
	case "gcp:gke", "google_container_cluster":
		return IconSpec{
			ID:               "gcp:gke",
			Provider:         "gcp",
			FillColor:        "#4285F4",
			StrokeColor:      "#4285F4",
			GroupFillColor:   "#F0F6FF",
			FontColor:        "#174EA6",
			Glyph:            "eks",
			DrawioLeafStyle:  inlineBadgeDrawioStyle("#4285F4", "eks"),
			DrawioGroupStyle: labelCornerGroupStyle(InlineDataURI("#4285F4", "eks"), "#4285F4", "#F0F6FF", "#174EA6", false),
		}, true
	case "gcp:node_pool", "google_container_node_pool":
		return IconSpec{ID: "gcp:node_pool", Provider: "gcp", FillColor: "#4285F4", StrokeColor: "#4285F4", Glyph: "compute", DrawioLeafStyle: inlineBadgeDrawioStyle("#4285F4", "compute")}, true
	case "gcp:fleet", "google_gke_hub_membership", "google_gke_hub_feature":
		return IconSpec{ID: "gcp:fleet", Provider: "gcp", FillColor: "#4285F4", StrokeColor: "#4285F4", Glyph: "k8s", DrawioLeafStyle: inlineBadgeDrawioStyle("#4285F4", "k8s")}, true
	case "gcp:artifact_registry", "google_artifact_registry_repository", "google_container_registry":
		return IconSpec{ID: "gcp:artifact_registry", Provider: "gcp", FillColor: "#4285F4", StrokeColor: "#4285F4", Glyph: "container", DrawioLeafStyle: inlineBadgeDrawioStyle("#4285F4", "container")}, true
	case "gcp:compute", "google_compute_instance", "google_compute_instance_template":
		return IconSpec{ID: "gcp:compute", Provider: "gcp", FillColor: "#4285F4", StrokeColor: "#4285F4", Glyph: "compute", DrawioLeafStyle: inlineBadgeDrawioStyle("#4285F4", "compute")}, true
	case "gcp:cloud_run", "google_cloud_run_service", "google_cloud_run_v2_service":
		return IconSpec{ID: "gcp:cloud_run", Provider: "gcp", FillColor: "#4285F4", StrokeColor: "#4285F4", Glyph: "container", DrawioLeafStyle: inlineBadgeDrawioStyle("#4285F4", "container")}, true
	case "gcp:functions", "google_cloudfunctions_function", "google_cloudfunctions2_function":
		return IconSpec{ID: "gcp:functions", Provider: "gcp", FillColor: "#4285F4", StrokeColor: "#4285F4", Glyph: "lambda", DrawioLeafStyle: inlineBadgeDrawioStyle("#4285F4", "lambda")}, true
	case "gcp:vpc", "google_compute_network", "google_compute_shared_vpc_host_project", "google_compute_shared_vpc_service_project":
		return IconSpec{
			ID:               "gcp:vpc",
			Provider:         "gcp",
			FillColor:        "#34A853",
			StrokeColor:      "#34A853",
			GroupFillColor:   "#EEF8F1",
			FontColor:        "#137333",
			Glyph:            "vpc",
			DrawioLeafStyle:  inlineBadgeDrawioStyle("#34A853", "vpc"),
			DrawioGroupStyle: labelCornerGroupStyle(InlineDataURI("#34A853", "vpc"), "#34A853", "#EEF8F1", "#137333", false),
		}, true
	case "gcp:subnet", "google_compute_subnetwork":
		return IconSpec{
			ID:               "gcp:subnet",
			Provider:         "gcp",
			FillColor:        "#1E8E3E",
			StrokeColor:      "#1E8E3E",
			GroupFillColor:   "#F4FBF6",
			FontColor:        "#137333",
			GroupDashed:      true,
			Glyph:            "subnet_priv",
			DrawioLeafStyle:  inlineBadgeDrawioStyle("#1E8E3E", "subnet_priv"),
			DrawioGroupStyle: labelCornerGroupStyle(InlineDataURI("#1E8E3E", "subnet_priv"), "#1E8E3E", "#F4FBF6", "#137333", true),
		}, true
	case "gcp:router", "google_compute_router", "google_compute_router_nat":
		return IconSpec{ID: "gcp:router", Provider: "gcp", FillColor: "#34A853", StrokeColor: "#34A853", Glyph: "gateway", DrawioLeafStyle: inlineBadgeDrawioStyle("#34A853", "gateway")}, true
	case "gcp:lb", "google_compute_forwarding_rule", "google_compute_global_forwarding_rule", "google_compute_backend_service", "google_compute_global_address":
		return IconSpec{ID: "gcp:lb", Provider: "gcp", FillColor: "#34A853", StrokeColor: "#34A853", Glyph: "lb", DrawioLeafStyle: inlineBadgeDrawioStyle("#34A853", "lb")}, true
	case "gcp:dns", "google_dns_managed_zone", "google_dns_record_set":
		return IconSpec{ID: "gcp:dns", Provider: "gcp", FillColor: "#34A853", StrokeColor: "#34A853", Glyph: "dns", DrawioLeafStyle: inlineBadgeDrawioStyle("#34A853", "dns")}, true
	case "gcp:storage", "google_storage_bucket", "google_filestore_instance":
		return IconSpec{ID: "gcp:storage", Provider: "gcp", FillColor: "#34A853", StrokeColor: "#34A853", Glyph: "storage", DrawioLeafStyle: inlineBadgeDrawioStyle("#34A853", "storage")}, true
	case "gcp:firewall", "google_compute_firewall", "google_compute_network_firewall_policy":
		return IconSpec{ID: "gcp:firewall", Provider: "gcp", FillColor: "#EA4335", StrokeColor: "#EA4335", Glyph: "shield", DrawioLeafStyle: inlineBadgeDrawioStyle("#EA4335", "shield")}, true
	case "gcp:iam", "google_service_account", "google_iam_policy", "google_project_iam_member", "google_project_iam_binding", "google_service_account_iam_member":
		return IconSpec{ID: "gcp:iam", Provider: "gcp", FillColor: "#EA4335", StrokeColor: "#EA4335", Glyph: "iam", DrawioLeafStyle: inlineBadgeDrawioStyle("#EA4335", "iam")}, true
	case "gcp:kms", "google_kms_crypto_key", "google_kms_key_ring", "google_secret_manager_secret", "google_binary_authorization_policy":
		return IconSpec{ID: "gcp:kms", Provider: "gcp", FillColor: "#EA4335", StrokeColor: "#EA4335", Glyph: "kms", DrawioLeafStyle: inlineBadgeDrawioStyle("#EA4335", "kms")}, true
	case "gcp:sql", "google_sql_database_instance", "google_sql_database", "google_spanner_instance", "google_bigquery_dataset":
		return IconSpec{ID: "gcp:sql", Provider: "gcp", FillColor: "#1A73E8", StrokeColor: "#1A73E8", Glyph: "db", DrawioLeafStyle: inlineBadgeDrawioStyle("#1A73E8", "db")}, true
	case "gcp:redis", "google_redis_instance":
		return IconSpec{ID: "gcp:redis", Provider: "gcp", FillColor: "#1A73E8", StrokeColor: "#1A73E8", Glyph: "cache", DrawioLeafStyle: inlineBadgeDrawioStyle("#1A73E8", "cache")}, true
	case "gcp:pubsub", "google_pubsub_topic", "google_pubsub_subscription":
		return IconSpec{ID: "gcp:pubsub", Provider: "gcp", FillColor: "#F29900", StrokeColor: "#F29900", Glyph: "queue", DrawioLeafStyle: inlineBadgeDrawioStyle("#F29900", "queue")}, true
	case "gcp:logs", "google_monitoring_alert_policy", "google_monitoring_dashboard", "google_logging_project_sink":
		return IconSpec{ID: "gcp:logs", Provider: "gcp", FillColor: "#F29900", StrokeColor: "#F29900", Glyph: "logs", DrawioLeafStyle: inlineBadgeDrawioStyle("#F29900", "logs")}, true

	// Cloudflare
	case "cloudflare:tunnel", "cloudflare_tunnel", "cloudflare_zero_trust_tunnel_cloudflared":
		return IconSpec{ID: "cloudflare:tunnel", Provider: "cloudflare", FillColor: "#F38020", StrokeColor: "#F38020", Glyph: "gateway", DrawioLeafStyle: inlineBadgeDrawioStyle("#F38020", "gateway")}, true
	case "cloudflare:dns", "cloudflare_zone", "cloudflare_record", "cloudflare_dns_record":
		return IconSpec{ID: "cloudflare:dns", Provider: "cloudflare", FillColor: "#F38020", StrokeColor: "#F38020", Glyph: "dns", DrawioLeafStyle: inlineBadgeDrawioStyle("#F38020", "dns")}, true
	case "cloudflare:waf", "cloudflare_ruleset", "cloudflare_firewall_rule":
		return IconSpec{ID: "cloudflare:waf", Provider: "cloudflare", FillColor: "#F38020", StrokeColor: "#F38020", Glyph: "shield", DrawioLeafStyle: inlineBadgeDrawioStyle("#F38020", "shield")}, true
	case "cloudflare:worker", "cloudflare_workers_script", "cloudflare_worker_script":
		return IconSpec{ID: "cloudflare:worker", Provider: "cloudflare", FillColor: "#F38020", StrokeColor: "#F38020", Glyph: "lambda", DrawioLeafStyle: inlineBadgeDrawioStyle("#F38020", "lambda")}, true
	case "cloudflare:r2", "cloudflare_r2_bucket", "cloudflare_workers_kv_namespace":
		return IconSpec{ID: "cloudflare:r2", Provider: "cloudflare", FillColor: "#F38020", StrokeColor: "#F38020", Glyph: "storage", DrawioLeafStyle: inlineBadgeDrawioStyle("#F38020", "storage")}, true
	case "cloudflare:d1", "cloudflare_d1_database":
		return IconSpec{ID: "cloudflare:d1", Provider: "cloudflare", FillColor: "#F38020", StrokeColor: "#F38020", Glyph: "db", DrawioLeafStyle: inlineBadgeDrawioStyle("#F38020", "db")}, true
	}

	return IconSpec{}, false
}

// Resolve selects an IconSpec from explicit icon fields, metadata, or cloud resource
// tokens present in label/sublabel. It returns (_, false) for generic non-cloud nodes
// so code-level diagrams remain clean rounded boxes.
func Resolve(
	iconField, role, networkZone, label, sublabel string,
	metadata map[string]string,
	isContainer bool,
) (IconSpec, bool) {
	candidates := []string{strings.TrimSpace(iconField)}
	if len(metadata) > 0 {
		candidates = append(candidates, strings.TrimSpace(metadata["icon"]), strings.TrimSpace(metadata["resource_type"]))
	}

	var spec IconSpec
	var ok bool
	for _, cand := range candidates {
		if cand == "" {
			continue
		}
		if spec, ok = LookupByID(cand); ok {
			break
		}
	}

	if !ok {
		for _, text := range []string{sublabel, label} {
			if tok := tfResourceTokenRe.FindString(strings.ToLower(text)); tok != "" {
				if spec, ok = LookupByID(tok); ok {
					break
				}
			}
		}
	}

	if !ok {
		return IconSpec{}, false
	}

	// Refine AWS subnet container framing by public vs private network zone or label.
	if isContainer && (spec.ID == "aws:private_subnet" || strings.EqualFold(role, "subnet")) && spec.Provider == "aws" {
		if strings.Contains(strings.ToLower(networkZone), "public") ||
			strings.Contains(strings.ToLower(label), "public") {
			if pub, found := LookupByID("aws:public_subnet"); found {
				spec = pub
			}
		}
	}

	return spec, true
}
