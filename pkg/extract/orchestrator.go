package extract

import (
	"context"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/amanmagar/drawctl/pkg/config"
	"github.com/amanmagar/drawctl/pkg/facts"
)

func init() {
	RegisterOrchestrator(extractRepo)
}

func extractRepo(ctx context.Context, source string, opts ExtractOptions) (*facts.RepoFacts, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	target := strings.TrimSpace(source)
	if target == "" {
		target = "."
	}

	detail := strings.TrimSpace(opts.Detail)
	if detail == "" {
		detail = "compact"
	}
	if detail != "compact" && detail != "full" {
		return nil, fmt.Errorf("invalid detail mode %q: expected \"compact\" or \"full\"", detail)
	}

	var localDir string
	var repoName string
	var commitSHA string
	resolvedByPlugin := false

	for _, resolver := range RegisteredResolvers() {
		if resolver != nil && resolver.CanResolve(target) {
			rs, err := resolver.Resolve(ctx, target, opts.Ref)
			if rs.Cleanup != nil {
				defer rs.Cleanup()
			}
			if err != nil {
				return nil, fmt.Errorf("resolve source %q: %w", target, err)
			}
			localDir = rs.LocalDir
			repoName = rs.RepoName
			commitSHA = rs.CommitSHA
			resolvedByPlugin = true
			break
		}
	}

	if !resolvedByPlugin {
		if looksLikeRemoteURL(target) {
			return nil, fmt.Errorf("no remote source resolver registered for %q", target)
		}
		info, err := os.Stat(target)
		if err != nil {
			return nil, fmt.Errorf("stat source directory %q: %w", target, err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("source path %q is not a directory", target)
		}
		localDir = target
	}

	gitRepo, gitCommit := ResolveGitInfo(ctx, localDir)
	if repoName == "" {
		repoName = gitRepo
	}
	if commitSHA == "" {
		commitSHA = gitCommit
	}

	exclude := slices.Clone(opts.Exclude)
	if opts.Exclude == nil {
		exclude = config.Default().Extract.Exclude
	}

	entries, err := WalkRepo(localDir, exclude)
	if err != nil {
		return nil, err
	}

	generatedAt := strings.TrimSpace(opts.Now)
	if generatedAt == "" {
		generatedAt = time.Now().UTC().Format(time.RFC3339)
	}

	rf := facts.NewRepoFacts(repoName, commitSHA, generatedAt)
	for _, entry := range entries {
		if !entry.IsDir {
			rf.Files = append(rf.Files, entry.RelPath)
		}
	}

	sc := &ScanContext{
		RootDir: localDir,
		Files:   entries,
		Config: config.ExtractConfig{
			Exclude:         exclude,
			TerraformDetail: detail,
		},
		Facts:      rf,
		ReadFile:   NewSafeReadFile(localDir),
		DemotePath: facts.IsTestOrMockPath,
	}

	scannersList := RegisteredScanners()
	slices.SortFunc(scannersList, func(a, b Scanner) int {
		return strings.Compare(a.Name(), b.Name())
	})
	for _, scanner := range scannersList {
		if scanner == nil {
			continue
		}
		if err := scanner.Scan(ctx, sc); err != nil {
			return nil, fmt.Errorf("scanner %q: %w", scanner.Name(), err)
		}
	}

	discoverLanguagesAndManifests(sc)
	finalizeRepoFacts(rf)
	return rf, nil
}

func looksLikeRemoteURL(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "ssh://") ||
		strings.HasPrefix(lower, "git://") ||
		strings.HasPrefix(lower, "git@")
}

func discoverLanguagesAndManifests(sc *ScanContext) {
	if sc == nil || sc.Facts == nil {
		return
	}

	langSet := make(map[string]bool, len(sc.Facts.Languages)+8)
	for _, lang := range sc.Facts.Languages {
		if lang != "" {
			langSet[lang] = true
		}
	}

	existingModules := make(map[string]bool, len(sc.Facts.Modules))
	for _, m := range sc.Facts.Modules {
		existingModules[m.Path] = true
	}

	for _, f := range sc.Files {
		if f.IsDir {
			continue
		}
		if lang := languageForFile(f); lang != "" {
			langSet[lang] = true
		}

		if manifestLang, ok := manifestLanguageForName(f.Name); ok && !existingModules[f.RelPath] {
			modName := path.Dir(f.RelPath)
			if modName == "." {
				modName = sc.Facts.Repo
			} else {
				modName = path.Base(modName)
			}
			sc.Facts.Modules = append(sc.Facts.Modules, facts.ModuleFact{
				Name:     modName,
				Language: manifestLang,
				Path:     f.RelPath,
			})
			existingModules[f.RelPath] = true
		}
	}

	langs := make([]string, 0, len(langSet))
	for lang := range langSet {
		langs = append(langs, lang)
	}
	slices.Sort(langs)
	sc.Facts.Languages = langs
}

