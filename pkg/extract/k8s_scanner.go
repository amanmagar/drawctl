package extract

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/amanmagar/drawctl/pkg/facts"
	"gopkg.in/yaml.v3"
)

func init() {
	RegisterScanner(&K8sScanner{})
}

// K8sScanner extracts Kubernetes workloads, services, ingresses, configmap refs,
// ExternalSecrets/SecretStores, and metadata-only Secret references.
type K8sScanner struct{}

// Name returns the scanner identifier.
func (s *K8sScanner) Name() string {
	return "k8s"
}

type k8sSecretKey struct {
	kind      string
	namespace string
	name      string
}

type k8sSecretAcc struct {
	name       string
	kind       string
	sourcePath string
	declared   bool
	provider   string
	keys       map[string]bool
	consumers  map[string]bool
}

type k8sWorkloadLabels struct {
	name      string
	namespace string
	labels    map[string]string
}

type k8sServiceSelector struct {
	name      string
	namespace string
	ports     []string
	selector  map[string]string
	relPath   string
	demoted   bool
}

// Scan parses Kubernetes YAML manifests (including multi-document --- streams) into sc.Facts.
func (s *K8sScanner) Scan(ctx context.Context, sc *ScanContext) error {
	if sc == nil || sc.Facts == nil {
		return nil
	}

	secretAcc := make(map[k8sSecretKey]*k8sSecretAcc)
	ensureSecret := func(kind, ns, name, relPath string, declared bool) *k8sSecretAcc {
		normNS := ns
		if normNS == "" {
			normNS = "default"
		}
		key := k8sSecretKey{kind: kind, namespace: normNS, name: name}
		acc, ok := secretAcc[key]
		if !ok {
			acc = &k8sSecretAcc{
				name:       name,
				kind:       kind,
				sourcePath: relPath,
				declared:   declared,
				keys:       make(map[string]bool),
				consumers:  make(map[string]bool),
			}
			secretAcc[key] = acc
			return acc
		}
		if declared && !acc.declared {
			acc.declared = true
			acc.sourcePath = relPath
		} else if declared == acc.declared && relPath < acc.sourcePath {
			acc.sourcePath = relPath
		}
		return acc
	}

	var workloadLabels []k8sWorkloadLabels
	var serviceSelectors []k8sServiceSelector
	bindingSeen := make(map[string]bool)

	addBinding := func(b facts.BindingFact) {
		if bindingSeen[b.ID] {
			return
		}
		bindingSeen[b.ID] = true
		sc.Facts.Bindings = append(sc.Facts.Bindings, b)
	}

	for _, f := range sc.Files {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if f.IsDir || facts.IsBlockedSecretFile(f.RelPath) {
			continue
		}
		if f.Ext != ".yml" && f.Ext != ".yaml" {
			continue
		}
		if isComposeFilename(f.Name) {
			continue
		}

		data, err := sc.ReadFile(f.RelPath)
		if err != nil {
			return err
		}

		demoted := sc.DemotePath != nil && sc.DemotePath(f.RelPath)
		dec := yaml.NewDecoder(bytes.NewReader(data))
		for {
			var doc yaml.Node
			err := dec.Decode(&doc)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				// Gracefully skip unparseable Helm template files containing {{ ... }} or non-K8s malformed YAML.
				if containsHelmTemplate(data) {
					break
				}
				break
			}
			if doc.Kind == 0 || len(doc.Content) == 0 {
				continue
			}

			root := resolveAliasNode(doc.Content[0])
			if root == nil || root.Kind != yaml.MappingNode {
				continue
			}

			s.processK8sObject(
				root,
				sc.Facts,
				f.RelPath,
				demoted,
				ensureSecret,
				addBinding,
				&workloadLabels,
				&serviceSelectors,
			)
		}
	}

	// Correlate Services with matching Deployment/StatefulSet/DaemonSet pod labels.
	for _, svc := range serviceSelectors {
		for _, wl := range workloadLabels {
			if !sameK8sNamespace(svc.namespace, wl.namespace) {
				continue
			}
			if !labelsMatchSelector(wl.labels, svc.selector) {
				continue
			}
			addBinding(facts.BindingFact{
				ID:        fmt.Sprintf("k8s:service:%s->%s", svc.name, wl.name),
				Kind:      "listener",
				Source:    svc.name,
				Target:    wl.name,
				Label:     "selects",
				Ports:     slices.Clone(svc.ports),
				Direction: "inbound",
				Path:      svc.relPath,
			})
			sc.Facts.Dependencies = append(sc.Facts.Dependencies, facts.DependencyEdge{
				From:    svc.name,
				To:      wl.name,
				Kind:    "service_selector",
				Path:    svc.relPath,
				Demoted: svc.demoted,
			})
		}
	}

	// Materialize accumulated SecretRefs deterministically.
	secretKeys := make([]k8sSecretKey, 0, len(secretAcc))
	for k := range secretAcc {
		secretKeys = append(secretKeys, k)
	}
	slices.SortFunc(secretKeys, func(a, b k8sSecretKey) int {
		if c := strings.Compare(a.name, b.name); c != 0 {
			return c
		}
		if c := strings.Compare(a.kind, b.kind); c != 0 {
			return c
		}
		return strings.Compare(a.namespace, b.namespace)
	})

	for _, sk := range secretKeys {
		acc := secretAcc[sk]
		keys := make([]string, 0, len(acc.keys))
		for k := range acc.keys {
			keys = append(keys, k)
		}
		slices.Sort(keys)

		consumers := make([]string, 0, len(acc.consumers))
		for c := range acc.consumers {
			consumers = append(consumers, c)
		}
		slices.Sort(consumers)

		sc.Facts.Secrets = append(sc.Facts.Secrets, facts.SecretRef{
			Name:       acc.name,
			Kind:       acc.kind,
			Sensitive:  true,
			Keys:       keys,
			SourcePath: acc.sourcePath,
			Consumers:  consumers,
			Provider:   acc.provider,
		})
	}

	return nil
}

