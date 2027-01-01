package synth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/amanmagar/drawctl/pkg/extract"
	"github.com/amanmagar/drawctl/pkg/facts"
	"github.com/amanmagar/drawctl/pkg/geometry"
	"github.com/amanmagar/drawctl/pkg/ir"
	"github.com/amanmagar/drawctl/pkg/layout"
	"github.com/amanmagar/drawctl/pkg/render"
	"github.com/amanmagar/drawctl/pkg/syncer"
)

// MaxRepairTurns is the maximum number of structured error-feedback repair turns
// after the initial completion attempt (3 total Complete calls max).
const MaxRepairTurns = 2

// Options configures headless architecture diagram synthesis, validation, repair, and emission.
type Options struct {
	Source         string
	Ref            string
	OutputPrefix   string
	Types          []string
	Detail         string
	Exclude        []string
	Prune          bool
	Model          string
	Completer      Completer
	ProviderConfig ProviderConfig
	Stderr         io.Writer
}

// Result contains all intermediate and emitted artifacts from Generate.
type Result struct {
	Facts        *facts.RepoFacts
	PrunedFacts  *facts.RepoFacts
	IR           *ir.DiagramIR
	Workbook     *geometry.SolvedWorkbook
	SyncResult   *syncer.Result
	WrittenFiles []string
	Attempts     int
	Repairs      int
}

// Generate extracts repository structural facts, prunes demoted test/mock noise,
// synthesizes and validates drawctl/ir/v1 IR with up to 2 closed-loop repair turns,
// and emits or reconciles both <prefix>.drawio and <prefix>.drawio.svg.
func Generate(ctx context.Context, opts Options) (*Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	types, err := normalizeAndValidateTypes(opts.Types)
	if err != nil {
		return nil, err
	}
	detail, err := normalizeDetail(opts.Detail)
	if err != nil {
		return nil, err
	}

	source := strings.TrimSpace(opts.Source)
	if source == "" {
		source = "."
	}

	// Validate remote URL syntax before checking LLM credentials so malformed
	// remote URLs always fail cleanly with extract.ErrInvalidRemoteURL.
	resolver := extract.DefaultRemoteResolver()
	if resolver != nil && resolver.CanResolve(source) {
		if _, err := resolver.ParseURL(source); err != nil {
			return nil, fmt.Errorf("resolve source %q: %w", source, err)
		}
	}

	completer := opts.Completer
	if completer == nil {
		completer, err = NewCompleter(opts.ProviderConfig)
		if err != nil {
			return nil, err
		}
	}

	rf, err := extract.Extract(ctx, source, extract.ExtractOptions{
		Ref:     strings.TrimSpace(opts.Ref),
		Detail:  detail,
		Exclude: opts.Exclude,
	})
	if err != nil {
		return nil, err
	}

	pruned := rf.PruneDemoted()

	synthOpts := opts
	synthOpts.Types = types
	synthOpts.Detail = detail
	synthOpts.Completer = completer

	doc, wb, attempts, err := synthesizeValidated(ctx, rf, pruned, synthOpts)
	if err != nil {
		return nil, err
	}

	outPrefix := render.NormalizeOutputPrefix(opts.OutputPrefix)
	existingPath := findExistingDiagram(outPrefix)

	res := &Result{
		Facts:       rf,
		PrunedFacts: pruned,
		IR:          doc,
		Workbook:    wb,
		Attempts:    attempts,
		Repairs:     attempts - 1,
	}

	if existingPath != "" {
		syncDoc := filterIRViews(doc, types)
		syncRes, err := syncer.SyncFile(existingPath, syncDoc, syncer.Options{
			Prune:  opts.Prune,
			Repo:   doc.Metadata.Repo,
			Commit: doc.Metadata.Commit,
			Detail: detail,
		})
		if err != nil {
			return nil, fmt.Errorf("sync existing diagram %q: %w", existingPath, err)
		}
		written, err := render.RenderDecodedToPrefix(syncRes.Workbook, outPrefix)
		if err != nil {
			return nil, fmt.Errorf("render synced output: %w", err)
		}
		res.SyncResult = syncRes
		res.WrittenFiles = written
		return res, nil
	}

	written, err := render.RenderToPrefix(wb, outPrefix, render.RenderOptions{
		Repo:   doc.Metadata.Repo,
		Commit: doc.Metadata.Commit,
	})
	if err != nil {
		return nil, fmt.Errorf("render output: %w", err)
	}
	res.WrittenFiles = written
	return res, nil
}

