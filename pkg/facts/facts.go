package facts

import (
	"errors"
	"path"
	"slices"
	"strings"
)

// SchemaV1 is the canonical schema identifier for RepoFacts documents.
const SchemaV1 = "drawctl/facts/v1"

// RepoFacts captures deterministic, metadata-only structural facts extracted from a repository.
type RepoFacts struct {
	Schema       string           `json:"schema"`
	Repo         string           `json:"repo"`
	Commit       string           `json:"commit"`
	GeneratedAt  string           `json:"generated_at"`
	Languages    []string         `json:"languages"`
	Modules      []ModuleFact     `json:"modules"`
	Packages     []PackageFact    `json:"packages"`
	Entrypoints  []EntrypointFact `json:"entrypoints"`
	Services     []ServiceFact    `json:"services"`
	Interfaces   []InterfaceFact  `json:"interfaces"`
	Dependencies []DependencyEdge `json:"dependencies"`
	Listeners    []EndpointFact   `json:"listeners"`
	Dialers      []EndpointFact   `json:"dialers"`
	Secrets      []SecretRef      `json:"secrets"`
	Bindings     []BindingFact    `json:"bindings"`
	Workloads    []WorkloadFact   `json:"workloads"`
	Terraform    *TerraformFacts  `json:"terraform,omitempty"`
	Files        []string         `json:"files"`
	Summary      SummaryFact      `json:"summary"`
}

// ModuleFact describes a language module or workspace manifest (e.g. go.mod, package.json).
type ModuleFact struct {
	Name     string `json:"name"`
	Language string `json:"language"`
	Path     string `json:"path"`
	Detail   string `json:"detail,omitempty"`
}

// PackageFact describes a code package or directory module.
type PackageFact struct {
	Name         string   `json:"name"`
	ImportPath   string   `json:"import_path,omitempty"`
	Path         string   `json:"path"`
	Language     string   `json:"language"`
	Role         string   `json:"role,omitempty"`
	Demoted      bool     `json:"demoted,omitempty"`
	DemoteReason string   `json:"demote_reason,omitempty"`
	Exports      []string `json:"exports,omitempty"`
}

// EntrypointFact describes a binary, CLI, server, or worker entrypoint.
type EntrypointFact struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Path     string `json:"path"`
	Language string `json:"language"`
	Role     string `json:"role,omitempty"`
	Demoted  bool   `json:"demoted,omitempty"`
}

// ServiceFact describes an RPC, HTTP, or worker service boundary.
type ServiceFact struct {
	Name     string   `json:"name"`
	Kind     string   `json:"kind"`
	Path     string   `json:"path"`
	Protocol string   `json:"protocol,omitempty"`
	Methods  []string `json:"methods,omitempty"`
	Demoted  bool     `json:"demoted,omitempty"`
}

// InterfaceFact describes a key exported interface/contract.
type InterfaceFact struct {
	Name    string   `json:"name"`
	Package string   `json:"package,omitempty"`
	Path    string   `json:"path"`
	Methods []string `json:"methods,omitempty"`
	Demoted bool     `json:"demoted,omitempty"`
}

// DependencyEdge describes an internal dependency between packages or components.
type DependencyEdge struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Kind    string `json:"kind,omitempty"`
	Path    string `json:"path,omitempty"`
	Demoted bool   `json:"demoted,omitempty"`
}

// EndpointFact describes a network listener or outbound dialer.
type EndpointFact struct {
	Protocol  string `json:"protocol"`
	Address   string `json:"address,omitempty"`
	Port      string `json:"port,omitempty"`
	Path      string `json:"path"`
	Component string `json:"component,omitempty"`
	Demoted   bool   `json:"demoted,omitempty"`
}

// SecretRef captures metadata-only secret references and consumption edges.
// It strictly omits any secret value or default literal.
type SecretRef struct {
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	Sensitive  bool     `json:"sensitive"`
	Keys       []string `json:"keys,omitempty"`
	SourcePath string   `json:"source_path"`
	Consumers  []string `json:"consumers,omitempty"`
	Provider   string   `json:"provider,omitempty"`
}