func (s *K8sScanner) processK8sObject(
	root *yaml.Node,
	rf *facts.RepoFacts,
	relPath string,
	demoted bool,
	ensureSecret func(kind, ns, name, relPath string, declared bool) *k8sSecretAcc,
	addBinding func(facts.BindingFact),
	workloadLabels *[]k8sWorkloadLabels,
	serviceSelectors *[]k8sServiceSelector,
) {
	kind := mappingScalar(root, "kind")
	apiVersion := mappingScalar(root, "apiVersion")
	if kind == "" {
		return
	}
	if kind == "List" {
		itemsNode := mappingNodeValue(root, "items")
		if itemsNode != nil && itemsNode.Kind == yaml.SequenceNode {
			for _, item := range itemsNode.Content {
				itemObj := resolveAliasNode(item)
				if itemObj != nil && itemObj.Kind == yaml.MappingNode {
					s.processK8sObject(
						itemObj,
						rf,
						relPath,
						demoted,
						ensureSecret,
						addBinding,
						workloadLabels,
						serviceSelectors,
					)
				}
			}
		}
		return
	}
	if apiVersion == "" {
		return
	}

	metaNode := mappingNodeValue(root, "metadata")
	name := mappingScalar(metaNode, "name")
	ns := mappingScalar(metaNode, "namespace")
	if name == "" {
		return
	}

	specNode := mappingNodeValue(root, "spec")

	switch kind {
	case "Secret":
		// Strictly capture metadata.name, type, and key names ONLY.
		// Never read or copy data / stringData value nodes.
		secretType := mappingScalar(root, "type")
		acc := ensureSecret("k8s_secret", ns, name, relPath, true)
		if secretType != "" {
			acc.provider = secretType
		}
		collectMappingKeysOnly(mappingNodeValue(root, "data"), acc.keys)
		collectMappingKeysOnly(mappingNodeValue(root, "stringData"), acc.keys)

	case "ExternalSecret":
		acc := ensureSecret("external_secret", ns, name, relPath, true)
		storeRef := mappingNodeValue(specNode, "secretStoreRef")
		storeName := mappingScalar(storeRef, "name")
		storeKind := mappingScalar(storeRef, "kind")
		if storeName != "" {
			acc.provider = storeName
			label := "secretStoreRef"
			if storeKind != "" {
				label = storeKind
			}
			addBinding(facts.BindingFact{
				ID:     fmt.Sprintf("k8s:extsecret:%s->%s", name, storeName),
				Kind:   "secret_ref",
				Source: name,
				Target: storeName,
				Label:  label,
				Path:   relPath,
			})
			rf.Dependencies = append(rf.Dependencies, facts.DependencyEdge{
				From:    name,
				To:      storeName,
				Kind:    "secret_store",
				Path:    relPath,
				Demoted: demoted,
			})
		}

		if targetName := mappingScalar(mappingNodeValue(specNode, "target"), "name"); targetName != "" {
			targetAcc := ensureSecret("k8s_secret", ns, targetName, relPath, false)
			targetAcc.consumers[name] = true
			addBinding(facts.BindingFact{
				ID:     fmt.Sprintf("k8s:extsecret-target:%s->%s", name, targetName),
				Kind:   "secret_ref",
				Source: name,
				Target: targetName,
				Label:  "target",
				Path:   relPath,
			})
		}

		if dataSeq := mappingNodeValue(specNode, "data"); dataSeq != nil && dataSeq.Kind == yaml.SequenceNode {
			for _, item := range dataSeq.Content {
				itemMap := resolveAliasNode(item)
				if sk := mappingScalar(itemMap, "secretKey"); sk != "" {
					acc.keys[sk] = true
				}
			}
		}

	case "SecretStore", "ClusterSecretStore":
		acc := ensureSecret("secret_store", ns, name, relPath, true)
		providerNode := mappingNodeValue(specNode, "provider")
		if providerNode != nil && providerNode.Kind == yaml.MappingNode && len(providerNode.Content) >= 2 {
			if pKey := resolveAliasNode(providerNode.Content[0]); pKey != nil && pKey.Value != "" {
				acc.provider = pKey.Value
			}
		}

	case "ConfigMap":
		rf.Workloads = append(rf.Workloads, facts.WorkloadFact{
			Name:       name,
			Kind:       "k8s_configmap",
			Namespace:  ns,
			Ports:      []string{},
			Networks:   []string{},
			Volumes:    []string{},
			DependsOn:  []string{},
			SecretRefs: []string{},
			Path:       relPath,
		})

	case "Deployment", "StatefulSet", "DaemonSet", "Job", "CronJob":
		wlKind := "k8s_" + strings.ToLower(kind)
		podTemplate := mappingNodeValue(specNode, "template")
		if kind == "CronJob" {
			jobTpl := mappingNodeValue(specNode, "jobTemplate")
			podTemplate = mappingNodeValue(mappingNodeValue(jobTpl, "spec"), "template")
		}
		if podTemplate != nil {
			podMeta := mappingNodeValue(podTemplate, "metadata")
			podLabels := mappingStringMap(mappingNodeValue(podMeta, "labels"))
			if len(podLabels) > 0 {
				*workloadLabels = append(*workloadLabels, k8sWorkloadLabels{
					name:      name,
					namespace: ns,
					labels:    podLabels,
				})
			}
		}

		podSpec := mappingNodeValue(podTemplate, "spec")
		podInfo := extractK8sPodSpec(podSpec)

		for _, portSpec := range podInfo.ports {
			proto, portNum := splitDockerPort(portSpec)
			rf.Listeners = append(rf.Listeners, facts.EndpointFact{
				Protocol:  proto,
				Port:      portNum,
				Path:      relPath,
				Component: name,
				Demoted:   demoted,
			})
		}

		secretRefNames := make([]string, 0, len(podInfo.secretRefs))
		for _, sref := range podInfo.secretRefs {
			secretRefNames = append(secretRefNames, sref.secretName)
			acc := ensureSecret("k8s_secret", ns, sref.secretName, relPath, false)
			acc.consumers[name] = true
			if sref.key != "" {
				acc.keys[sref.key] = true
			}
			label := sref.mechanism
			if sref.key != "" {
				label = sref.key
			}
			addBinding(facts.BindingFact{
				ID:     fmt.Sprintf("k8s:secret:%s->%s:%s", name, sref.secretName, label),
				Kind:   "secret_ref",
				Source: name,
				Target: sref.secretName,
				Label:  label,
				Path:   relPath,
			})
		}

		for _, cmRef := range podInfo.configMapRefs {
			label := cmRef.mechanism
			if cmRef.key != "" {
				label = cmRef.key
			}
			addBinding(facts.BindingFact{
				ID:     fmt.Sprintf("k8s:config:%s->%s:%s", name, cmRef.name, label),
				Kind:   "config_ref",
				Source: name,
				Target: cmRef.name,
				Label:  label,
				Path:   relPath,
			})
			rf.Dependencies = append(rf.Dependencies, facts.DependencyEdge{
				From:    name,
				To:      cmRef.name,
				Kind:    "configmap_ref",
				Path:    relPath,
				Demoted: demoted,
			})
		}

		rf.Workloads = append(rf.Workloads, facts.WorkloadFact{
			Name:       name,
			Kind:       wlKind,
			Namespace:  ns,
			Image:      strings.Join(podInfo.images, ", "),
			Ports:      podInfo.ports,
			Networks:   []string{},
			Volumes:    podInfo.volumes,
			DependsOn:  []string{},
			SecretRefs: secretRefNames,
			Path:       relPath,
		})

	case "Service":
		var svcPorts []string
		if portsNode := mappingNodeValue(specNode, "ports"); portsNode != nil && portsNode.Kind == yaml.SequenceNode {
			for _, pItem := range portsNode.Content {
				pm := resolveAliasNode(pItem)
				port := mappingScalar(pm, "port")
				proto := strings.ToLower(mappingScalar(pm, "protocol"))
				if port == "" {
					continue
				}
				specStr := port
				if proto != "" && proto != "tcp" {
					specStr += "/" + proto
				}
				svcPorts = append(svcPorts, specStr)
				if proto == "" {
					proto = "tcp"
				}
				rf.Listeners = append(rf.Listeners, facts.EndpointFact{
					Protocol:  proto,
					Port:      port,
					Path:      relPath,
					Component: name,
					Demoted:   demoted,
				})
			}
		}

		selector := mappingStringMap(mappingNodeValue(specNode, "selector"))
		if len(selector) > 0 {
			*serviceSelectors = append(*serviceSelectors, k8sServiceSelector{
				name:      name,
				namespace: ns,
				ports:     svcPorts,
				selector:  selector,
				relPath:   relPath,
				demoted:   demoted,
			})
		}

		rf.Workloads = append(rf.Workloads, facts.WorkloadFact{
			Name:       name,
			Kind:       "k8s_service",
			Namespace:  ns,
			Ports:      svcPorts,
			Networks:   []string{},
			Volumes:    []string{},
			DependsOn:  []string{},
			SecretRefs: []string{},
			Path:       relPath,
		})

	case "Ingress":
		var tlsSecrets []string
		var ingressPorts []string
		var dependsOn []string

		if tlsNode := mappingNodeValue(specNode, "tls"); tlsNode != nil && tlsNode.Kind == yaml.SequenceNode {
			for _, tItem := range tlsNode.Content {
				tm := resolveAliasNode(tItem)
				if secName := mappingScalar(tm, "secretName"); secName != "" {
					tlsSecrets = append(tlsSecrets, secName)
					acc := ensureSecret("k8s_secret", ns, secName, relPath, false)
					acc.consumers[name] = true
					addBinding(facts.BindingFact{
						ID:     fmt.Sprintf("k8s:ingress-tls:%s->%s", name, secName),
						Kind:   "secret_ref",
						Source: name,
						Target: secName,
						Label:  "tls",
						Path:   relPath,
					})
				}
			}
			if len(tlsSecrets) > 0 {
				ingressPorts = append(ingressPorts, "443")
			}
		}

		if rulesNode := mappingNodeValue(specNode, "rules"); rulesNode != nil && rulesNode.Kind == yaml.SequenceNode {
			for _, rItem := range rulesNode.Content {
				rm := resolveAliasNode(rItem)
				host := mappingScalar(rm, "host")
				httpNode := mappingNodeValue(rm, "http")
				pathsNode := mappingNodeValue(httpNode, "paths")
				if pathsNode == nil || pathsNode.Kind != yaml.SequenceNode {
					continue
				}
				for _, pItem := range pathsNode.Content {
					pm := resolveAliasNode(pItem)
					routePath := mappingScalar(pm, "path")
					backend := mappingNodeValue(pm, "backend")
					svcName, svcPort := extractIngressBackend(backend)
					if svcName == "" {
						continue
					}
					dependsOn = append(dependsOn, svcName)
					if svcPort != "" {
						ingressPorts = append(ingressPorts, svcPort)
					}
					routeLabel := strings.TrimSpace(host + routePath)
					if routeLabel == "" {
						routeLabel = "route"
					}
					var routePorts []string
					if svcPort != "" {
						routePorts = []string{svcPort}
					}
					addBinding(facts.BindingFact{
						ID:        fmt.Sprintf("k8s:ingress:%s->%s:%s", name, svcName, routeLabel),
						Kind:      "route",
						Source:    name,
						Target:    svcName,
						Label:     routeLabel,
						Protocol:  "http",
						Ports:     routePorts,
						Direction: "inbound",
						Path:      relPath,
					})
					rf.Dependencies = append(rf.Dependencies, facts.DependencyEdge{
						From:    name,
						To:      svcName,
						Kind:    "ingress_route",
						Path:    relPath,
						Demoted: demoted,
					})
				}
			}
		}

		if defBackend := mappingNodeValue(specNode, "defaultBackend"); defBackend != nil {
			if svcName, svcPort := extractIngressBackend(defBackend); svcName != "" {
				dependsOn = append(dependsOn, svcName)
				var routePorts []string
				if svcPort != "" {
					routePorts = []string{svcPort}
				}
				addBinding(facts.BindingFact{
					ID:        fmt.Sprintf("k8s:ingress:%s->%s:default", name, svcName),
					Kind:      "route",
					Source:    name,
					Target:    svcName,
					Label:     "default",
					Protocol:  "http",
					Ports:     routePorts,
					Direction: "inbound",
					Path:      relPath,
				})
				rf.Dependencies = append(rf.Dependencies, facts.DependencyEdge{
					From:    name,
					To:      svcName,
					Kind:    "ingress_route",
					Path:    relPath,
					Demoted: demoted,
				})
			}
		}

		rf.Workloads = append(rf.Workloads, facts.WorkloadFact{
			Name:       name,
			Kind:       "k8s_ingress",
			Namespace:  ns,
			Ports:      ingressPorts,
			Networks:   []string{},
			Volumes:    []string{},
			DependsOn:  dependsOn,
			SecretRefs: tlsSecrets,
			Path:       relPath,
		})
	}
}

