package extract

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"github.com/amanmagar/drawctl/pkg/facts"
)

func init() {
	RegisterScanner(&TFScanner{})
}

// TFScanner extracts declarative Terraform and OpenTofu (.tf / .tofu) facts
// using pure-Go HCL2 AST parsing without shelling out to external binaries.
type TFScanner struct{}

// Name returns the scanner identifier.
func (s *TFScanner) Name() string {
	return "terraform"
}

type tfSGRuleMeta struct {
	direction string
	protocol  string
	ports     []string
	cidrs     []string
	refs      []string
}

type tfParsedResource struct {
	fact        facts.TFResourceFact
	cls         TFResourceClassification
	isData      bool
	demoted     bool
	attrRefs    map[string][]string
	attrStrings map[string]string
	attrBools   map[string]bool
	cidrBlocks  []string
	ports       []string
	sgRules     []tfSGRuleMeta
}

type tfParsedModule struct {
	fact    facts.TFModuleFact
	refs    []string
	demoted bool
}

type tfSensitiveVarAcc struct {
	name       string
	sourcePath string
	consumers  map[string]bool
}

var safeTFStringAttrs = map[string]bool{
	"protocol":               true,
	"type":                   true,
	"direction":              true,
	"access":                 true,
	"port":                   true,
	"from_port":              true,
	"to_port":                true,
	"destination_port_range": true,
	"source_port_range":      true,
	"cidr_ipv4":              true,
	"cidr_ipv6":              true,
	"cidr_block":             true,
	"role":                   true,
	"role_definition_name":   true,
	"hostname":               true,
	"secret_id":              true,
	"tier":                   true,
}

var safeTFBoolAttrs = map[string]bool{
	"internal":                true,
	"map_public_ip_on_launch": true,
}

var safeTFCIDRAttrs = map[string]bool{
	"cidr_blocks":      true,
	"ipv6_cidr_blocks": true,
	"source_ranges":    true,
	"destination_ranges": true,
}

var safeTFPortListAttrs = map[string]bool{
	"ports":                   true,
	"destination_port_ranges": true,
}