// BindingFact captures IAM, security group, route, listener, network, or secret bindings.
type BindingFact struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	Source      string   `json:"source"`
	Target      string   `json:"target"`
	Label       string   `json:"label,omitempty"`
	Protocol    string   `json:"protocol,omitempty"`
	Ports       []string `json:"ports,omitempty"`
	NetworkZone string   `json:"network_zone,omitempty"`
	Direction   string   `json:"direction,omitempty"`
	Path        string   `json:"path"`
}

// WorkloadFact describes container, compose, or Kubernetes workloads.
type WorkloadFact struct {
	Name       string   `json:"name"`
	Kind       string   `json:"kind"`
	Namespace  string   `json:"namespace,omitempty"`
	Image      string   `json:"image,omitempty"`
	Ports      []string `json:"ports,omitempty"`
	Networks   []string `json:"networks,omitempty"`
	Volumes    []string `json:"volumes,omitempty"`
	DependsOn  []string `json:"depends_on,omitempty"`
	SecretRefs []string `json:"secret_refs,omitempty"`
	Path       string   `json:"path"`
}

// TerraformFacts captures declarative Terraform / OpenTofu structural facts.
type TerraformFacts struct {
	Providers []string         `json:"providers"`
	Modules   []TFModuleFact   `json:"modules"`
	Resources []TFResourceFact `json:"resources"`
	Variables []TFVariableFact `json:"variables"`
	Outputs   []TFOutputFact   `json:"outputs"`
}

// TFModuleFact describes a Terraform module call block.
type TFModuleFact struct {
	Name   string `json:"name"`
	Source string `json:"source,omitempty"`
	Path   string `json:"path"`
}

// TFResourceFact describes a Terraform resource or data block.
type TFResourceFact struct {
	Type        string   `json:"type"`
	Name        string   `json:"name"`
	Address     string   `json:"address"`
	Provider    string   `json:"provider,omitempty"`
	Plane       string   `json:"plane,omitempty"`
	Role        string   `json:"role,omitempty"`
	NetworkZone string   `json:"network_zone,omitempty"`
	BindingKind string   `json:"binding_kind,omitempty"`
	DependsOn   []string `json:"depends_on,omitempty"`
	References  []string `json:"references,omitempty"`
	Path        string   `json:"path"`
}

// TFVariableFact records a Terraform variable declaration without literal defaults.
type TFVariableFact struct {
	Name      string `json:"name"`
	Sensitive bool   `json:"sensitive"`
	Path      string `json:"path"`
}

// TFOutputFact records a Terraform output declaration.
type TFOutputFact struct {
	Name      string `json:"name"`
	Sensitive bool   `json:"sensitive"`
	Path      string `json:"path"`
}

// SummaryFact summarizes repository extraction counts.
type SummaryFact struct {
	TotalFiles          int `json:"total_files"`
	PrimaryPackages     int `json:"primary_packages"`
	DemotedTestPackages int `json:"demoted_test_packages"`
	DemotedMockPackages int `json:"demoted_mock_packages"`
	EntrypointCount     int `json:"entrypoint_count"`
	ServiceCount        int `json:"service_count"`
	SecretsCount        int `json:"secrets_count"`
	BindingsCount       int `json:"bindings_count"`
	WorkloadsCount      int `json:"workloads_count"`
	TerraformResources  int `json:"terraform_resources"`
}

// NewRepoFacts constructs an initialized RepoFacts document with non-nil slices.
func NewRepoFacts(repo, commit, generatedAt string) *RepoFacts {
	return &RepoFacts{
		Schema:       SchemaV1,
		Repo:         repo,
		Commit:       commit,
		GeneratedAt:  generatedAt,
		Languages:    []string{},
		Modules:      []ModuleFact{},
		Packages:     []PackageFact{},
		Entrypoints:  []EntrypointFact{},
		Services:     []ServiceFact{},
		Interfaces:   []InterfaceFact{},
		Dependencies: []DependencyEdge{},
		Listeners:    []EndpointFact{},
		Dialers:      []EndpointFact{},
		Secrets:      []SecretRef{},
		Bindings:     []BindingFact{},
		Workloads:    []WorkloadFact{},
		Files:        []string{},
	}
}

