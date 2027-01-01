package extract

import (
	"fmt"
	"slices"
	"strings"

	"github.com/amanmagar/drawctl/pkg/facts"
)

type tfSecretStoreAcc struct {
	name       string
	kind       string
	sourcePath string
	provider   string
	consumers  map[string]bool
}

func promoteTerraformBindings(
	sc *ScanContext,
	parsedResources []*tfParsedResource,
	parsedModules []tfParsedModule,
	sensitiveVars map[string]*tfSensitiveVarAcc,
	localRefs map[string][]string,
) {
	if sc == nil || sc.Facts == nil {
		return
	}

	resByAddr := make(map[string]*tfParsedResource, len(parsedResources))
	secretStores := make(map[string]*tfSecretStoreAcc)
	for _, res := range parsedResources {
		resByAddr[res.fact.Address] = res
		if res.cls.IsSecretStore {
			secretKind := res.cls.SecretKind
			if secretKind == "" {
				secretKind = "secret_store"
			}
			secretStores[res.fact.Address] = &tfSecretStoreAcc{
				name:       res.fact.Address,
				kind:       secretKind,
				sourcePath: res.fact.Path,
				provider:   res.fact.Provider,
				consumers:  make(map[string]bool),
			}
		}
	}

	// Pass 1: Infer public/private route table and subnet NetworkZone annotations.
	routeTableZones := inferRouteTableZones(parsedResources)
	for _, res := range parsedResources {
		if res.fact.Type == "aws_route_table" && res.fact.NetworkZone == "" {
			if z := routeTableZones[res.fact.Address]; z != "" {
				res.fact.NetworkZone = z
			}
		}
	}
	propagateSubnetZones(parsedResources, resByAddr, routeTableZones)
	propagateWorkloadZones(parsedResources, resByAddr)

	// Record all Terraform resources deterministically.
	for _, res := range parsedResources {
		sc.Facts.Terraform.Resources = append(sc.Facts.Terraform.Resources, res.fact)
	}

	bindingSeen := make(map[string]bool)
	depSeen := make(map[string]bool)

	addBinding := func(b facts.BindingFact) {
		if b.ID == "" || bindingSeen[b.ID] {
			return
		}
		bindingSeen[b.ID] = true
		if b.Ports == nil {
			b.Ports = []string{}
		}
		sc.Facts.Bindings = append(sc.Facts.Bindings, b)
	}

	addDep := func(from, to, kind, relPath string, demoted bool) {
		if from == "" || to == "" || from == to {
			return
		}
		key := from + "->" + to + ":" + kind + ":" + relPath
		if depSeen[key] {
			return
		}
		depSeen[key] = true
		sc.Facts.Dependencies = append(sc.Facts.Dependencies, facts.DependencyEdge{
			From:    from,
			To:      to,
			Kind:    kind,
			Path:    relPath,
			Demoted: demoted,
		})
	}

	// Pass 2: Wire dependencies, secret consumers, and zero-loss bindings.
	isFullMode := strings.EqualFold(strings.TrimSpace(sc.Config.TerraformDetail), "full")

	for _, res := range parsedResources {
		resolvedRefs := expandLocalRefs(res.fact.References, localRefs)

		for _, dep := range res.fact.DependsOn {
			addDep(res.fact.Address, dep, "tf_depends_on", res.fact.Path, res.demoted)
		}

		var referencedSecrets []string
		for _, ref := range resolvedRefs {
			if strings.HasPrefix(ref, "var.") {
				varName := strings.TrimPrefix(ref, "var.")
				if sv, ok := sensitiveVars[varName]; ok {
					sv.consumers[res.fact.Address] = true
					referencedSecrets = append(referencedSecrets, varName)
					addBinding(facts.BindingFact{
						ID:     fmt.Sprintf("tf:secret_var:%s->%s", res.fact.Address, varName),
						Kind:   "secret_ref",
						Source: res.fact.Address,
						Target: varName,
						Label:  "tf_sensitive_var",
						Path:   res.fact.Path,
					})
				}
				continue
			}

			addDep(res.fact.Address, ref, "tf_ref", res.fact.Path, res.demoted)

			if ss, ok := secretStores[ref]; ok {
				ss.consumers[res.fact.Address] = true
				referencedSecrets = append(referencedSecrets, ref)
				addBinding(facts.BindingFact{
					ID:     fmt.Sprintf("tf:secret:%s->%s", res.fact.Address, ref),
					Kind:   "secret_ref",
					Source: res.fact.Address,
					Target: ref,
					Label:  "secret_ref",
					Path:   res.fact.Path,
				})
			}

			if targetRes, ok := resByAddr[ref]; ok && res.cls.BindingKind == "" {
				if targetRes.cls.BindingKind == "iam" || targetRes.cls.BindingKind == "security_group" {
					addBinding(facts.BindingFact{
						ID:          fmt.Sprintf("tf:%s:%s->%s", targetRes.cls.BindingKind, res.fact.Address, ref),
						Kind:        targetRes.cls.BindingKind,
						Source:      res.fact.Address,
						Target:      ref,
						Label:       targetRes.fact.Type,
						NetworkZone: res.fact.NetworkZone,
						Path:        res.fact.Path,
					})
				}
			}
		}

		if res.cls.BindingKind != "" {
			promoteResourceBinding(res, resolvedRefs, resByAddr, sc, addBinding, addDep)

			if isFullMode {
				var networks []string
				if res.fact.NetworkZone != "" {
					networks = []string{res.fact.NetworkZone}
				} else {
					networks = []string{}
				}
				dependsOn := mergeNonVarTargets(res.fact.DependsOn, resolvedRefs)
				ports := slices.Clone(res.ports)
				if ports == nil {
					ports = []string{}
				}
				sc.Facts.Workloads = append(sc.Facts.Workloads, facts.WorkloadFact{
					Name:       res.fact.Address,
					Kind:       "tf_binding_resource",
					Ports:      ports,
					Networks:   networks,
					Volumes:    []string{},
					DependsOn:  dependsOn,
					SecretRefs: dedupSortedStrings(referencedSecrets),
					Path:       res.fact.Path,
				})
			}
		}
	}

	// Pass 3: Module references & sensitive variable consumption.
	for _, mod := range parsedModules {
		modAddr := "module." + mod.fact.Name
		resolved := expandLocalRefs(mod.refs, localRefs)
		for _, ref := range resolved {
			if strings.HasPrefix(ref, "var.") {
				varName := strings.TrimPrefix(ref, "var.")
				if sv, ok := sensitiveVars[varName]; ok {
					sv.consumers[modAddr] = true
					addBinding(facts.BindingFact{
						ID:     fmt.Sprintf("tf:secret_var:%s->%s", modAddr, varName),
						Kind:   "secret_ref",
						Source: modAddr,
						Target: varName,
						Label:  "tf_sensitive_var",
						Path:   mod.fact.Path,
					})
				}
				continue
			}
			addDep(modAddr, ref, "tf_module_ref", mod.fact.Path, mod.demoted)
		}
	}

	// Pass 4: Materialize SecretRefs deterministically.
	varNames := make([]string, 0, len(sensitiveVars))
	for k := range sensitiveVars {
		varNames = append(varNames, k)
	}
	slices.Sort(varNames)
	for _, name := range varNames {
		sv := sensitiveVars[name]
		sc.Facts.Secrets = append(sc.Facts.Secrets, facts.SecretRef{
			Name:       sv.name,
			Kind:       "tf_sensitive_var",
			Sensitive:  true,
			Keys:       []string{},
			SourcePath: sv.sourcePath,
			Consumers:  sortedMapKeys(sv.consumers),
			Provider:   "terraform",
		})
	}

	storeAddrs := make([]string, 0, len(secretStores))
	for k := range secretStores {
		storeAddrs = append(storeAddrs, k)
	}
	slices.Sort(storeAddrs)
	for _, addr := range storeAddrs {
		ss := secretStores[addr]
		sc.Facts.Secrets = append(sc.Facts.Secrets, facts.SecretRef{
			Name:       ss.name,
			Kind:       ss.kind,
			Sensitive:  true,
			Keys:       []string{},
			SourcePath: ss.sourcePath,
			Consumers:  sortedMapKeys(ss.consumers),
			Provider:   ss.provider,
		})
	}
}