// SynthesizeIR runs LLM synthesis and closed-loop validation/repair against an existing RepoFacts.
// It performs no filesystem extraction or diagram file writes.
func SynthesizeIR(
	ctx context.Context,
	rf *facts.RepoFacts,
	opts Options,
) (*ir.DiagramIR, *geometry.SolvedWorkbook, int, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if rf == nil {
		return nil, nil, 0, errors.New("repo facts must not be nil")
	}
	types, err := normalizeAndValidateTypes(opts.Types)
	if err != nil {
		return nil, nil, 0, err
	}
	detail, err := normalizeDetail(opts.Detail)
	if err != nil {
		return nil, nil, 0, err
	}

	completer := opts.Completer
	if completer == nil {
		completer, err = NewCompleter(opts.ProviderConfig)
		if err != nil {
			return nil, nil, 0, err
		}
	}

	pruned := rf.PruneDemoted()
	synthOpts := opts
	synthOpts.Types = types
	synthOpts.Detail = detail
	synthOpts.Completer = completer

	return synthesizeValidated(ctx, rf, pruned, synthOpts)
}

func synthesizeValidated(
	ctx context.Context,
	rf *facts.RepoFacts,
	pruned *facts.RepoFacts,
	opts Options,
) (*ir.DiagramIR, *geometry.SolvedWorkbook, int, error) {
	model := strings.TrimSpace(opts.Model)
	if model == "" {
		model = strings.TrimSpace(opts.ProviderConfig.Model)
	}

	sysPrompt := buildSystemPrompt(opts.Detail)
	userPrompt, err := buildUserPrompt(pruned, opts.Types, opts.Detail)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("build synthesis prompt: %w", err)
	}

	messages := []Message{
		{Role: "system", Content: sysPrompt},
		{Role: "user", Content: userPrompt},
	}

	var lastDiags string
	for attempt := 0; attempt <= MaxRepairTurns; attempt++ {
		resp, err := opts.Completer.Complete(ctx, CompletionRequest{
			Model:       model,
			Messages:    messages,
			Temperature: 0.1,
		})
		if err != nil {
			return nil, nil, attempt + 1, fmt.Errorf("llm completion (attempt %d/%d): %w", attempt+1, MaxRepairTurns+1, err)
		}

		messages = append(messages, Message{
			Role:    "assistant",
			Content: resp.Content,
		})

		doc, wb, diagText := validateCandidateResponse(resp.Content, rf, opts.Types, opts.Detail)
		if diagText == "" {
			return doc, wb, attempt + 1, nil
		}

		lastDiags = diagText
		if opts.Stderr != nil && attempt < MaxRepairTurns {
			fmt.Fprintf(
				opts.Stderr,
				"repair: attempt %d/%d failed validation; requesting repair turn %d/%d\n",
				attempt+1,
				MaxRepairTurns+1,
				attempt+1,
				MaxRepairTurns,
			)
		}

		if attempt < MaxRepairTurns {
			messages = append(messages, Message{
				Role:    "user",
				Content: buildRepairPrompt(diagText, opts.Types),
			})
		}
	}

	return nil, nil, MaxRepairTurns + 1, fmt.Errorf(
		"%w after %d repair turn(s):\n%s",
		ErrRepairExhausted,
		MaxRepairTurns,
		lastDiags,
	)
}

func validateCandidateResponse(
	raw string,
	rf *facts.RepoFacts,
	requestedTypes []string,
	detail string,
) (*ir.DiagramIR, *geometry.SolvedWorkbook, string) {
	payload := extractJSONPayload(raw)
	doc, err := ir.DecodeJSON(payload)
	if err != nil {
		return nil, nil, fmt.Sprintf("JSON decode error: %v", err)
	}

	stampMetadata(doc, rf)

	var failures []string

	if err := ir.ValidateAgainstFacts(doc, rf, ir.ValidateOptions{Detail: detail}); err != nil {
		failures = append(failures, err.Error())
	}

	missing := missingViewTypes(doc, requestedTypes)
	if len(missing) > 0 {
		failures = append(failures, fmt.Sprintf("missing requested view type(s): %s", strings.Join(missing, ", ")))
	}

	if len(failures) > 0 {
		return nil, nil, strings.Join(failures, "\n")
	}

	wb, err := layout.SolveWorkbook(doc, requestedTypes, layout.Options{Detail: detail})
	if err != nil {
		return nil, nil, fmt.Sprintf("layout/geometry validation error: %v", err)
	}

	return doc, wb, ""
}

