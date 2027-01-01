package check

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/amanmagar/drawctl/pkg/extract"
	"github.com/amanmagar/drawctl/pkg/facts"
	"github.com/amanmagar/drawctl/pkg/render"
)

// Sentinel errors returned when input files or repositories cannot be checked (CLI exit code 2).
var (
	ErrMalformedDiagram = errors.New("malformed or unreadable diagram")
	ErrInvalidRepo      = errors.New("invalid or unreadable repository")
)

// Options configures an offline provenance and repository drift check.
type Options struct {
	DiagramPath string
	RepoDir     string
	Strict      bool
	Exclude     []string
}

// ProvenanceFinding describes a broken, missing, or non-repo-relative data-provenance entry.
type ProvenanceFinding struct {
	DiagramID   string `json:"diagram_id,omitempty"`
	DiagramName string `json:"diagram_name,omitempty"`
	CellID      string `json:"cell_id"`
	ModelID     string `json:"model_id,omitempty"`
	Label       string `json:"label,omitempty"`
	Provenance  string `json:"provenance"`
	Reason      string `json:"reason"`
}

// UncoveredComponent describes a non-demoted entrypoint, service, or workload
// in the repository not covered by any diagram node's data-provenance.
type UncoveredComponent struct {
	Kind     string `json:"kind"`
	Subkind  string `json:"subkind,omitempty"`
	Name     string `json:"name"`
	Path     string `json:"path"`
	Language string `json:"language,omitempty"`
	Protocol string `json:"protocol,omitempty"`
}

// GitChurn summarizes embedded data-commit age relative to current repository HEAD.
type GitChurn struct {
	Available     bool   `json:"available"`
	DiagramCommit string `json:"diagram_commit,omitempty"`
	HeadCommit    string `json:"head_commit,omitempty"`
	CommitsBehind int    `json:"commits_behind"`
	UpToDate      bool   `json:"up_to_date"`
}

// Report contains the deterministic findings of an offline diagram check.
type Report struct {
	DiagramPath         string               `json:"diagram_path"`
	RepoDir             string               `json:"repo_dir"`
	CheckedProvenances  int                  `json:"checked_provenances"`
	BrokenProvenance    []ProvenanceFinding  `json:"broken_provenance"`
	UncoveredComponents []UncoveredComponent `json:"uncovered_components"`
	GitChurn            *GitChurn            `json:"git_churn,omitempty"`
}

// Passed reports whether the check passes under the given strictness setting.
func (r *Report) Passed(strict bool) bool {
	if r == nil {
		return false
	}
	if len(r.BrokenProvenance) > 0 {
		return false
	}
	if strict && len(r.UncoveredComponents) > 0 {
		return false
	}
	return true
}

// ExitCode returns the deterministic CLI exit code (0 clean, 1 broken provenance or strict drift).
func (r *Report) ExitCode(strict bool) int {
	if r.Passed(strict) {
		return 0
	}
	return 1
}