func inferRouteTableZones(resources []*tfParsedResource) map[string]string {
	zones := make(map[string]string)
	for _, res := range resources {
		switch res.fact.Type {
		case "aws_route_table", "aws_route":
			rtAddr := res.fact.Address
			if res.fact.Type == "aws_route" {
				if rt := firstAttrRef(res, "route_table_id"); rt != "" {
					rtAddr = rt
				}
			}
			for _, ref := range res.fact.References {
				if strings.HasPrefix(ref, "aws_internet_gateway.") {
					zones[rtAddr] = "public"
				} else if strings.HasPrefix(ref, "aws_nat_gateway.") && zones[rtAddr] == "" {
					zones[rtAddr] = "private"
				}
			}
		}
	}
	return zones
}

func propagateSubnetZones(
	resources []*tfParsedResource,
	resByAddr map[string]*tfParsedResource,
	routeTableZones map[string]string,
) {
	for _, res := range resources {
		if res.fact.Type != "aws_route_table_association" && res.fact.Type != "azurerm_subnet_route_table_association" {
			continue
		}
		subnetAddr := firstAttrRef(res, "subnet_id")
		rtAddr := firstAttrRef(res, "route_table_id")
		if subnetAddr == "" || rtAddr == "" {
			continue
		}
		zone := routeTableZones[rtAddr]
		if zone == "" {
			continue
		}
		if res.fact.NetworkZone == "" {
			res.fact.NetworkZone = zone
		}
		if subRes, ok := resByAddr[subnetAddr]; ok && subRes.fact.NetworkZone == "" {
			subRes.fact.NetworkZone = zone
		}
	}
}