func stampMetadata(doc *ir.DiagramIR, rf *facts.RepoFacts) {
	if doc == nil || rf == nil {
		return
	}
	if strings.TrimSpace(doc.Metadata.Repo) == "" {
		doc.Metadata.Repo = rf.Repo
	}
	if strings.TrimSpace(doc.Metadata.Commit) == "" {
		doc.Metadata.Commit = rf.Commit
	}
	if strings.TrimSpace(doc.Metadata.GeneratedAt) == "" {
		doc.Metadata.GeneratedAt = rf.GeneratedAt
	}
	if strings.TrimSpace(doc.Metadata.Title) == "" && rf.Repo != "" {
		doc.Metadata.Title = rf.Repo
	}
}

func missingViewTypes(doc *ir.DiagramIR, requested []string) []string {
	present := make(map[string]bool, len(doc.Views))
	for _, v := range doc.Views {
		present[v.Type] = true
	}
	var missing []string
	for _, req := range requested {
		if !present[req] {
			missing = append(missing, req)
		}
	}
	return missing
}

func extractJSONPayload(raw string) []byte {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if strings.HasPrefix(trimmed, "{") && json.Valid([]byte(trimmed)) {
		return []byte(trimmed)
	}

	// Extract content inside markdown ```json ... ``` or ``` ... ``` fences if present.
	if idx := strings.Index(trimmed, "```"); idx >= 0 {
		afterOpen := trimmed[idx+3:]
		if nl := strings.IndexByte(afterOpen, '\n'); nl >= 0 {
			afterLang := afterOpen[nl+1:]
			if closeIdx := strings.LastIndex(afterLang, "```"); closeIdx >= 0 {
				candidate := strings.TrimSpace(afterLang[:closeIdx])
				if candidate != "" {
					return []byte(candidate)
				}
			}
		}
	}

	// Fallback: slice from first '{' to last '}' if surrounded by prose.
	if !strings.HasPrefix(trimmed, "{") {
		start := strings.IndexByte(trimmed, '{')
		end := strings.LastIndexByte(trimmed, '}')
		if start >= 0 && end > start {
			return []byte(strings.TrimSpace(trimmed[start : end+1]))
		}
	}

	return []byte(trimmed)
}

func buildSystemPrompt(detail string) string {
	nodeCap := ir.DefaultMaxPrimaryNodes
	if detail == "full" {
		nodeCap = ir.DefaultFullDeploymentNodes
	}
	return fmt.Sprintf(`You are an expert systems architect generating strict drawctl/ir/v1 JSON from deterministic repository RepoFacts.
Output ONLY a single valid JSON object conforming to schema "drawctl/ir/v1" (no markdown prose).

Contract rules:
1. Top-level fields:
   - "schema": "drawctl/ir/v1"
   - "metadata": {"title": "...", "repo": "...", "commit": "..."}
   - "views": non-empty array containing one view per requested type.
2. Each view has:
   - "type": "context" | "containers" | "sequence" | "deployment"
   - "title": descriptive title
   - "nodes": array of nodes
   - "edges": array of edges (used for context, containers, deployment)
   - "steps": array of ordered steps (used for sequence views)
3. Each node has:
   - "id": unique lowercase slug matching ^[a-z][a-z0-9_-]*$ (NEVER "0" or "1")
   - "label": concise component name (non-empty)
   - "sublabel": optional tech/protocol summary
   - "role": semantic role (external, client, gateway, ingress, service, control, controller, worker, proxy, queue, broker, store, database, cache, secret_store, observer, container, vpc, subnet, cluster, namespace)
   - "icon": optional cloud/IaC stencil ID (e.g. "aws_eks_cluster", "aws_vpc", "aws:public_subnet", "aws:private_subnet", "aws_security_group", "aws_iam_role", "aws_kms_key", "aws_sqs_queue", "aws_rds_cluster", "azurerm_kubernetes_cluster", "google_container_cluster", "k8s:pod", "cloudflare_tunnel", "terraform") for pure cloud reference icons on IaC diagrams
   - "plane": "external" | "edge" | "control" | "data" | "state" | "observability"
   - "parent": optional parent container node id in the same view (no cycles)
   - "network_zone": optional zone (e.g. "public", "private", "vpc", "cluster")
   - "provenance": REQUIRED non-empty array of exact repo-relative POSIX paths copied from RepoFacts (e.g. files, packages, workloads, terraform resources). NEVER invent paths or use absolute paths. Only nodes with plane="external" or role="external" may omit provenance.
4. Each edge has:
   - "id": unique id (not "0", not "1", not colliding with any node id)
   - "source", "target": existing node ids in the same view
   - "label", "protocol": concise description
   - "kind": "data" | "control" | "async" | "config" | "observe" | "sync" | "return"
5. Each sequence step has:
   - "order": 1-based integer
   - "phase": optional phase label
   - "from", "to": existing node ids in the same view
   - "label", "protocol": concise message
   - "kind": "sync" | "async" | "return" | "data" | "control" | "config" | "observe"
6. Architectural quality & readability caps:
   - Separate Edge, Control Plane, Data Plane, State, and Observability clearly.
   - Keep context/containers <= %d primary nodes (deployment <= %d primary nodes when detail=full), sequence <= %d lifelines and <= %d steps.`,
		ir.DefaultMaxPrimaryNodes,
		nodeCap,
		ir.DefaultMaxLifelines,
		ir.DefaultMaxSteps,
	)
}