// Scan parses .tf and .tofu files into sc.Facts using hclsyntax.
func (s *TFScanner) Scan(ctx context.Context, sc *ScanContext) error {
	if sc == nil || sc.Facts == nil {
		return nil
	}

	var tfFiles []FileEntry
	for _, f := range sc.Files {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if f.IsDir || facts.IsBlockedSecretFile(f.RelPath) {
			continue
		}
		if f.Ext == ".tf" || f.Ext == ".tofu" {
			tfFiles = append(tfFiles, f)
		}
	}

	if len(tfFiles) == 0 {
		return nil
	}

	slices.SortFunc(tfFiles, func(a, b FileEntry) int {
		return strings.Compare(a.RelPath, b.RelPath)
	})

	if !slices.Contains(sc.Facts.Languages, "terraform") {
		sc.Facts.Languages = append(sc.Facts.Languages, "terraform")
	}
	if sc.Facts.Terraform == nil {
		sc.Facts.Terraform = &facts.TerraformFacts{
			Providers: []string{},
			Modules:   []facts.TFModuleFact{},
			Resources: []facts.TFResourceFact{},
			Variables: []facts.TFVariableFact{},
			Outputs:   []facts.TFOutputFact{},
		}
	}

	requiredProviders := make(map[string]bool)
	declaredProviders := make(map[string]bool)
	sensitiveVars := make(map[string]*tfSensitiveVarAcc)
	localRefs := make(map[string][]string)
	var parsedResources []*tfParsedResource
	var parsedModules []tfParsedModule

	for _, f := range tfFiles {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}

		data, err := sc.ReadFile(f.RelPath)
		if err != nil {
			return err
		}

		hclFile, diags := hclsyntax.ParseConfig(data, f.RelPath, hcl.Pos{Line: 1, Column: 1})
		if hclFile == nil || hclFile.Body == nil || diags.HasErrors() {
			return fmt.Errorf("parse terraform %q: %s", f.RelPath, diags.Error())
		}

		body, ok := hclFile.Body.(*hclsyntax.Body)
		if !ok || body == nil {
			continue
		}

		demoted := sc.DemotePath != nil && sc.DemotePath(f.RelPath)

		for _, block := range body.Blocks {
			if block == nil || block.Body == nil {
				continue
			}
			loc := fmt.Sprintf("%s:%d", f.RelPath, block.TypeRange.Start.Line)

			switch block.Type {
			case "terraform":
				extractRequiredProviders(block.Body, requiredProviders)

			case "provider":
				if len(block.Labels) >= 1 && strings.TrimSpace(block.Labels[0]) != "" {
					declaredProviders[strings.TrimSpace(block.Labels[0])] = true
				}

			case "module":
				if len(block.Labels) < 1 {
					continue
				}
				modName := strings.TrimSpace(block.Labels[0])
				if modName == "" {
					continue
				}
				modSource := extractLiteralStringAttr(block.Body.Attributes["source"])
				modRefs := extractBodyReferences(block.Body, map[string]bool{
					"source":    true,
					"version":   true,
					"providers": true,
				})
				modFact := facts.TFModuleFact{
					Name:   modName,
					Source: modSource,
					Path:   loc,
				}
				sc.Facts.Terraform.Modules = append(sc.Facts.Terraform.Modules, modFact)
				parsedModules = append(parsedModules, tfParsedModule{
					fact:    modFact,
					refs:    modRefs,
					demoted: demoted,
				})

			case "variable":
				if len(block.Labels) < 1 {
					continue
				}
				varName := strings.TrimSpace(block.Labels[0])
				if varName == "" {
					continue
				}
				// Strictly read ONLY name, sensitive flag, and provenance.
				// Never read or inspect the "default" attribute.
				isSensitive := extractLiteralBoolAttr(block.Body.Attributes["sensitive"])
				sc.Facts.Terraform.Variables = append(sc.Facts.Terraform.Variables, facts.TFVariableFact{
					Name:      varName,
					Sensitive: isSensitive,
					Path:      loc,
				})
				if isSensitive {
					if _, exists := sensitiveVars[varName]; !exists {
						sensitiveVars[varName] = &tfSensitiveVarAcc{
							name:       varName,
							sourcePath: loc,
							consumers:  make(map[string]bool),
						}
					}
				}

			case "output":
				if len(block.Labels) < 1 {
					continue
				}
				outName := strings.TrimSpace(block.Labels[0])
				if outName == "" {
					continue
				}
				isSensitive := extractLiteralBoolAttr(block.Body.Attributes["sensitive"])
				sc.Facts.Terraform.Outputs = append(sc.Facts.Terraform.Outputs, facts.TFOutputFact{
					Name:      outName,
					Sensitive: isSensitive,
					Path:      loc,
				})

			case "locals":
				for attrName, attr := range block.Body.Attributes {
					if attr == nil || attr.Expr == nil {
						continue
					}
					refs := extractExprReferences(attr.Expr)
					if len(refs) > 0 {
						localKey := "local." + attrName
						localRefs[localKey] = append(localRefs[localKey], refs...)
					}
				}

			case "resource", "data":
				if len(block.Labels) < 2 {
					continue
				}
				resType := strings.TrimSpace(block.Labels[0])
				resName := strings.TrimSpace(block.Labels[1])
				if resType == "" || resName == "" {
					continue
				}
				isData := block.Type == "data"
				parsed := parseTFResourceBlock(resType, resName, loc, isData, demoted, block.Body)
				parsedResources = append(parsedResources, parsed)
			}
		}
	}

	// Merge providers deterministically: keep required_providers sources, plus
	// declared providers not already covered by a matching "<ns>/<name>" source.
	providerSet := make(map[string]bool, len(requiredProviders)+len(declaredProviders))
	for p := range requiredProviders {
		providerSet[p] = true
	}
	for dp := range declaredProviders {
		covered := false
		for rp := range requiredProviders {
			if rp == dp || strings.HasSuffix(rp, "/"+dp) {
				covered = true
				break
			}
		}
		if !covered {
			providerSet[dp] = true
		}
	}
	providers := make([]string, 0, len(providerSet))
	for p := range providerSet {
		providers = append(providers, p)
	}
	slices.Sort(providers)
	sc.Facts.Terraform.Providers = append(sc.Facts.Terraform.Providers, providers...)
	sc.Facts.Terraform.Providers = dedupSortedStrings(sc.Facts.Terraform.Providers)

	// Deduplicate localRefs.
	for k, v := range localRefs {
		localRefs[k] = dedupSortedStrings(v)
	}

	// Layer 2 refinement + Zero-loss binding promotion & compact/full materialization.
	promoteTerraformBindings(sc, parsedResources, parsedModules, sensitiveVars, localRefs)
	return nil
}