func propagateWorkloadZones(resources []*tfParsedResource, resByAddr map[string]*tfParsedResource) {
	for _, res := range resources {
		if res.fact.Role == "subnet" || res.fact.Role == "vpc" {
			continue
		}
		var subnetRefs []string
		for _, key := range []string{"subnet_id", "subnet_ids", "subnets", "subnetwork", "vpc_zone_identifier"} {
			subnetRefs = append(subnetRefs, res.attrRefs[key]...)
		}
		for _, ref := range res.fact.References {
			if strings.HasPrefix(ref, "aws_subnet.") ||
				strings.HasPrefix(ref, "google_compute_subnetwork.") ||
				strings.HasPrefix(ref, "azurerm_subnet.") {
				subnetRefs = append(subnetRefs, ref)
			}
		}
		for _, subAddr := range subnetRefs {
			if subRes, ok := resByAddr[subAddr]; ok && subRes.fact.NetworkZone != "" {
				if res.fact.NetworkZone == "" || (res.fact.Role == "load_balancer" && subRes.fact.NetworkZone == "public") {
					res.fact.NetworkZone = subRes.fact.NetworkZone
					break
				}
			}
		}
	}
}

func promoteResourceBinding(
	res *tfParsedResource,
	resolvedRefs []string,
	resByAddr map[string]*tfParsedResource,
	sc *ScanContext,
	addBinding func(facts.BindingFact),
	addDep func(from, to, kind, relPath string, demoted bool),
) {
	switch res.cls.BindingKind {
	case "iam":
		promoteIAMBinding(res, resolvedRefs, addBinding, addDep)
	case "security_group":
		promoteSGBinding(res, resolvedRefs, resByAddr, addBinding, addDep)
	case "route":
		promoteRouteBinding(res, resolvedRefs, resByAddr, addBinding, addDep)
	case "listener":
		promoteListenerBinding(res, resolvedRefs, sc, addBinding, addDep)
	default:
		target := firstNonSelfRef(res.fact.Address, resolvedRefs)
		if target == "" {
			target = res.fact.Address
		}
		addBinding(facts.BindingFact{
			ID:          fmt.Sprintf("tf:%s:%s->%s", res.cls.BindingKind, res.fact.Address, target),
			Kind:        res.cls.BindingKind,
			Source:      res.fact.Address,
			Target:      target,
			Label:       res.fact.Type,
			NetworkZone: res.fact.NetworkZone,
			Path:        res.fact.Path,
		})
	}
}