func languageForFile(f FileEntry) string {
	switch f.Ext {
	case ".go":
		return "go"
	case ".ts", ".tsx", ".mts", ".cts":
		return "typescript"
	case ".js", ".jsx", ".mjs", ".cjs":
		return "javascript"
	case ".proto":
		return "protobuf"
	case ".tf", ".tofu":
		return "terraform"
	case ".py":
		return "python"
	case ".rs":
		return "rust"
	case ".java":
		return "java"
	case ".kt", ".kts":
		return "kotlin"
	case ".rb":
		return "ruby"
	case ".cs":
		return "csharp"
	case ".c", ".h", ".cc", ".cpp", ".cxx", ".hpp":
		return "c/c++"
	case ".sh":
		return "shell"
	}

	lowerName := strings.ToLower(f.Name)
	switch {
	case lowerName == "dockerfile" || strings.HasPrefix(lowerName, "dockerfile."):
		return "dockerfile"
	case lowerName == "cargo.toml":
		return "rust"
	case lowerName == "pyproject.toml" || lowerName == "requirements.txt" || lowerName == "setup.py":
		return "python"
	case lowerName == "pom.xml" || lowerName == "build.gradle" || lowerName == "build.gradle.kts":
		return "java"
	case lowerName == "gemfile":
		return "ruby"
	}
	return ""
}

func manifestLanguageForName(name string) (string, bool) {
	switch strings.ToLower(name) {
	case "cargo.toml":
		return "rust", true
	case "pyproject.toml", "requirements.txt", "setup.py":
		return "python", true
	case "pom.xml", "build.gradle", "build.gradle.kts":
		return "java", true
	case "gemfile":
		return "ruby", true
	case "composer.json":
		return "php", true
	case "package.swift":
		return "swift", true
	case "go.mod":
		return "go", true
	case "package.json":
		return "typescript", true
	default:
		return "", false
	}
}