func extractRequiredProviders(tfBody *hclsyntax.Body, out map[string]bool) {
	if tfBody == nil {
		return
	}
	for _, blk := range tfBody.Blocks {
		if blk == nil || blk.Type != "required_providers" || blk.Body == nil {
			continue
		}
		attrNames := sortedAttrNames(blk.Body.Attributes)
		for _, localName := range attrNames {
			attr := blk.Body.Attributes[localName]
			source := extractProviderSourceFromExpr(attr.Expr)
			if source != "" {
				out[source] = true
			} else if localName != "" {
				out[localName] = true
			}
		}
	}
}

func extractProviderSourceFromExpr(expr hclsyntax.Expression) string {
	obj, ok := expr.(*hclsyntax.ObjectConsExpr)
	if !ok || obj == nil {
		return ""
	}
	for _, item := range obj.Items {
		keyName := extractObjectKeyName(item.KeyExpr)
		if keyName == "source" {
			return extractLiteralStringExpr(item.ValueExpr)
		}
	}
	return ""
}

func parseTFResourceBlock(
	resType string,
	resName string,
	loc string,
	isData bool,
	demoted bool,
	body *hclsyntax.Body,
) *tfParsedResource {
	address := resType + "." + resName
	if isData {
		address = "data." + address
	}

	cls := ClassifyTFResource(resType, isData)
	provider := inferTFProvider(body, resType)
	dependsOn := extractDependsOn(body.Attributes["depends_on"])
	references := extractBodyReferences(body, map[string]bool{
		"depends_on": true,
		"provider":   true,
	})

	attrRefs := make(map[string][]string)
	attrStrings := make(map[string]string)
	attrBools := make(map[string]bool)
	var cidrBlocks []string
	var ports []string

	attrNames := sortedAttrNames(body.Attributes)
	for _, name := range attrNames {
		attr := body.Attributes[name]
		if attr == nil || attr.Expr == nil {
			continue
		}
		lowerName := strings.ToLower(name)
		if refs := extractExprReferences(attr.Expr); len(refs) > 0 {
			attrRefs[lowerName] = refs
		}

		if safeTFStringAttrs[lowerName] {
			if val := extractScalarStringOrIntExpr(attr.Expr); val != "" {
				attrStrings[lowerName] = val
			}
		}
		if safeTFBoolAttrs[lowerName] {
			if b, ok := extractLiteralBoolExpr(attr.Expr); ok {
				attrBools[lowerName] = b
			}
		}
		if safeTFCIDRAttrs[lowerName] {
			cidrBlocks = append(cidrBlocks, extractStringListExpr(attr.Expr)...)
		}
		if safeTFPortListAttrs[lowerName] {
			ports = append(ports, extractStringOrIntListExpr(attr.Expr)...)
		}
	}

	if v := attrStrings["port"]; v != "" {
		ports = append(ports, v)
	}
	if v := attrStrings["from_port"]; v != "" {
		to := attrStrings["to_port"]
		ports = append(ports, formatPortRange(v, to))
	}
	if v := attrStrings["destination_port_range"]; v != "" {
		ports = append(ports, v)
	}
	if v := attrStrings["cidr_ipv4"]; v != "" {
		cidrBlocks = append(cidrBlocks, v)
	}
	if v := attrStrings["cidr_ipv6"]; v != "" {
		cidrBlocks = append(cidrBlocks, v)
	}

	sgRules := extractInlineSGRules(body)
	for _, r := range sgRules {
		ports = append(ports, r.ports...)
		cidrBlocks = append(cidrBlocks, r.cidrs...)
	}

	// Refine NetworkZone using safe structural attributes and resource naming.
	networkZone := refineNetworkZone(resType, resName, cls, attrBools, attrStrings, body)

	return &tfParsedResource{
		fact: facts.TFResourceFact{
			Type:        resType,
			Name:        resName,
			Address:     address,
			Provider:    provider,
			Plane:       cls.Plane,
			Role:        cls.Role,
			NetworkZone: networkZone,
			BindingKind: cls.BindingKind,
			DependsOn:   dependsOn,
			References:  references,
			Path:        loc,
		},
		cls:         cls,
		isData:      isData,
		demoted:     demoted,
		attrRefs:    attrRefs,
		attrStrings: attrStrings,
		attrBools:   attrBools,
		cidrBlocks:  dedupSortedStrings(cidrBlocks),
		ports:       dedupSortedStrings(ports),
		sgRules:     sgRules,
	}
}

