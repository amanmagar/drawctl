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
	RegisterScanner(&ComposeScanner{})
}

// ComposeScanner extracts services, networks, volumes, ports, depends_on edges,
// and metadata-only secrets from Docker Compose YAML manifests.
type ComposeScanner struct{}

// Name returns the scanner identifier.
func (s *ComposeScanner) Name() string {
	return "compose"
}

type composeDocument struct {
	Services map[string]composeServiceYAML   `yaml:"services"`
	Networks map[string]yaml.Node            `yaml:"networks"`
	Volumes  map[string]yaml.Node            `yaml:"volumes"`
	Secrets  map[string]composeTopSecretYAML `yaml:"secrets"`
}

type composeServiceYAML struct {
	Image     string      `yaml:"image"`
	Ports     []yaml.Node `yaml:"ports"`
	Networks  yaml.Node   `yaml:"networks"`
	Volumes   []yaml.Node `yaml:"volumes"`
	DependsOn yaml.Node   `yaml:"depends_on"`
	Secrets   []yaml.Node `yaml:"secrets"`
	// Intentionally omit environment / env_file values so no secret literal is ever captured.
}

type composeTopSecretYAML struct {
	Name string `yaml:"name"`
	// Intentionally ignore "file" path contents; secret files are never opened.
}

type composeSecretAcc struct {
	name       string
	sourcePath string
	declared   bool
	consumers  map[string]bool
}