type k8sPodSecretRef struct {
	secretName string
	key        string
	mechanism  string
}

type k8sPodConfigRef struct {
	name      string
	key       string
	mechanism string
}

type k8sPodSpecInfo struct {
	images        []string
	ports         []string
	volumes       []string
	secretRefs    []k8sPodSecretRef
	configMapRefs []k8sPodConfigRef
}

func extractK8sPodSpec(podSpec *yaml.Node) k8sPodSpecInfo {
	info := k8sPodSpecInfo{
		images:        []string{},
		ports:         []string{},
		volumes:       []string{},
		secretRefs:    []k8sPodSecretRef{},
		configMapRefs: []k8sPodConfigRef{},
	}
	if podSpec == nil || podSpec.Kind != yaml.MappingNode {
		return info
	}

	inspectContainers := func(field string) {
		cSeq := mappingNodeValue(podSpec, field)
		if cSeq == nil || cSeq.Kind != yaml.SequenceNode {
			return
		}
		for _, cItem := range cSeq.Content {
			cm := resolveAliasNode(cItem)
			if cm == nil || cm.Kind != yaml.MappingNode {
				continue
			}
			if img := mappingScalar(cm, "image"); img != "" {
				info.images = append(info.images, img)
			}

			if portsNode := mappingNodeValue(cm, "ports"); portsNode != nil && portsNode.Kind == yaml.SequenceNode {
				for _, pItem := range portsNode.Content {
					pm := resolveAliasNode(pItem)
					cPort := mappingScalar(pm, "containerPort")
					if cPort == "" {
						continue
					}
					proto := strings.ToLower(mappingScalar(pm, "protocol"))
					if proto != "" && proto != "tcp" {
						info.ports = append(info.ports, cPort+"/"+proto)
					} else {
						info.ports = append(info.ports, cPort)
					}
				}
			}

			if envNode := mappingNodeValue(cm, "env"); envNode != nil && envNode.Kind == yaml.SequenceNode {
				for _, eItem := range envNode.Content {
					em := resolveAliasNode(eItem)
					valueFrom := mappingNodeValue(em, "valueFrom")
					if valueFrom == nil {
						continue
					}
					if skr := mappingNodeValue(valueFrom, "secretKeyRef"); skr != nil {
						secName := mappingScalar(skr, "name")
						secKey := mappingScalar(skr, "key")
						if secName != "" {
							info.secretRefs = append(info.secretRefs, k8sPodSecretRef{
								secretName: secName,
								key:        secKey,
								mechanism:  "secretKeyRef",
							})
						}
					}
					if ckr := mappingNodeValue(valueFrom, "configMapKeyRef"); ckr != nil {
						cmName := mappingScalar(ckr, "name")
						cmKey := mappingScalar(ckr, "key")
						if cmName != "" {
							info.configMapRefs = append(info.configMapRefs, k8sPodConfigRef{
								name:      cmName,
								key:       cmKey,
								mechanism: "configMapKeyRef",
							})
						}
					}
				}
			}

			if envFromNode := mappingNodeValue(cm, "envFrom"); envFromNode != nil && envFromNode.Kind == yaml.SequenceNode {
				for _, efItem := range envFromNode.Content {
					efm := resolveAliasNode(efItem)
					if sr := mappingNodeValue(efm, "secretRef"); sr != nil {
						if secName := mappingScalar(sr, "name"); secName != "" {
							info.secretRefs = append(info.secretRefs, k8sPodSecretRef{
								secretName: secName,
								mechanism:  "envFrom.secretRef",
							})
						}
					}
					if cmr := mappingNodeValue(efm, "configMapRef"); cmr != nil {
						if cmName := mappingScalar(cmr, "name"); cmName != "" {
							info.configMapRefs = append(info.configMapRefs, k8sPodConfigRef{
								name:      cmName,
								mechanism: "envFrom.configMapRef",
							})
						}
					}
				}
			}
		}
	}

	inspectContainers("containers")
	inspectContainers("initContainers")

	if volsNode := mappingNodeValue(podSpec, "volumes"); volsNode != nil && volsNode.Kind == yaml.SequenceNode {
		for _, vItem := range volsNode.Content {
			vm := resolveAliasNode(vItem)
			if vm == nil || vm.Kind != yaml.MappingNode {
				continue
			}
			volName := mappingScalar(vm, "name")
			if secVol := mappingNodeValue(vm, "secret"); secVol != nil {
				if secName := mappingScalar(secVol, "secretName"); secName != "" {
					info.volumes = append(info.volumes, volName+":"+secName)
					info.secretRefs = append(info.secretRefs, k8sPodSecretRef{
						secretName: secName,
						mechanism:  "volume.secret",
					})
				}
			}
			if cmVol := mappingNodeValue(vm, "configMap"); cmVol != nil {
				if cmName := mappingScalar(cmVol, "name"); cmName != "" {
					info.volumes = append(info.volumes, volName+":"+cmName)
					info.configMapRefs = append(info.configMapRefs, k8sPodConfigRef{
						name:      cmName,
						mechanism: "volume.configMap",
					})
				}
			}
			if pvcVol := mappingNodeValue(vm, "persistentVolumeClaim"); pvcVol != nil {
				if claimName := mappingScalar(pvcVol, "claimName"); claimName != "" {
					info.volumes = append(info.volumes, volName+":"+claimName)
				}
			}
			if projVol := mappingNodeValue(vm, "projected"); projVol != nil {
				if sources := mappingNodeValue(projVol, "sources"); sources != nil && sources.Kind == yaml.SequenceNode {
					for _, sItem := range sources.Content {
						sm := resolveAliasNode(sItem)
						if secProj := mappingNodeValue(sm, "secret"); secProj != nil {
							if secName := mappingScalar(secProj, "name"); secName != "" {
								info.volumes = append(info.volumes, volName+":"+secName)
								info.secretRefs = append(info.secretRefs, k8sPodSecretRef{
									secretName: secName,
									mechanism:  "volume.projected.secret",
								})
							}
						}
						if cmProj := mappingNodeValue(sm, "configMap"); cmProj != nil {
							if cmName := mappingScalar(cmProj, "name"); cmName != "" {
								info.volumes = append(info.volumes, volName+":"+cmName)
								info.configMapRefs = append(info.configMapRefs, k8sPodConfigRef{
									name:      cmName,
									mechanism: "volume.projected.configMap",
								})
							}
						}
					}
				}
			}
		}
	}

	if ipsNode := mappingNodeValue(podSpec, "imagePullSecrets"); ipsNode != nil && ipsNode.Kind == yaml.SequenceNode {
		for _, ipItem := range ipsNode.Content {
			ipm := resolveAliasNode(ipItem)
			if secName := mappingScalar(ipm, "name"); secName != "" {
				info.secretRefs = append(info.secretRefs, k8sPodSecretRef{
					secretName: secName,
					mechanism:  "imagePullSecrets",
				})
			}
		}
	}

	return info
}