// Check verifies embedded data-provenance paths and detects uncovered entrypoints,
// services, and workloads completely offline with zero LLM calls.
func Check(ctx context.Context, opts Options) (*Report, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	diagPath := strings.TrimSpace(opts.DiagramPath)
	if diagPath == "" {
		return nil, fmt.Errorf("%w: diagram path is required", ErrMalformedDiagram)
	}

	repoDir := strings.TrimSpace(opts.RepoDir)
	if repoDir == "" {
		repoDir = "."
	}
	realRepo, err := resolveRepoRoot(repoDir)
	if err != nil {
		return nil, err
	}

	dw, err := render.ReadDiagramFile(diagPath)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMalformedDiagram, err)
	}
	if dw == nil || len(dw.Diagrams) == 0 {
		return nil, fmt.Errorf("%w: diagram contains no <diagram> tabs", ErrMalformedDiagram)
	}

	report := &Report{
		DiagramPath:         diagPath,
		RepoDir:             repoDir,
		BrokenProvenance:    []ProvenanceFinding{},
		UncoveredComponents: []UncoveredComponent{},
	}

	validProvSet := make(map[string]bool)
	embeddedCommit := strings.TrimSpace(dw.Metadata.Commit)

	for _, diag := range dw.Diagrams {
		for _, cell := range diag.Cells {
			if embeddedCommit == "" {
				if c := strings.TrimSpace(cell.DataAttrs["data-commit"]); c != "" {
					embeddedCommit = c
				}
			}

			if shouldSkipCell(cell) {
				continue
			}

			rawProv, hasProv := cell.DataAttrs["data-provenance"]
			if !hasProv || strings.TrimSpace(rawProv) == "" {
				continue
			}

			entries, parseErr := parseProvenanceAttr(rawProv)
			if parseErr != nil {
				report.CheckedProvenances++
				report.BrokenProvenance = append(report.BrokenProvenance, ProvenanceFinding{
					DiagramID:   diag.ID,
					DiagramName: diag.Name,
					CellID:      cell.ID,
					ModelID:     cell.DataAttrs["data-model-id"],
					Label:       cell.Value,
					Provenance:  rawProv,
					Reason:      parseErr.Error(),
				})
				continue
			}

			for _, entry := range entries {
				report.CheckedProvenances++
				normPath, errReason := verifyRepoPath(realRepo, entry)
				if errReason != "" {
					report.BrokenProvenance = append(report.BrokenProvenance, ProvenanceFinding{
						DiagramID:   diag.ID,
						DiagramName: diag.Name,
						CellID:      cell.ID,
						ModelID:     cell.DataAttrs["data-model-id"],
						Label:       cell.Value,
						Provenance:  entry,
						Reason:      errReason,
					})
					continue
				}
				validProvSet[normPath] = true
			}
		}
	}

	validProvenances := make([]string, 0, len(validProvSet))
	for p := range validProvSet {
		validProvenances = append(validProvenances, p)
	}
	slices.Sort(validProvenances)

	rf, err := extract.Extract(ctx, realRepo, extract.ExtractOptions{
		Detail:  "compact",
		Exclude: opts.Exclude,
	})
	if err != nil {
		return nil, fmt.Errorf("extract repository facts: %w", err)
	}

	report.UncoveredComponents = findUncoveredComponents(rf, validProvenances)
	report.GitChurn = inspectGitChurn(ctx, realRepo, embeddedCommit)

	return report, nil
}

func resolveRepoRoot(repoDir string) (string, error) {
	absRepo, err := filepath.Abs(repoDir)
	if err != nil {
		return "", fmt.Errorf("%w: resolve path %q: %v", ErrInvalidRepo, repoDir, err)
	}
	realRepo, err := filepath.EvalSymlinks(absRepo)
	if err != nil {
		return "", fmt.Errorf("%w: resolve symlinks for %q: %v", ErrInvalidRepo, repoDir, err)
	}
	info, err := os.Stat(realRepo)
	if err != nil {
		return "", fmt.Errorf("%w: stat %q: %v", ErrInvalidRepo, repoDir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%w: %q is not a directory", ErrInvalidRepo, repoDir)
	}
	return realRepo, nil
}

func shouldSkipCell(cell render.DecodedCell) bool {
	if cell.ID == "0" || cell.ID == "1" {
		return true
	}
	if cell.ID == "legend_box" || strings.HasPrefix(cell.ID, "legend_item_") || cell.Parent == "legend_box" {
		return true
	}
	if len(cell.DataAttrs) == 0 {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(cell.DataAttrs["data-plane"]), "external") {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(cell.DataAttrs["data-role"]), "external") {
		return true
	}
	return false
}

func parseProvenanceAttr(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var list []string
		if err := json.Unmarshal([]byte(trimmed), &list); err != nil {
			return nil, fmt.Errorf("malformed data-provenance JSON array: %v", err)
		}
		return list, nil
	}
	if strings.HasPrefix(trimmed, `"`) {
		var single string
		if err := json.Unmarshal([]byte(trimmed), &single); err != nil {
			return nil, fmt.Errorf("malformed data-provenance JSON string: %v", err)
		}
		return []string{single}, nil
	}
	return []string{trimmed}, nil
}

func verifyRepoPath(realRepo, rawEntry string) (string, string) {
	stripped := facts.StripLineSuffix(rawEntry)
	norm, err := facts.NormalizeRelPath(stripped)
	if err != nil {
		return "", fmt.Sprintf("non-repo-relative path: %v", err)
	}

	candidate := filepath.Join(realRepo, filepath.FromSlash(norm))
	if _, err := os.Lstat(candidate); err != nil {
		return "", "path does not exist in repository (deleted, renamed, or missing)"
	}

	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", fmt.Sprintf("cannot resolve path in repository: %v", err)
	}

	rel, err := filepath.Rel(realRepo, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", "path escapes repository root"
	}

	if _, err := os.Stat(resolved); err != nil {
		return "", fmt.Sprintf("path is not accessible in repository: %v", err)
	}

	return norm, ""
}