// Scan parses docker-compose*.yml/.yaml and compose*.yml/.yaml files into sc.Facts.
func (s *ComposeScanner) Scan(ctx context.Context, sc *ScanContext) error {
	if sc == nil || sc.Facts == nil {
		return nil
	}

	secretAcc := make(map[string]*composeSecretAcc)
	ensureSecret := func(name, relPath string, declared bool) *composeSecretAcc {
		acc, ok := secretAcc[name]
		if !ok {
			acc = &composeSecretAcc{
				name:       name,
				sourcePath: relPath,
				declared:   declared,
				consumers:  make(map[string]bool),
			}
			secretAcc[name] = acc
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

	for _, f := range sc.Files {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if f.IsDir || facts.IsBlockedSecretFile(f.RelPath) {
			continue
		}
		if !isComposeFilename(f.Name) {
			continue
		}

		data, err := sc.ReadFile(f.RelPath)
		if err != nil {
			return err
		}

		demoted := sc.DemotePath != nil && sc.DemotePath(f.RelPath)
		dec := yaml.NewDecoder(bytes.NewReader(data))
		for {
			var doc composeDocument
			err := dec.Decode(&doc)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				if containsHelmTemplate(data) {
					break
				}
				return fmt.Errorf("parse compose file %q: %w", f.RelPath, err)
			}

			s.processComposeDoc(sc.Facts, f.RelPath, &doc, demoted, ensureSecret)
		}
	}

	secretNames := make([]string, 0, len(secretAcc))
	for name := range secretAcc {
		secretNames = append(secretNames, name)
	}
	slices.Sort(secretNames)

	for _, name := range secretNames {
		acc := secretAcc[name]
		consumers := make([]string, 0, len(acc.consumers))
		for c := range acc.consumers {
			consumers = append(consumers, c)
		}
		slices.Sort(consumers)

		sc.Facts.Secrets = append(sc.Facts.Secrets, facts.SecretRef{
			Name:       acc.name,
			Kind:       "compose_secret",
			Sensitive:  true,
			Keys:       []string{},
			SourcePath: acc.sourcePath,
			Consumers:  consumers,
		})
	}

	return nil
}

func isComposeFilename(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if !strings.HasSuffix(lower, ".yml") && !strings.HasSuffix(lower, ".yaml") {
		return false
	}
	return strings.HasPrefix(lower, "docker-compose") || strings.HasPrefix(lower, "compose")
}

func (s *ComposeScanner) processComposeDoc(
	rf *facts.RepoFacts,
	relPath string,
	doc *composeDocument,
	demoted bool,
	ensureSecret func(name, relPath string, declared bool) *composeSecretAcc,
) {
	// Map top-level secret keys to canonical secret names (respecting optional name: override).
	topSecretKeyToName := make(map[string]string, len(doc.Secrets))
	topKeys := make([]string, 0, len(doc.Secrets))
	for k := range doc.Secrets {
		topKeys = append(topKeys, k)
	}
	slices.Sort(topKeys)
	for _, key := range topKeys {
		meta := doc.Secrets[key]
		canonical := strings.TrimSpace(meta.Name)
		if canonical == "" {
			canonical = key
		}
		topSecretKeyToName[key] = canonical
		ensureSecret(canonical, relPath, true)
	}

	svcNames := make([]string, 0, len(doc.Services))
	for svcName := range doc.Services {
		svcNames = append(svcNames, svcName)
	}
	slices.Sort(svcNames)

	for _, svcName := range svcNames {
		svc := doc.Services[svcName]

		ports := parseComposePorts(svc.Ports)
		networks := parseComposeMapOrListKeys(&svc.Networks)
		volumes := parseComposeVolumes(svc.Volumes)
		dependsOn := parseComposeMapOrListKeys(&svc.DependsOn)
		rawSecrets := parseComposeSecrets(svc.Secrets)

		resolvedSecrets := make([]string, 0, len(rawSecrets))
		for _, secKey := range rawSecrets {
			secName := secKey
			if mapped, ok := topSecretKeyToName[secKey]; ok {
				secName = mapped
			}
			resolvedSecrets = append(resolvedSecrets, secName)
			acc := ensureSecret(secName, relPath, false)
			acc.consumers[svcName] = true

			rf.Bindings = append(rf.Bindings, facts.BindingFact{
				ID:     fmt.Sprintf("compose:secret:%s->%s", svcName, secName),
				Kind:   "secret_ref",
				Source: svcName,
				Target: secName,
				Label:  "compose secret",
				Path:   relPath,
			})
		}

		for _, dep := range dependsOn {
			rf.Dependencies = append(rf.Dependencies, facts.DependencyEdge{
				From:    svcName,
				To:      dep,
				Kind:    "depends_on",
				Path:    relPath,
				Demoted: demoted,
			})
		}

		for _, netName := range networks {
			rf.Bindings = append(rf.Bindings, facts.BindingFact{
				ID:          fmt.Sprintf("compose:network:%s->%s", svcName, netName),
				Kind:        "network",
				Source:      svcName,
				Target:      netName,
				Label:       "network",
				NetworkZone: netName,
				Path:        relPath,
			})
		}

		for _, portSpec := range ports {
			proto, portNum := parseComposeEndpointPort(portSpec)
			if portNum != "" {
				rf.Listeners = append(rf.Listeners, facts.EndpointFact{
					Protocol:  proto,
					Port:      portNum,
					Path:      relPath,
					Component: svcName,
					Demoted:   demoted,
				})
			}
		}

		rf.Workloads = append(rf.Workloads, facts.WorkloadFact{
			Name:       svcName,
			Kind:       "compose_service",
			Image:      strings.TrimSpace(svc.Image),
			Ports:      ports,
			Networks:   networks,
			Volumes:    volumes,
			DependsOn:  dependsOn,
			SecretRefs: resolvedSecrets,
			Path:       relPath,
		})
	}
}

func parseComposePorts(nodes []yaml.Node) []string {
	out := make([]string, 0, len(nodes))
	for i := range nodes {
		n := resolveAliasNode(&nodes[i])
		if n == nil {
			continue
		}
		switch n.Kind {
		case yaml.ScalarNode:
			if v := strings.TrimSpace(n.Value); v != "" {
				out = append(out, v)
			}
		case yaml.MappingNode:
			published := mappingScalar(n, "published")
			target := mappingScalar(n, "target")
			proto := mappingScalar(n, "protocol")
			spec := ""
			switch {
			case published != "" && target != "":
				spec = published + ":" + target
			case target != "":
				spec = target
			case published != "":
				spec = published
			}
			if spec != "" {
				if proto != "" {
					spec += "/" + strings.ToLower(proto)
				}
				out = append(out, spec)
			}
		}
	}
	return out
}

func parseComposeVolumes(nodes []yaml.Node) []string {
	out := make([]string, 0, len(nodes))
	for i := range nodes {
		n := resolveAliasNode(&nodes[i])
		if n == nil {
			continue
		}
		switch n.Kind {
		case yaml.ScalarNode:
			if v := strings.TrimSpace(n.Value); v != "" {
				out = append(out, v)
			}
		case yaml.MappingNode:
			src := mappingScalar(n, "source")
			tgt := mappingScalar(n, "target")
			switch {
			case src != "" && tgt != "":
				out = append(out, src+":"+tgt)
			case tgt != "":
				out = append(out, tgt)
			case src != "":
				out = append(out, src)
			}
		}
	}
	return out
}

func parseComposeMapOrListKeys(node *yaml.Node) []string {
	n := resolveAliasNode(node)
	if n == nil || n.Kind == 0 {
		return []string{}
	}
	out := make([]string, 0)
	switch n.Kind {
	case yaml.SequenceNode:
		for _, item := range n.Content {
			item = resolveAliasNode(item)
			if item != nil && item.Kind == yaml.ScalarNode {
				if v := strings.TrimSpace(item.Value); v != "" {
					out = append(out, v)
				}
			}
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			keyNode := resolveAliasNode(n.Content[i])
			if keyNode != nil && keyNode.Kind == yaml.ScalarNode {
				if v := strings.TrimSpace(keyNode.Value); v != "" {
					out = append(out, v)
				}
			}
		}
	}
	return out
}

func parseComposeSecrets(nodes []yaml.Node) []string {
	out := make([]string, 0, len(nodes))
	for i := range nodes {
		n := resolveAliasNode(&nodes[i])
		if n == nil {
			continue
		}
		switch n.Kind {
		case yaml.ScalarNode:
			if v := strings.TrimSpace(n.Value); v != "" {
				out = append(out, v)
			}
		case yaml.MappingNode:
			if src := mappingScalar(n, "source"); src != "" {
				out = append(out, src)
			} else if target := mappingScalar(n, "target"); target != "" {
				out = append(out, target)
			}
		}
	}
	return out
}

func parseComposeEndpointPort(spec string) (proto, port string) {
	proto = "tcp"
	clean := strings.TrimSpace(spec)
	if idx := strings.IndexByte(clean, '/'); idx >= 0 {
		if p := strings.ToLower(strings.TrimSpace(clean[idx+1:])); p != "" {
			proto = p
		}
		clean = clean[:idx]
	}
	// Strip host IP / host port prefix, keeping container target port or published port.
	// E.g. "127.0.0.1:8080:80" -> "8080" (published) or "80" (target).
	// Using published port if present (more meaningful for listeners), else target.
	parts := strings.Split(clean, ":")
	switch len(parts) {
	case 1:
		port = parts[0]
	case 2:
		port = parts[0]
		if port == "" {
			port = parts[1]
		}
	default:
		// ip:published:target
		port = parts[len(parts)-2]
		if port == "" {
			port = parts[len(parts)-1]
		}
	}
	return proto, strings.TrimSpace(port)
}

func resolveAliasNode(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

func mappingNodeValue(m *yaml.Node, key string) *yaml.Node {
	m = resolveAliasNode(m)
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k := resolveAliasNode(m.Content[i])
		if k != nil && k.Value == key {
			return resolveAliasNode(m.Content[i+1])
		}
	}
	return nil
}

func mappingScalar(m *yaml.Node, key string) string {
	v := mappingNodeValue(m, key)
	if v == nil || v.Kind != yaml.ScalarNode {
		return ""
	}
	return strings.TrimSpace(v.Value)
}

func containsHelmTemplate(data []byte) bool {
	return bytes.Contains(data, []byte("{{")) && bytes.Contains(data, []byte("}}"))
}