func refineNetworkZone(
	resType string,
	resName string,
	cls TFResourceClassification,
	attrBools map[string]bool,
	attrStrings map[string]string,
	body *hclsyntax.Body,
) string {
	zone := cls.NetworkZone
	lowerName := strings.ToLower(resName)

	switch resType {
	case "aws_subnet", "google_compute_subnetwork", "azurerm_subnet":
		if pub, ok := attrBools["map_public_ip_on_launch"]; ok {
			if pub {
				return "public"
			}
			return "private"
		}
		if containsAny(lowerName, "public", "dmz", "edge", "ingress") {
			return "public"
		}
		if containsAny(lowerName, "private", "app", "db", "data", "isolated", "internal") {
			return "private"
		}
		if tagsAttr := body.Attributes["tags"]; tagsAttr != nil {
			tier := strings.ToLower(extractObjectKeyStringValue(tagsAttr.Expr, "Tier"))
			tagName := strings.ToLower(extractObjectKeyStringValue(tagsAttr.Expr, "Name"))
			combined := tier + " " + tagName
			if containsAny(combined, "public", "dmz") {
				return "public"
			}
			if containsAny(combined, "private", "isolated", "data") {
				return "private"
			}
		}
	case "aws_lb", "aws_alb":
		if internal, ok := attrBools["internal"]; ok {
			if internal {
				return "private"
			}
			return "public"
		}
	}

	if zone == "" {
		if attrStrings["cidr_ipv4"] == "0.0.0.0/0" || attrStrings["cidr_ipv6"] == "::/0" {
			return "public"
		}
	}
	return zone
}

func extractInlineSGRules(body *hclsyntax.Body) []tfSGRuleMeta {
	if body == nil {
		return nil
	}
	var out []tfSGRuleMeta
	for _, blk := range body.Blocks {
		if blk == nil || blk.Body == nil {
			continue
		}
		switch blk.Type {
		case "ingress", "egress", "allow", "security_rule":
			dir := blk.Type
			if dir == "allow" {
				dir = "ingress"
			}
			if d := extractScalarStringOrIntExpr(attrExpr(blk.Body, "direction")); d != "" {
				dir = strings.ToLower(d)
			}
			proto := strings.ToLower(extractScalarStringOrIntExpr(attrExpr(blk.Body, "protocol")))
			if proto == "-1" {
				proto = "all"
			}
			var ports []string
			if fp := extractScalarStringOrIntExpr(attrExpr(blk.Body, "from_port")); fp != "" {
				tp := extractScalarStringOrIntExpr(attrExpr(blk.Body, "to_port"))
				ports = append(ports, formatPortRange(fp, tp))
			}
			if dp := extractScalarStringOrIntExpr(attrExpr(blk.Body, "destination_port_range")); dp != "" {
				ports = append(ports, dp)
			}
			ports = append(ports, extractStringOrIntListExpr(attrExpr(blk.Body, "ports"))...)
			ports = append(ports, extractStringOrIntListExpr(attrExpr(blk.Body, "destination_port_ranges"))...)

			var cidrs []string
			cidrs = append(cidrs, extractStringListExpr(attrExpr(blk.Body, "cidr_blocks"))...)
			cidrs = append(cidrs, extractStringListExpr(attrExpr(blk.Body, "ipv6_cidr_blocks"))...)
			cidrs = append(cidrs, extractStringListExpr(attrExpr(blk.Body, "source_ranges"))...)

			refs := extractBodyReferences(blk.Body, nil)
			out = append(out, tfSGRuleMeta{
				direction: dir,
				protocol:  proto,
				ports:     dedupSortedStrings(ports),
				cidrs:     dedupSortedStrings(cidrs),
				refs:      refs,
			})
		}
	}
	return out
}