func extractIngressBackend(backend *yaml.Node) (svcName, svcPort string) {
	if backend == nil || backend.Kind != yaml.MappingNode {
		return "", ""
	}
	// networking.k8s.io/v1: backend.service.name + backend.service.port.number/name
	if svc := mappingNodeValue(backend, "service"); svc != nil {
		svcName = mappingScalar(svc, "name")
		if portNode := mappingNodeValue(svc, "port"); portNode != nil {
			svcPort = mappingScalar(portNode, "number")
			if svcPort == "" {
				svcPort = mappingScalar(portNode, "name")
			}
		}
		return svcName, svcPort
	}
	// networking.k8s.io/v1beta1 / extensions/v1beta1: backend.serviceName + backend.servicePort
	svcName = mappingScalar(backend, "serviceName")
	svcPort = mappingScalar(backend, "servicePort")
	return svcName, svcPort
}

func collectMappingKeysOnly(m *yaml.Node, out map[string]bool) {
	m = resolveAliasNode(m)
	if m == nil || m.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		keyNode := resolveAliasNode(m.Content[i])
		// Deliberately never touch m.Content[i+1] so secret values are never read or copied.
		if keyNode != nil && keyNode.Kind == yaml.ScalarNode {
			if k := strings.TrimSpace(keyNode.Value); k != "" {
				out[k] = true
			}
		}
	}
}

func mappingStringMap(m *yaml.Node) map[string]string {
	m = resolveAliasNode(m)
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	out := make(map[string]string, len(m.Content)/2)
	for i := 0; i+1 < len(m.Content); i += 2 {
		k := resolveAliasNode(m.Content[i])
		v := resolveAliasNode(m.Content[i+1])
		if k != nil && k.Kind == yaml.ScalarNode && v != nil && v.Kind == yaml.ScalarNode {
			ks := strings.TrimSpace(k.Value)
			vs := strings.TrimSpace(v.Value)
			if ks != "" {
				out[ks] = vs
			}
		}
	}
	return out
}

func sameK8sNamespace(a, b string) bool {
	na := strings.TrimSpace(a)
	nb := strings.TrimSpace(b)
	if na == "" {
		na = "default"
	}
	if nb == "" {
		nb = "default"
	}
	return na == nb
}

func labelsMatchSelector(labels, selector map[string]string) bool {
	if len(selector) == 0 || len(labels) == 0 {
		return false
	}
	for k, v := range selector {
		if labels[k] != v {
			return false
		}
	}
	return true
}