// NormalizeRelPath validates and normalizes a repository-relative POSIX path.
// It rejects empty paths, absolute paths, drive/volume prefixes, and ".." traversal.
func NormalizeRelPath(p string) (string, error) {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return "", errors.New("path must not be empty")
	}

	posix := strings.ReplaceAll(trimmed, "\\", "/")
	if strings.HasPrefix(posix, "/") {
		return "", errors.New("absolute path is not allowed")
	}
	if len(posix) >= 2 && posix[1] == ':' && isASCIILetter(posix[0]) {
		return "", errors.New("volume path is not allowed")
	}

	for _, seg := range strings.Split(posix, "/") {
		if seg == ".." {
			return "", errors.New("path traversal '..' is not allowed")
		}
	}

	cleaned := path.Clean(posix)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", errors.New("path traversal '..' is not allowed")
	}
	if cleaned == "." {
		return ".", nil
	}
	cleaned = strings.TrimPrefix(cleaned, "./")
	if cleaned == "" {
		return "", errors.New("path must not be empty")
	}
	return cleaned, nil
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// IsBlockedSecretFile reports whether relPath targets a secret-bearing file
// that must never be opened or read (.env*, *.tfvars*, *.tfstate*, *.pem, *.key).
func IsBlockedSecretFile(relPath string) bool {
	posix := strings.ReplaceAll(strings.TrimSpace(relPath), "\\", "/")
	base := strings.ToLower(path.Base(posix))
	if base == "" || base == "." || base == "/" {
		return false
	}

	if base == ".env" || strings.HasPrefix(base, ".env.") {
		return true
	}
	if strings.HasSuffix(base, ".tfvars") || strings.HasSuffix(base, ".tfvars.json") {
		return true
	}
	if strings.HasSuffix(base, ".tfstate") || strings.Contains(base, ".tfstate.") {
		return true
	}
	if strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key") {
		return true
	}
	return false
}

// IsTestOrMockPath reports whether relPath belongs to tests, mocks, or fixtures
// that should be demoted in primary architecture synthesis.
func IsTestOrMockPath(relPath string) bool {
	norm, err := NormalizeRelPath(relPath)
	if err != nil {
		return false
	}
	lower := strings.ToLower(norm)
	base := path.Base(lower)

	if strings.HasSuffix(base, "_test.go") ||
		strings.HasSuffix(base, ".test.ts") ||
		strings.HasSuffix(base, ".test.tsx") ||
		strings.HasSuffix(base, ".spec.ts") ||
		strings.HasSuffix(base, ".spec.tsx") {
		return true
	}

	segments := strings.Split(lower, "/")
	for i, seg := range segments {
		switch seg {
		case "mocks", "mock", "__mocks__", "testdata", "fixtures":
			return true
		case "test":
			if i > 0 && segments[i-1] == "internal" {
				return true
			}
		}
	}
	return false
}