func findUncoveredComponents(rf *facts.RepoFacts, validProvenances []string) []UncoveredComponent {
	if rf == nil {
		return []UncoveredComponent{}
	}

	var uncovered []UncoveredComponent
	for _, ep := range rf.Entrypoints {
		if ep.Demoted || facts.IsTestOrMockPath(ep.Path) {
			continue
		}
		if !isPathCovered(ep.Path, validProvenances) {
			uncovered = append(uncovered, UncoveredComponent{
				Kind:     "entrypoint",
				Subkind:  ep.Kind,
				Name:     ep.Name,
				Path:     ep.Path,
				Language: ep.Language,
			})
		}
	}

	for _, srv := range rf.Services {
		if srv.Demoted || facts.IsTestOrMockPath(srv.Path) {
			continue
		}
		if !isPathCovered(srv.Path, validProvenances) {
			uncovered = append(uncovered, UncoveredComponent{
				Kind:     "service",
				Subkind:  srv.Kind,
				Name:     srv.Name,
				Path:     srv.Path,
				Protocol: srv.Protocol,
			})
		}
	}

	for _, w := range rf.Workloads {
		if facts.IsTestOrMockPath(w.Path) {
			continue
		}
		if !isPathCovered(w.Path, validProvenances) {
			uncovered = append(uncovered, UncoveredComponent{
				Kind:    "workload",
				Subkind: w.Kind,
				Name:    w.Name,
				Path:    w.Path,
			})
		}
	}

	slices.SortFunc(uncovered, func(a, b UncoveredComponent) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		if c := strings.Compare(a.Kind, b.Kind); c != 0 {
			return c
		}
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.Subkind, b.Subkind)
	})
	if uncovered == nil {
		uncovered = []UncoveredComponent{}
	}
	return uncovered
}

func isPathCovered(componentPath string, validProvenances []string) bool {
	compNorm, err := facts.NormalizeRelPath(facts.StripLineSuffix(componentPath))
	if err != nil || compNorm == "" {
		return true
	}
	for _, provNorm := range validProvenances {
		if compNorm == provNorm {
			return true
		}
		if provNorm != "." && strings.HasPrefix(compNorm, provNorm+"/") {
			return true
		}
	}
	return false
}

func inspectGitChurn(ctx context.Context, realRepo, embeddedCommit string) *GitChurn {
	headSHA, ok := runGit(ctx, realRepo, "rev-parse", "HEAD")
	if !ok {
		return &GitChurn{
			Available:     false,
			DiagramCommit: embeddedCommit,
		}
	}

	churn := &GitChurn{
		Available:     true,
		DiagramCommit: embeddedCommit,
		HeadCommit:    headSHA,
	}

	if embeddedCommit == "" || !isSafeGitRef(embeddedCommit) {
		churn.CommitsBehind = -1
		return churn
	}

	if embeddedCommit == headSHA {
		churn.CommitsBehind = 0
		churn.UpToDate = true
		return churn
	}

	resolvedEmbedded, ok := runGit(ctx, realRepo, "rev-parse", "--verify", embeddedCommit+"^{commit}")
	if ok && resolvedEmbedded == headSHA {
		churn.CommitsBehind = 0
		churn.UpToDate = true
		return churn
	}

	countStr, ok := runGit(ctx, realRepo, "rev-list", "--count", embeddedCommit+"..HEAD")
	if !ok {
		churn.CommitsBehind = -1
		return churn
	}
	n, err := strconv.Atoi(countStr)
	if err != nil || n < 0 {
		churn.CommitsBehind = -1
		return churn
	}
	churn.CommitsBehind = n
	churn.UpToDate = n == 0
	return churn
}

func isSafeGitRef(ref string) bool {
	if ref == "" || strings.HasPrefix(ref, "-") || strings.ContainsAny(ref, " \t\n\r") {
		return false
	}
	return true
}

func runGit(ctx context.Context, dir string, args ...string) (string, bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	cmdArgs := append([]string{"-C", dir}, args...)
	cmd := exec.CommandContext(ctx, "git", cmdArgs...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", false
	}
	out := strings.TrimSpace(stdout.String())
	if out == "" {
		return "", false
	}
	return out, true
}