func promoteIAMBinding(
	res *tfParsedResource,
	resolvedRefs []string,
	addBinding func(facts.BindingFact),
	addDep func(from, to, kind, relPath string, demoted bool),
) {
	src := firstAttrRef(res, "role", "role_arn", "user", "group", "service_account_id", "principal_id", "member", "service_account_name")
	dst := firstAttrRef(res, "policy_arn", "policy", "assume_role_policy", "scope", "project", "bucket", "secret_id", "key_vault_id", "application_id", "role_ref", "zone_id")

	if src == "" {
		src = res.fact.Address
	}
	if dst == "" {
		dst = firstRefExcluding(src, res.fact.Address, resolvedRefs)
	}
	if dst == src {
		src = res.fact.Address
	}
	if dst == "" {
		dst = res.fact.Address
	}

	label := res.attrStrings["role_definition_name"]
	if label == "" {
		label = res.attrStrings["role"]
	}
	if label == "" {
		label = res.fact.Type
	}

	addBinding(facts.BindingFact{
		ID:          fmt.Sprintf("tf:iam:%s:%s->%s", res.fact.Address, src, dst),
		Kind:        "iam",
		Source:      src,
		Target:      dst,
		Label:       label,
		NetworkZone: res.fact.NetworkZone,
		Path:        res.fact.Path,
	})
	if src != dst {
		addDep(src, dst, "tf_iam", res.fact.Path, res.demoted)
	}
}

func promoteSGBinding(
	res *tfParsedResource,
	resolvedRefs []string,
	resByAddr map[string]*tfParsedResource,
	addBinding func(facts.BindingFact),
	addDep func(from, to, kind, relPath string, demoted bool),
) {
	emitted := false

	// Inline ingress/egress/security_rule blocks (aws_security_group, azurerm_network_security_group, etc.)
	for i, rule := range res.sgRules {
		emitted = true
		cidrs := rule.cidrs
		if len(cidrs) == 0 {
			cidrs = res.cidrBlocks
		}
		peer := firstNonSelfRef(res.fact.Address, rule.refs)
		if peer == "" && len(cidrs) > 0 {
			peer = strings.Join(cidrs, ",")
		}
		if peer == "" {
			peer = res.fact.Address
		}
		target := res.fact.Address
		if res.fact.Type == "google_compute_firewall" {
			if net := firstAttrRef(res, "network"); net != "" {
				target = net
			}
		}
		src, dst := target, peer
		if rule.direction == "ingress" || rule.direction == "inbound" {
			src, dst = peer, target
		}
		zone := res.fact.NetworkZone
		if slices.Contains(cidrs, "0.0.0.0/0") || slices.Contains(cidrs, "::/0") {
			zone = "public"
		}
		label := formatSGLabel(rule.direction, rule.protocol, rule.ports)
		addBinding(facts.BindingFact{
			ID:          fmt.Sprintf("tf:sg:%s:rule%d", res.fact.Address, i+1),
			Kind:        "security_group",
			Source:      src,
			Target:      dst,
			Label:       label,
			Protocol:    rule.protocol,
			Ports:       slices.Clone(rule.ports),
			NetworkZone: zone,
			Direction:   rule.direction,
			Path:        res.fact.Path,
		})
	}

	// Explicit rule or association resources.
	sgTarget := firstAttrRef(res, "security_group_id", "network_security_group_id", "network", "vpc_id", "zone_id")
	if sgTarget == "" {
		sgTarget = firstNonSelfRef(res.fact.Address, resolvedRefs)
	}

	// Handle subnet/SG association directly.
	if res.fact.Type == "azurerm_subnet_network_security_group_association" {
		sub := firstAttrRef(res, "subnet_id")
		nsg := firstAttrRef(res, "network_security_group_id")
		if sub != "" && nsg != "" {
			emitted = true
			zone := res.fact.NetworkZone
			if subRes, ok := resByAddr[sub]; ok && subRes.fact.NetworkZone != "" {
				zone = subRes.fact.NetworkZone
			}
			addBinding(facts.BindingFact{
				ID:          fmt.Sprintf("tf:sg:%s:%s->%s", res.fact.Address, nsg, sub),
				Kind:        "security_group",
				Source:      nsg,
				Target:      sub,
				Label:       res.fact.Type,
				NetworkZone: zone,
				Path:        res.fact.Path,
			})
			addDep(sub, nsg, "tf_security_group", res.fact.Path, res.demoted)
		}
	}

	if !emitted || (res.fact.Type != "aws_security_group" &&
		res.fact.Type != "azurerm_network_security_group" &&
		res.fact.Type != "google_compute_firewall") {
		if res.fact.Type == "azurerm_subnet_network_security_group_association" && emitted {
			return
		}
		dir := strings.ToLower(res.attrStrings["direction"])
		if dir == "" {
			dir = strings.ToLower(res.attrStrings["type"])
		}
		if dir == "" {
			switch {
			case strings.Contains(res.fact.Type, "ingress"):
				dir = "ingress"
			case strings.Contains(res.fact.Type, "egress"):
				dir = "egress"
			}
		}
		proto := strings.ToLower(res.attrStrings["protocol"])
		if proto == "-1" {
			proto = "all"
		}

		peer := firstAttrRef(res, "source_security_group_id", "referenced_security_group_id", "subnet_id")
		if peer == "" && len(res.cidrBlocks) > 0 {
			peer = strings.Join(res.cidrBlocks, ",")
		}
		if peer == "" {
			peer = res.fact.Address
		}
		target := sgTarget
		if target == "" {
			target = res.fact.Address
		}

		src, dst := target, peer
		if dir == "ingress" || dir == "inbound" {
			src, dst = peer, target
		}

		zone := res.fact.NetworkZone
		if slices.Contains(res.cidrBlocks, "0.0.0.0/0") || slices.Contains(res.cidrBlocks, "::/0") {
			zone = "public"
		}

		addBinding(facts.BindingFact{
			ID:          fmt.Sprintf("tf:sg:%s:%s->%s", res.fact.Address, src, dst),
			Kind:        "security_group",
			Source:      src,
			Target:      dst,
			Label:       formatSGLabel(dir, proto, res.ports),
			Protocol:    proto,
			Ports:       slices.Clone(res.ports),
			NetworkZone: zone,
			Direction:   dir,
			Path:        res.fact.Path,
		})
		if src != dst && !strings.Contains(src, "/") && !strings.Contains(dst, "/") {
			addDep(src, dst, "tf_security_group", res.fact.Path, res.demoted)
		}
	}
}