const maxRawFactsPromptBytes = 80_000

func buildUserPrompt(pruned *facts.RepoFacts, types []string, detail string) (string, error) {
	factsJSON, err := json.Marshal(pruned)
	if err != nil {
		return "", err
	}
	note := ""
	if len(factsJSON) > maxRawFactsPromptBytes {
		compact := compactFactsForPrompt(pruned, detail)
		compactJSON, err := json.Marshal(compact)
		if err != nil {
			return "", err
		}
		factsJSON = compactJSON
		note = "\nNote: Large file/package arrays were summarized to the top architectural components; every path listed below is an exact valid provenance path."
	}
	return fmt.Sprintf(
		"Generate a drawctl/ir/v1 JSON document with views for types=%s (detail=%s).\nUse ONLY exact repo-relative provenance paths present in the RepoFacts below.%s\n\nRepoFacts:\n%s",
		strings.Join(types, ","),
		detail,
		note,
		string(factsJSON),
	), nil
}

func compactFactsForPrompt(rf *facts.RepoFacts, detail string) *facts.RepoFacts {
	if rf == nil {
		return nil
	}

	out := &facts.RepoFacts{
		Schema:      rf.Schema,
		Repo:        rf.Repo,
		Commit:      rf.Commit,
		GeneratedAt: rf.GeneratedAt,
		Summary:     rf.Summary,
		Languages:   slices.Clone(rf.Languages),
		Modules:     capSlice(rf.Modules, 60),
		Entrypoints: capSlice(rf.Entrypoints, 60),
		Services:    capSlice(rf.Services, 80),
		Interfaces:  capSlice(rf.Interfaces, 60),
		Listeners:   capSlice(rf.Listeners, 60),
		Dialers:     capSlice(rf.Dialers, 60),
		Workloads:   capSlice(rf.Workloads, 60),
		Secrets:     capSlice(rf.Secrets, 60),
	}

	bindCap := 60
	if detail == "full" {
		bindCap = 120
	}
	out.Bindings = capSlice(rf.Bindings, bindCap)

	// Score packages by architectural importance: entrypoint/listener/dialer presence + graph degree.
	weight := make(map[string]int, len(rf.Packages))
	markHigh := func(p string) {
		if p != "" {
			weight[p] += 100
		}
	}
	for _, ep := range rf.Entrypoints {
		markHigh(ep.Path)
		markHigh(filepath.ToSlash(filepath.Dir(ep.Path)))
	}
	for _, l := range rf.Listeners {
		markHigh(l.Component)
		markHigh(l.Path)
		markHigh(filepath.ToSlash(filepath.Dir(l.Path)))
	}
	for _, d := range rf.Dialers {
		markHigh(d.Component)
		markHigh(d.Path)
		markHigh(filepath.ToSlash(filepath.Dir(d.Path)))
	}
	for _, dep := range rf.Dependencies {
		weight[dep.From]++
		weight[dep.To]++
	}

	pkgs := slices.Clone(rf.Packages)
	sort.SliceStable(pkgs, func(i, j int) bool {
		wi := weight[pkgs[i].Path]
		if wImp := weight[pkgs[i].ImportPath]; wImp > wi {
			wi = wImp
		}
		wj := weight[pkgs[j].Path]
		if wImp := weight[pkgs[j].ImportPath]; wImp > wj {
			wj = wImp
		}
		if wi != wj {
			return wi > wj
		}
		return pkgs[i].Path < pkgs[j].Path
	})
	const maxPkgs = 80
	if len(pkgs) > maxPkgs {
		pkgs = pkgs[:maxPkgs]
	}

	retainedPkgKeys := make(map[string]bool, len(pkgs)*2)
	trimmedPkgs := make([]facts.PackageFact, 0, len(pkgs))
	for _, p := range pkgs {
		cp := p
		if len(cp.Exports) > 8 {
			cp.Exports = slices.Clone(cp.Exports[:8])
		} else {
			cp.Exports = slices.Clone(cp.Exports)
		}
		trimmedPkgs = append(trimmedPkgs, cp)
		if cp.Path != "" {
			retainedPkgKeys[cp.Path] = true
		}
		if cp.ImportPath != "" {
			retainedPkgKeys[cp.ImportPath] = true
		}
	}
	out.Packages = trimmedPkgs

	deps := make([]facts.DependencyEdge, 0, min(len(rf.Dependencies), 120))
	for _, d := range rf.Dependencies {
		if retainedPkgKeys[d.From] || retainedPkgKeys[d.To] {
			deps = append(deps, d)
			if len(deps) >= 120 {
				break
			}
		}
	}
	out.Dependencies = deps

	if rf.Terraform != nil {
		resCap := 80
		if detail == "full" {
			resCap = 160
		}
		out.Terraform = &facts.TerraformFacts{
			Providers: slices.Clone(rf.Terraform.Providers),
			Modules:   capSlice(rf.Terraform.Modules, 60),
			Resources: capSlice(rf.Terraform.Resources, resCap),
			Variables: capSlice(rf.Terraform.Variables, 80),
			Outputs:   capSlice(rf.Terraform.Outputs, 60),
		}
	}

	// Retain top-level/manifest files useful for grounding provenance without blowing up tokens.
	files := make([]string, 0, min(len(rf.Files), 120))
	for _, f := range rf.Files {
		if isPromptPriorityFile(f) {
			files = append(files, f)
			if len(files) >= 120 {
				break
			}
		}
	}
	out.Files = files
	return out
}