func finalizeRepoFacts(rf *facts.RepoFacts) {
	if rf == nil {
		return
	}

	rf.Files = dedupSortedStrings(rf.Files)
	rf.Languages = dedupSortedStrings(rf.Languages)

	slices.SortFunc(rf.Modules, func(a, b facts.ModuleFact) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.Language, b.Language)
	})

	for i := range rf.Packages {
		rf.Packages[i].Exports = dedupSortedStrings(rf.Packages[i].Exports)
	}
	slices.SortFunc(rf.Packages, func(a, b facts.PackageFact) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		if c := strings.Compare(a.ImportPath, b.ImportPath); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})

	slices.SortFunc(rf.Entrypoints, func(a, b facts.EntrypointFact) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.Kind, b.Kind)
	})

	for i := range rf.Services {
		rf.Services[i].Methods = dedupSortedStrings(rf.Services[i].Methods)
	}
	slices.SortFunc(rf.Services, func(a, b facts.ServiceFact) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		if c := strings.Compare(a.Kind, b.Kind); c != 0 {
			return c
		}
		return strings.Compare(a.Protocol, b.Protocol)
	})

	for i := range rf.Interfaces {
		rf.Interfaces[i].Methods = dedupSortedStrings(rf.Interfaces[i].Methods)
	}
	slices.SortFunc(rf.Interfaces, func(a, b facts.InterfaceFact) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		if c := strings.Compare(a.Package, b.Package); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})

	slices.SortFunc(rf.Dependencies, func(a, b facts.DependencyEdge) int {
		if c := strings.Compare(a.From, b.From); c != 0 {
			return c
		}
		if c := strings.Compare(a.To, b.To); c != 0 {
			return c
		}
		if c := strings.Compare(a.Kind, b.Kind); c != 0 {
			return c
		}
		return strings.Compare(a.Path, b.Path)
	})

	sortEndpoints(rf.Listeners)
	sortEndpoints(rf.Dialers)

	for i := range rf.Secrets {
		rf.Secrets[i].Keys = dedupSortedStrings(rf.Secrets[i].Keys)
		rf.Secrets[i].Consumers = dedupSortedStrings(rf.Secrets[i].Consumers)
	}
	slices.SortFunc(rf.Secrets, func(a, b facts.SecretRef) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		if c := strings.Compare(a.Kind, b.Kind); c != 0 {
			return c
		}
		return strings.Compare(a.SourcePath, b.SourcePath)
	})

	for i := range rf.Bindings {
		rf.Bindings[i].Ports = dedupSortedStrings(rf.Bindings[i].Ports)
	}
	slices.SortFunc(rf.Bindings, func(a, b facts.BindingFact) int {
		if c := strings.Compare(a.ID, b.ID); c != 0 {
			return c
		}
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		return strings.Compare(a.Kind, b.Kind)
	})

	for i := range rf.Workloads {
		rf.Workloads[i].Ports = dedupSortedStrings(rf.Workloads[i].Ports)
		rf.Workloads[i].Networks = dedupSortedStrings(rf.Workloads[i].Networks)
		rf.Workloads[i].Volumes = dedupSortedStrings(rf.Workloads[i].Volumes)
		rf.Workloads[i].DependsOn = dedupSortedStrings(rf.Workloads[i].DependsOn)
		rf.Workloads[i].SecretRefs = dedupSortedStrings(rf.Workloads[i].SecretRefs)
	}
	slices.SortFunc(rf.Workloads, func(a, b facts.WorkloadFact) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		if c := strings.Compare(a.Kind, b.Kind); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})

	if rf.Terraform != nil {
		rf.Terraform.Providers = dedupSortedStrings(rf.Terraform.Providers)
		slices.SortFunc(rf.Terraform.Modules, func(a, b facts.TFModuleFact) int {
			if c := strings.Compare(a.Path, b.Path); c != 0 {
				return c
			}
			return strings.Compare(a.Name, b.Name)
		})
		slices.SortFunc(rf.Terraform.Resources, func(a, b facts.TFResourceFact) int {
			if c := strings.Compare(a.Address, b.Address); c != 0 {
				return c
			}
			return strings.Compare(a.Path, b.Path)
		})
		slices.SortFunc(rf.Terraform.Variables, func(a, b facts.TFVariableFact) int {
			if c := strings.Compare(a.Name, b.Name); c != 0 {
				return c
			}
			return strings.Compare(a.Path, b.Path)
		})
		slices.SortFunc(rf.Terraform.Outputs, func(a, b facts.TFOutputFact) int {
			if c := strings.Compare(a.Name, b.Name); c != 0 {
				return c
			}
			return strings.Compare(a.Path, b.Path)
		})
	}

	summary := facts.SummaryFact{
		TotalFiles:    len(rf.Files),
		SecretsCount:  len(rf.Secrets),
		BindingsCount: len(rf.Bindings),
		WorkloadsCount: len(rf.Workloads),
	}
	for _, p := range rf.Packages {
		if !p.Demoted {
			summary.PrimaryPackages++
			continue
		}
		if strings.Contains(strings.ToLower(p.DemoteReason), "mock") {
			summary.DemotedMockPackages++
		} else {
			summary.DemotedTestPackages++
		}
	}
	for _, e := range rf.Entrypoints {
		if !e.Demoted {
			summary.EntrypointCount++
		}
	}
	for _, s := range rf.Services {
		if !s.Demoted {
			summary.ServiceCount++
		}
	}
	if rf.Terraform != nil {
		summary.TerraformResources = len(rf.Terraform.Resources)
	}
	rf.Summary = summary
}

func sortEndpoints(items []facts.EndpointFact) {
	slices.SortFunc(items, func(a, b facts.EndpointFact) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		if c := strings.Compare(a.Protocol, b.Protocol); c != 0 {
			return c
		}
		if c := strings.Compare(a.Address, b.Address); c != 0 {
			return c
		}
		if c := strings.Compare(a.Port, b.Port); c != 0 {
			return c
		}
		return strings.Compare(a.Component, b.Component)
	})
}

func dedupSortedStrings(items []string) []string {
	if len(items) == 0 {
		return []string{}
	}
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	slices.Sort(out)
	return out
}
