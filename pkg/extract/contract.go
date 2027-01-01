package extract

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/amanmagar/drawctl/pkg/config"
	"github.com/amanmagar/drawctl/pkg/facts"
)

// FileEntry describes a single non-blocked file or directory discovered in a repository.
type FileEntry struct {
	RelPath string
	Name    string
	Ext     string
	Size    int64
	IsDir   bool
}

// ScanContext provides repository files, safe file access, and the shared RepoFacts accumulator.
type ScanContext struct {
	RootDir    string
	Files      []FileEntry
	Config     config.ExtractConfig
	Facts      *facts.RepoFacts
	ReadFile   func(relPath string) ([]byte, error)
	DemotePath func(relPath string) bool
}

// Scanner extracts language- or manifest-specific structural facts into ScanContext.Facts.
type Scanner interface {
	Name() string
	Scan(ctx context.Context, sc *ScanContext) error
}

// ResolvedSource holds a resolved local workspace directory and repository metadata.
type ResolvedSource struct {
	LocalDir  string
	RepoName  string
	CommitSHA string
	Cleanup   func()
}

// SourceResolver resolves local paths or remote repository URLs into a ResolvedSource.
type SourceResolver interface {
	CanResolve(source string) bool
	Resolve(ctx context.Context, source, ref string) (ResolvedSource, error)
}

// ExtractOptions configures fact extraction from a local path or remote repository URL.
type ExtractOptions struct {
	Ref     string
	Detail  string
	Exclude []string
	Now     string
}

// OrchestratorFunc executes the full extraction pipeline.
type OrchestratorFunc func(ctx context.Context, source string, opts ExtractOptions) (*facts.RepoFacts, error)

var (
	registryMu   sync.RWMutex
	scanners     []Scanner
	resolvers    []SourceResolver
	orchestrator OrchestratorFunc
)

// RegisterScanner registers a Scanner implementation into the global extractor registry.
func RegisterScanner(s Scanner) {
	if s == nil {
		return
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	scanners = append(scanners, s)
}

// RegisteredScanners returns a snapshot slice of registered Scanners.
func RegisteredScanners() []Scanner {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return slices.Clone(scanners)
}

// RegisterResolver registers a SourceResolver implementation.
func RegisterResolver(r SourceResolver) {
	if r == nil {
		return
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	resolvers = append(resolvers, r)
}

// RegisteredResolvers returns a snapshot slice of registered SourceResolvers.
func RegisteredResolvers() []SourceResolver {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return slices.Clone(resolvers)
}

// RegisterOrchestrator installs the extraction orchestrator implementation.
func RegisterOrchestrator(fn OrchestratorFunc) {
	registryMu.Lock()
	defer registryMu.Unlock()
	orchestrator = fn
}

// Extract resolves source and runs registered scanners to produce deterministic RepoFacts.
func Extract(ctx context.Context, source string, opts ExtractOptions) (*facts.RepoFacts, error) {
	registryMu.RLock()
	fn := orchestrator
	registryMu.RUnlock()
	if fn == nil {
		return nil, errors.New("extract orchestrator is not registered")
	}
	return fn(ctx, source, opts)
}