func promoteRouteBinding(
	res *tfParsedResource,
	resolvedRefs []string,
	resByAddr map[string]*tfParsedResource,
	addBinding func(facts.BindingFact),
	addDep func(from, to, kind, relPath string, demoted bool),
) {
	src := firstAttrRef(res, "subnet_id", "route_table_id", "zone_id", "router", "network", "event_source_arn")
	dst := firstAttrRef(res, "route_table_id", "gateway_id", "nat_gateway_id", "transit_gateway_id",
		"vpc_peering_connection_id", "network_interface_id", "function_name", "topic_arn", "arn", "peer_vpc_id")
	if dst == src {
		dst = firstRefExcluding(src, res.fact.Address, resolvedRefs)
	}

	if src == "" {
		src = res.fact.Address
	}
	if dst == "" {
		dst = firstRefExcluding(src, res.fact.Address, resolvedRefs)
	}
	if dst == src {
		src = res.fact.Address
	}
	if dst == "" {
		dst = res.fact.Address
	}

	zone := res.fact.NetworkZone
	if zone == "" {
		if sr, ok := resByAddr[src]; ok && sr.fact.NetworkZone != "" {
			zone = sr.fact.NetworkZone
		} else if dr, ok := resByAddr[dst]; ok && dr.fact.NetworkZone != "" {
			zone = dr.fact.NetworkZone
		}
	}

	label := res.attrStrings["hostname"]
	if label == "" {
		label = res.fact.Type
	}

	addBinding(facts.BindingFact{
		ID:          fmt.Sprintf("tf:route:%s:%s->%s", res.fact.Address, src, dst),
		Kind:        "route",
		Source:      src,
		Target:      dst,
		Label:       label,
		NetworkZone: zone,
		Path:        res.fact.Path,
	})
	if src != dst {
		addDep(src, dst, "tf_route", res.fact.Path, res.demoted)
	}
}