func isPromptPriorityFile(path string) bool {
	if !strings.Contains(path, "/") {
		return true
	}
	lower := strings.ToLower(path)
	base := lower[strings.LastIndex(lower, "/")+1:]
	if strings.HasPrefix(base, "dockerfile") || strings.HasPrefix(base, "docker-compose") {
		return true
	}
	if strings.HasSuffix(lower, ".tf") || strings.HasPrefix(lower, "cmd/") {
		return true
	}
	return false
}

func capSlice[T any](in []T, limit int) []T {
	if len(in) == 0 {
		return nil
	}
	if len(in) > limit {
		return slices.Clone(in[:limit])
	}
	return slices.Clone(in)
}

func buildRepairPrompt(diagText string, types []string) string {
	return fmt.Sprintf(
		"Your previous drawctl/ir/v1 JSON failed validation with the following exact diagnostics:\n\n%s\n\nFix ALL diagnostics (including schema, missing views %s, provenance paths from RepoFacts, and layout/geometry constraints) and return the complete corrected drawctl/ir/v1 JSON object only.",
		diagText,
		strings.Join(types, ","),
	)
}

func normalizeAndValidateTypes(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return []string{ir.ViewContainers}, nil
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		vt := strings.ToLower(strings.TrimSpace(item))
		if vt == "" {
			continue
		}
		switch vt {
		case ir.ViewContext, ir.ViewContainers, ir.ViewSequence, ir.ViewDeployment:
		default:
			return nil, fmt.Errorf("unsupported diagram type %q (allowed: context, containers, sequence, deployment)", item)
		}
		if !seen[vt] {
			seen[vt] = true
			out = append(out, vt)
		}
	}
	if len(out) == 0 {
		return []string{ir.ViewContainers}, nil
	}
	return out, nil
}

func normalizeDetail(raw string) (string, error) {
	d := strings.ToLower(strings.TrimSpace(raw))
	if d == "" {
		return "compact", nil
	}
	if d != "compact" && d != "full" {
		return "", fmt.Errorf("invalid detail %q (allowed: compact, full)", raw)
	}
	return d, nil
}

func findExistingDiagram(normPrefix string) string {
	for _, suffix := range []string{".drawio", ".drawio.svg"} {
		candidate := normPrefix + suffix
		info, err := os.Stat(candidate)
		if err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

func filterIRViews(doc *ir.DiagramIR, selectedTypes []string) *ir.DiagramIR {
	if doc == nil {
		return nil
	}
	if len(selectedTypes) == 0 {
		return doc
	}
	byType := make(map[string][]ir.View, len(doc.Views))
	for _, v := range doc.Views {
		byType[v.Type] = append(byType[v.Type], v)
	}
	views := make([]ir.View, 0, len(selectedTypes))
	for _, t := range selectedTypes {
		views = append(views, byType[t]...)
	}
	return &ir.DiagramIR{
		Schema:   doc.Schema,
		Metadata: doc.Metadata,
		Views:    slices.Clone(views),
	}
}