func attrExpr(body *hclsyntax.Body, name string) hclsyntax.Expression {
	if body == nil {
		return nil
	}
	attr, ok := body.Attributes[name]
	if !ok || attr == nil {
		return nil
	}
	return attr.Expr
}

func inferTFProvider(body *hclsyntax.Body, resType string) string {
	if body != nil {
		if attr, ok := body.Attributes["provider"]; ok && attr != nil && attr.Expr != nil {
			if tr, ok := attr.Expr.(*hclsyntax.ScopeTraversalExpr); ok && len(tr.Traversal) > 0 {
				if root, ok := tr.Traversal[0].(hcl.TraverseRoot); ok && root.Name != "" {
					return root.Name
				}
			}
		}
	}
	return tfProviderPrefix(resType)
}

func extractDependsOn(attr *hclsyntax.Attribute) []string {
	if attr == nil || attr.Expr == nil {
		return []string{}
	}
	tuple, ok := attr.Expr.(*hclsyntax.TupleConsExpr)
	if !ok || tuple == nil {
		return extractExprReferences(attr.Expr)
	}
	out := make([]string, 0, len(tuple.Exprs))
	for _, elem := range tuple.Exprs {
		out = append(out, extractExprReferences(elem)...)
	}
	return dedupSortedStrings(out)
}

func extractBodyReferences(body *hclsyntax.Body, skipAttrs map[string]bool) []string {
	if body == nil {
		return []string{}
	}
	var refs []string
	for _, name := range sortedAttrNames(body.Attributes) {
		if skipAttrs != nil && skipAttrs[name] {
			continue
		}
		attr := body.Attributes[name]
		if attr == nil || attr.Expr == nil {
			continue
		}
		refs = append(refs, extractExprReferences(attr.Expr)...)
	}
	for _, blk := range body.Blocks {
		if blk == nil || blk.Body == nil {
			continue
		}
		// Skip HCL dynamic block iterator local variables when extracting static refs,
		// while still scanning nested attributes/content blocks.
		refs = append(refs, extractBodyReferences(blk.Body, skipAttrs)...)
	}
	return dedupSortedStrings(refs)
}

func extractExprReferences(expr hclsyntax.Expression) []string {
	if expr == nil {
		return nil
	}
	vars := expr.Variables()
	if len(vars) == 0 {
		return nil
	}
	var out []string
	for _, tr := range vars {
		if addr := canonicalTraversalAddress(tr); addr != "" {
			out = append(out, addr)
		}
	}
	return dedupSortedStrings(out)
}

func canonicalTraversalAddress(tr hcl.Traversal) string {
	if len(tr) < 2 {
		return ""
	}
	root, ok := tr[0].(hcl.TraverseRoot)
	if !ok || root.Name == "" {
		return ""
	}
	switch root.Name {
	case "each", "count", "self", "path", "terraform":
		return ""
	case "var", "local", "module":
		attr, ok := tr[1].(hcl.TraverseAttr)
		if !ok || attr.Name == "" {
			return ""
		}
		return root.Name + "." + attr.Name
	case "data":
		if len(tr) < 3 {
			return ""
		}
		a1, ok1 := tr[1].(hcl.TraverseAttr)
		a2, ok2 := tr[2].(hcl.TraverseAttr)
		if !ok1 || !ok2 || a1.Name == "" || a2.Name == "" {
			return ""
		}
		return "data." + a1.Name + "." + a2.Name
	default:
		// Standard resource traversal: <type>.<name>[...]
		// Filter out single-identifier for-expression loop variables unless they contain "_".
		if !strings.Contains(root.Name, "_") {
			return ""
		}
		attr, ok := tr[1].(hcl.TraverseAttr)
		if !ok || attr.Name == "" {
			return ""
		}
		return root.Name + "." + attr.Name
	}
}