// StripLineSuffix removes an optional trailing :line or :line:col suffix from a path.
func StripLineSuffix(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	// Strip up to two trailing numeric :<digits> segments (e.g. file.tf:14 or file.tf:14:2).
	for range 2 {
		idx := strings.LastIndexByte(trimmed, ':')
		if idx <= 0 {
			break
		}
		suffix := trimmed[idx+1:]
		if !isAllDigits(suffix) {
			break
		}
		trimmed = trimmed[:idx]
	}
	return trimmed
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// HasPath checks whether relPath (optionally carrying a :line suffix) matches
// a known file or directory prefix recorded in RepoFacts.
func (f *RepoFacts) HasPath(relPath string) bool {
	if f == nil {
		return false
	}
	stripped := StripLineSuffix(relPath)
	norm, err := NormalizeRelPath(stripped)
	if err != nil {
		return false
	}

	matchesCandidate := func(candidate string) bool {
		if candidate == "" {
			return false
		}
		cNorm, err := NormalizeRelPath(StripLineSuffix(candidate))
		if err != nil {
			return false
		}
		if cNorm == norm {
			return true
		}
		if norm == "." {
			return false
		}
		return strings.HasPrefix(cNorm, norm+"/")
	}

	for _, file := range f.Files {
		if matchesCandidate(file) {
			return true
		}
	}
	for _, p := range f.Packages {
		if matchesCandidate(p.Path) {
			return true
		}
	}
	for _, m := range f.Modules {
		if matchesCandidate(m.Path) {
			return true
		}
	}
	for _, e := range f.Entrypoints {
		if matchesCandidate(e.Path) {
			return true
		}
	}
	for _, s := range f.Services {
		if matchesCandidate(s.Path) {
			return true
		}
	}
	for _, iface := range f.Interfaces {
		if matchesCandidate(iface.Path) {
			return true
		}
	}
	for _, w := range f.Workloads {
		if matchesCandidate(w.Path) {
			return true
		}
	}
	for _, b := range f.Bindings {
		if matchesCandidate(b.Path) {
			return true
		}
	}
	for _, sec := range f.Secrets {
		if matchesCandidate(sec.SourcePath) {
			return true
		}
	}
	if f.Terraform != nil {
		for _, m := range f.Terraform.Modules {
			if matchesCandidate(m.Path) {
				return true
			}
		}
		for _, r := range f.Terraform.Resources {
			if matchesCandidate(r.Path) {
				return true
			}
		}
		for _, v := range f.Terraform.Variables {
			if matchesCandidate(v.Path) {
				return true
			}
		}
		for _, o := range f.Terraform.Outputs {
			if matchesCandidate(o.Path) {
				return true
			}
		}
	}
	return false
}

// PruneDemoted returns a deterministic copy of RepoFacts omitting demoted
// test/mock entries while preserving Summary counts.
func (f *RepoFacts) PruneDemoted() *RepoFacts {
	if f == nil {
		return nil
	}

	out := NewRepoFacts(f.Repo, f.Commit, f.GeneratedAt)
	out.Schema = f.Schema
	out.Summary = f.Summary
	out.Languages = slices.Clone(f.Languages)
	if out.Languages == nil {
		out.Languages = []string{}
	}
	out.Modules = slices.Clone(f.Modules)
	if out.Modules == nil {
		out.Modules = []ModuleFact{}
	}

	for _, p := range f.Packages {
		if p.Demoted {
			continue
		}
		cp := p
		cp.Exports = slices.Clone(p.Exports)
		out.Packages = append(out.Packages, cp)
	}
	for _, e := range f.Entrypoints {
		if !e.Demoted {
			out.Entrypoints = append(out.Entrypoints, e)
		}
	}
	for _, s := range f.Services {
		if s.Demoted {
			continue
		}
		cp := s
		cp.Methods = slices.Clone(s.Methods)
		out.Services = append(out.Services, cp)
	}
	for _, iface := range f.Interfaces {
		if iface.Demoted {
			continue
		}
		cp := iface
		cp.Methods = slices.Clone(iface.Methods)
		out.Interfaces = append(out.Interfaces, cp)
	}
	for _, d := range f.Dependencies {
		if !d.Demoted {
			out.Dependencies = append(out.Dependencies, d)
		}
	}
	for _, l := range f.Listeners {
		if !l.Demoted {
			out.Listeners = append(out.Listeners, l)
		}
	}
	for _, d := range f.Dialers {
		if !d.Demoted {
			out.Dialers = append(out.Dialers, d)
		}
	}
	for _, sec := range f.Secrets {
		cp := sec
		cp.Keys = slices.Clone(sec.Keys)
		cp.Consumers = slices.Clone(sec.Consumers)
		out.Secrets = append(out.Secrets, cp)
	}
	for _, b := range f.Bindings {
		cp := b
		cp.Ports = slices.Clone(b.Ports)
		out.Bindings = append(out.Bindings, cp)
	}
	for _, w := range f.Workloads {
		cp := w
		cp.Ports = slices.Clone(w.Ports)
		cp.Networks = slices.Clone(w.Networks)
		cp.Volumes = slices.Clone(w.Volumes)
		cp.DependsOn = slices.Clone(w.DependsOn)
		cp.SecretRefs = slices.Clone(w.SecretRefs)
		out.Workloads = append(out.Workloads, cp)
	}

	if f.Terraform != nil {
		tf := &TerraformFacts{
			Providers: slices.Clone(f.Terraform.Providers),
			Modules:   slices.Clone(f.Terraform.Modules),
			Resources: make([]TFResourceFact, 0, len(f.Terraform.Resources)),
			Variables: slices.Clone(f.Terraform.Variables),
			Outputs:   slices.Clone(f.Terraform.Outputs),
		}
		for _, r := range f.Terraform.Resources {
			cp := r
			cp.DependsOn = slices.Clone(r.DependsOn)
			cp.References = slices.Clone(r.References)
			tf.Resources = append(tf.Resources, cp)
		}
		out.Terraform = tf
	}

	for _, file := range f.Files {
		if !IsTestOrMockPath(file) {
			out.Files = append(out.Files, file)
		}
	}

	return out
}