func promoteListenerBinding(
	res *tfParsedResource,
	resolvedRefs []string,
	sc *ScanContext,
	addBinding func(facts.BindingFact),
	addDep func(from, to, kind, relPath string, demoted bool),
) {
	src := firstAttrRef(res, "load_balancer_arn", "listener_arn", "loadbalancer_id", "target", "url_map")
	dst := firstAttrRef(res, "target_group_arn", "target_id", "backend_service", "default_service", "backend_address_pool_ids")

	if src == "" {
		src = res.fact.Address
	}
	if dst == "" {
		dst = firstRefExcluding(src, res.fact.Address, resolvedRefs)
	}
	if dst == src {
		src = res.fact.Address
	}
	if dst == "" {
		dst = res.fact.Address
	}

	proto := strings.ToLower(res.attrStrings["protocol"])
	label := res.fact.Type
	if proto != "" || len(res.ports) > 0 {
		label = formatSGLabel("inbound", proto, res.ports)
	}

	addBinding(facts.BindingFact{
		ID:          fmt.Sprintf("tf:listener:%s:%s->%s", res.fact.Address, src, dst),
		Kind:        "listener",
		Source:      src,
		Target:      dst,
		Label:       label,
		Protocol:    proto,
		Ports:       slices.Clone(res.ports),
		NetworkZone: res.fact.NetworkZone,
		Direction:   "inbound",
		Path:        res.fact.Path,
	})
	if src != dst {
		addDep(src, dst, "tf_listener", res.fact.Path, res.demoted)
	}

	if len(res.ports) > 0 {
		epProto := proto
		if epProto == "" {
			epProto = "tcp"
		}
		for _, p := range res.ports {
			sc.Facts.Listeners = append(sc.Facts.Listeners, facts.EndpointFact{
				Protocol:  epProto,
				Port:      p,
				Path:      res.fact.Path,
				Component: src,
				Demoted:   res.demoted,
			})
		}
	}
}

func formatSGLabel(direction, proto string, ports []string) string {
	var parts []string
	if direction != "" {
		parts = append(parts, direction)
	}
	if proto != "" {
		parts = append(parts, proto)
	}
	if len(ports) > 0 {
		parts = append(parts, strings.Join(ports, ","))
	}
	if len(parts) == 0 {
		return "rule"
	}
	return strings.Join(parts, " ")
}

func expandLocalRefs(refs []string, localRefs map[string][]string) []string {
	if len(refs) == 0 {
		return nil
	}
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		if strings.HasPrefix(r, "local.") {
			if expanded, ok := localRefs[r]; ok && len(expanded) > 0 {
				out = append(out, expanded...)
				continue
			}
		}
		out = append(out, r)
	}
	return dedupSortedStrings(out)
}

func firstAttrRef(res *tfParsedResource, attrNames ...string) string {
	for _, name := range attrNames {
		if refs := res.attrRefs[name]; len(refs) > 0 {
			for _, r := range refs {
				if !strings.HasPrefix(r, "var.") && !strings.HasPrefix(r, "local.") {
					return r
				}
			}
		}
	}
	return ""
}

func firstNonSelfRef(self string, refs []string) string {
	for _, r := range refs {
		if r == "" || r == self || strings.HasPrefix(r, "var.") || strings.HasPrefix(r, "local.") {
			continue
		}
		return r
	}
	return ""
}

func firstRefExcluding(exclude, self string, refs []string) string {
	for _, r := range refs {
		if r == "" || r == exclude || r == self || strings.HasPrefix(r, "var.") || strings.HasPrefix(r, "local.") {
			continue
		}
		return r
	}
	return ""
}

func mergeNonVarTargets(dependsOn, refs []string) []string {
	out := make([]string, 0, len(dependsOn)+len(refs))
	for _, d := range dependsOn {
		if d != "" && !strings.HasPrefix(d, "var.") && !strings.HasPrefix(d, "local.") {
			out = append(out, d)
		}
	}
	for _, r := range refs {
		if r != "" && !strings.HasPrefix(r, "var.") && !strings.HasPrefix(r, "local.") {
			out = append(out, r)
		}
	}
	return dedupSortedStrings(out)
}

func sortedMapKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