func extractLiteralStringAttr(attr *hclsyntax.Attribute) string {
	if attr == nil || attr.Expr == nil {
		return ""
	}
	return extractLiteralStringExpr(attr.Expr)
}

func extractLiteralStringExpr(expr hclsyntax.Expression) string {
	if expr == nil {
		return ""
	}
	switch e := expr.(type) {
	case *hclsyntax.LiteralValueExpr:
		if e.Val.Type() == cty.String && !e.Val.IsNull() && e.Val.IsKnown() {
			return strings.TrimSpace(e.Val.AsString())
		}
	case *hclsyntax.TemplateExpr:
		if e.IsStringLiteral() && len(e.Parts) == 1 {
			return extractLiteralStringExpr(e.Parts[0])
		}
	}
	return ""
}

func extractScalarStringOrIntExpr(expr hclsyntax.Expression) string {
	if expr == nil {
		return ""
	}
	if s := extractLiteralStringExpr(expr); s != "" {
		return s
	}
	if lit, ok := expr.(*hclsyntax.LiteralValueExpr); ok && !lit.Val.IsNull() && lit.Val.IsKnown() {
		if lit.Val.Type() == cty.Number {
			bf := lit.Val.AsBigFloat()
			if i64, acc := bf.Int64(); acc == 0 {
				return strconv.FormatInt(i64, 10)
			}
			return bf.String()
		}
	}
	return ""
}

func extractLiteralBoolAttr(attr *hclsyntax.Attribute) bool {
	if attr == nil || attr.Expr == nil {
		return false
	}
	b, _ := extractLiteralBoolExpr(attr.Expr)
	return b
}

func extractLiteralBoolExpr(expr hclsyntax.Expression) (bool, bool) {
	lit, ok := expr.(*hclsyntax.LiteralValueExpr)
	if !ok || lit == nil || lit.Val.IsNull() || !lit.Val.IsKnown() {
		return false, false
	}
	if lit.Val.Type() == cty.Bool {
		return lit.Val.True(), true
	}
	return false, false
}

func extractStringListExpr(expr hclsyntax.Expression) []string {
	tuple, ok := expr.(*hclsyntax.TupleConsExpr)
	if !ok || tuple == nil {
		return nil
	}
	var out []string
	for _, elem := range tuple.Exprs {
		if s := extractLiteralStringExpr(elem); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func extractStringOrIntListExpr(expr hclsyntax.Expression) []string {
	tuple, ok := expr.(*hclsyntax.TupleConsExpr)
	if !ok || tuple == nil {
		return nil
	}
	var out []string
	for _, elem := range tuple.Exprs {
		if s := extractScalarStringOrIntExpr(elem); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func extractObjectKeyStringValue(expr hclsyntax.Expression, wantedKey string) string {
	obj, ok := expr.(*hclsyntax.ObjectConsExpr)
	if !ok || obj == nil {
		return ""
	}
	for _, item := range obj.Items {
		if strings.EqualFold(extractObjectKeyName(item.KeyExpr), wantedKey) {
			return extractLiteralStringExpr(item.ValueExpr)
		}
	}
	return ""
}

func extractObjectKeyName(expr hclsyntax.Expression) string {
	if expr == nil {
		return ""
	}
	if s := extractLiteralStringExpr(expr); s != "" {
		return s
	}
	if kw, ok := expr.(*hclsyntax.ObjectConsKeyExpr); ok {
		if s := extractLiteralStringExpr(kw.Wrapped); s != "" {
			return s
		}
		if tr, ok := kw.Wrapped.(*hclsyntax.ScopeTraversalExpr); ok && len(tr.Traversal) == 1 {
			if root, ok := tr.Traversal[0].(hcl.TraverseRoot); ok {
				return root.Name
			}
		}
	}
	return ""
}

func sortedAttrNames(attrs hclsyntax.Attributes) []string {
	names := make([]string, 0, len(attrs))
	for k := range attrs {
		names = append(names, k)
	}
	slices.Sort(names)
	return names
}

func formatPortRange(fromPort, toPort string) string {
	from := strings.TrimSpace(fromPort)
	to := strings.TrimSpace(toPort)
	if from == "" {
		return to
	}
	if to == "" || to == from {
		return from
	}
	return from + "-" + to
}
