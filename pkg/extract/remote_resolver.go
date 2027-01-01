package extract

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/amanmagar/drawctl/pkg/facts"
)

const (
	defaultGitBinary       = "git"
	defaultArchiveMaxBytes = 256 * 1024 * 1024 // 256 MiB decompressed archive cap
	defaultHTTPTimeout     = 60 * time.Second
)

// ErrInvalidRemoteURL indicates an unsupported or malformed remote repository URL or ref.
// CLI commands calling extract.Extract should map errors matching ErrInvalidRemoteURL
// (via errors.Is) to exit code 2 (UsageError).
var ErrInvalidRemoteURL = errors.New("invalid remote repository URL")

// RemoteTarget represents a validated and canonicalized GitHub or GitLab repository URL.
type RemoteTarget struct {
	Scheme        string
	Host          string
	CanonicalRepo string // e.g. "github.com/owner/repo" or "gitlab.com/group/subgroup/repo"
	RepoPath      string // e.g. "owner/repo" or "group/subgroup/repo"
	URLRef        string // optional ref parsed from /tree/<ref> or /-/tree/<ref>
	CloneURL      string // canonical clone URL without /tree/<ref>
}

// RemoteResolverOptions configures RemoteResolver validation and transport behavior.
type RemoteResolverOptions struct {
	// AllowedHosts restricts accepted hosts (defaults to github.com and gitlab.com).
	AllowedHosts []string
	// AllowInsecureHTTP permits http:// URLs (false by default; intended for offline tests).
	AllowInsecureHTTP bool
	// HostRewrite maps canonical hostnames (e.g., "github.com") to alternate base URLs
	// (e.g., "http://127.0.0.1:12345" or "file:///path/to/bare/repos") for offline testing.
	HostRewrite map[string]string
	// RewriteFetchURL optionally overrides the git fetch URL and/or HTTP archive fallback URL.
	RewriteFetchURL func(target RemoteTarget, ref string) (gitURL string, archiveURL string, err error)
	// EnableArchiveFallback enables HTTP .tar.gz archive fallback if git fetch fails.
	EnableArchiveFallback bool
	// HTTPClient is used for HTTP archive fallback (defaults to a 60s-timeout client).
	HTTPClient *http.Client
	// GitBinary overrides the git executable name/path (defaults to "git").
	GitBinary string
	// DisableGit skips git and resolves via ArchiveURL directly (for testing archive fallback).
	DisableGit bool
}

// RemoteResolver resolves public GitHub and GitLab repository URLs into ephemeral
// local workspaces with shallow git fetching and guaranteed cleanup.
type RemoteResolver struct {
	mu   sync.RWMutex
	opts RemoteResolverOptions
}

var defaultRemoteResolver = NewRemoteResolver(RemoteResolverOptions{})

func init() {
	RegisterResolver(defaultRemoteResolver)
}

// DefaultRemoteResolver returns the package-level RemoteResolver registered during init.
func DefaultRemoteResolver() *RemoteResolver {
	return defaultRemoteResolver
}

// NewRemoteResolver constructs a RemoteResolver with a defensive copy of opts.
func NewRemoteResolver(opts RemoteResolverOptions) *RemoteResolver {
	return &RemoteResolver{
		opts: cloneRemoteResolverOptions(opts),
	}
}

// Options returns a defensive copy of the resolver's configuration.
func (r *RemoteResolver) Options() RemoteResolverOptions {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return cloneRemoteResolverOptions(r.opts)
}

// SetOptions replaces the resolver's configuration under a write lock.
func (r *RemoteResolver) SetOptions(opts RemoteResolverOptions) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.opts = cloneRemoteResolverOptions(opts)
}

func cloneRemoteResolverOptions(opts RemoteResolverOptions) RemoteResolverOptions {
	out := opts
	if opts.AllowedHosts != nil {
		out.AllowedHosts = slices.Clone(opts.AllowedHosts)
	}
	if opts.HostRewrite != nil {
		m := make(map[string]string, len(opts.HostRewrite))
		for k, v := range opts.HostRewrite {
			m[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
		}
		out.HostRewrite = m
	}
	return out
}

// CanResolve returns true for remote URL-like repository references (http/https/ssh/git/file/ftp/git@)
// so both valid GitHub/GitLab URLs and unsupported/malformed remote URLs are routed through Resolve
// and rejected cleanly with ErrInvalidRemoteURL rather than falling back to os.Stat.
func (r *RemoteResolver) CanResolve(source string) bool {
	trimmed := strings.TrimSpace(source)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	return strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "ssh://") ||
		strings.HasPrefix(lower, "git://") ||
		strings.HasPrefix(lower, "file://") ||
		strings.HasPrefix(lower, "ftp://") ||
		strings.HasPrefix(lower, "git@")
}

// ParseURL validates source against the resolver's host/scheme rules and returns
// its canonical RemoteTarget.
func (r *RemoteResolver) ParseURL(source string) (RemoteTarget, error) {
	return ParseRemoteURL(source, r.Options())
}

// ParseRemoteURL validates rawURL according to opts and returns a canonical RemoteTarget.
func ParseRemoteURL(rawURL string, opts RemoteResolverOptions) (RemoteTarget, error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return RemoteTarget{}, fmt.Errorf("%w: empty URL", ErrInvalidRemoteURL)
	}
	if strings.ContainsAny(trimmed, "\x00\r\n\t ") {
		return RemoteTarget{}, fmt.Errorf("%w: URL contains forbidden control or whitespace characters", ErrInvalidRemoteURL)
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "git@") {
		return RemoteTarget{}, fmt.Errorf("%w: SSH remotes are unsupported; use public HTTPS GitHub or GitLab URLs", ErrInvalidRemoteURL)
	}

	u, err := url.Parse(trimmed)
	if err != nil {
		return RemoteTarget{}, fmt.Errorf("%w: %v", ErrInvalidRemoteURL, err)
	}

	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https":
	case "http":
		if !opts.AllowInsecureHTTP {
			return RemoteTarget{}, fmt.Errorf("%w: insecure http:// URLs are unsupported; use https://", ErrInvalidRemoteURL)
		}
	default:
		return RemoteTarget{}, fmt.Errorf("%w: unsupported URL scheme %q (expected https)", ErrInvalidRemoteURL, u.Scheme)
	}

	if u.User != nil {
		return RemoteTarget{}, fmt.Errorf("%w: embedded credentials in URL are forbidden", ErrInvalidRemoteURL)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return RemoteTarget{}, fmt.Errorf("%w: URL query parameters and fragments are not supported", ErrInvalidRemoteURL)
	}
	if u.Host == "" {
		return RemoteTarget{}, fmt.Errorf("%w: missing host", ErrInvalidRemoteURL)
	}

	allowed := opts.AllowedHosts
	if len(allowed) == 0 {
		allowed = []string{"github.com", "gitlab.com", "registry.terraform.io", "registry.opentofu.org"}
	}
	host := strings.ToLower(u.Hostname())
	hostWithPort := strings.ToLower(u.Host)
	hostAllowed := false
	for _, h := range allowed {
		cand := strings.ToLower(strings.TrimSpace(h))
		if cand == "" {
			continue
		}
		if strings.Contains(cand, ":") {
			if hostWithPort == cand {
				hostAllowed = true
				break
			}
		} else if host == cand && u.Port() == "" {
			hostAllowed = true
			break
		}
	}
	if !hostAllowed {
		return RemoteTarget{}, fmt.Errorf("%w: unsupported host %q (supported: github.com, gitlab.com)", ErrInvalidRemoteURL, u.Host)
	}

	rawEscaped := u.EscapedPath()
	lowerEscaped := strings.ToLower(rawEscaped)
	if strings.Contains(u.Path, "\\") ||
		strings.Contains(lowerEscaped, "%2e") ||
		strings.Contains(lowerEscaped, "%5c") ||
		strings.Contains(lowerEscaped, "%00") {
		return RemoteTarget{}, fmt.Errorf("%w: path contains forbidden escape or traversal sequence", ErrInvalidRemoteURL)
	}

	trimmedPath := strings.Trim(u.Path, "/")
	if trimmedPath == "" {
		return RemoteTarget{}, fmt.Errorf("%w: missing repository owner and name", ErrInvalidRemoteURL)
	}

	segs := strings.Split(trimmedPath, "/")
	for _, seg := range segs {
		if err := validatePathSegment(seg); err != nil {
			return RemoteTarget{}, fmt.Errorf("%w: %v", ErrInvalidRemoteURL, err)
		}
	}

	if isTerraformRegistryHost(host) {
		if len(segs) != 4 && len(segs) != 5 {
			return RemoteTarget{}, fmt.Errorf("%w: Terraform Registry URL must be /modules/<namespace>/<name>/<provider>[/<version|latest>]", ErrInvalidRemoteURL)
		}
		if segs[0] != "modules" {
			return RemoteTarget{}, fmt.Errorf("%w: Terraform Registry URL must start with /modules/", ErrInvalidRemoteURL)
		}
		namespace, name, provider := segs[1], segs[2], segs[3]
		ver := ""
		if len(segs) == 5 && !strings.EqualFold(segs[4], "latest") {
			ver = segs[4]
			if err := validateRef(ver); err != nil {
				return RemoteTarget{}, fmt.Errorf("%w: invalid module version in URL: %v", ErrInvalidRemoteURL, err)
			}
		}
		canonicalHost := hostWithPort
		if u.Port() == "" {
			canonicalHost = host
		}
		repoPath := "modules/" + namespace + "/" + name + "/" + provider
		return RemoteTarget{
			Scheme:        scheme,
			Host:          canonicalHost,
			CanonicalRepo: canonicalHost + "/" + repoPath,
			RepoPath:      repoPath,
			URLRef:        ver,
			CloneURL:      "https://github.com/" + namespace + "/terraform-" + provider + "-" + name + ".git",
		}, nil
	}

	repoSegs, urlRef, err := splitRepoAndRef(host, segs)
	if err != nil {
		return RemoteTarget{}, err
	}

	if urlRef != "" {
		if err := validateRef(urlRef); err != nil {
			return RemoteTarget{}, fmt.Errorf("%w: invalid ref in URL: %v", ErrInvalidRemoteURL, err)
		}
	}

	repoPath := strings.Join(repoSegs, "/")
	canonicalHost := hostWithPort
	if u.Port() == "" {
		canonicalHost = host
	}
	canonicalRepo := canonicalHost + "/" + repoPath
	cloneURL := scheme + "://" + u.Host + "/" + repoPath + ".git"

	return RemoteTarget{
		Scheme:        scheme,
		Host:          canonicalHost,
		CanonicalRepo: canonicalRepo,
		RepoPath:      repoPath,
		URLRef:        urlRef,
		CloneURL:      cloneURL,
	}, nil
}

func isTerraformRegistryHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "registry.terraform.io" || h == "registry.opentofu.org"
}

func resolveTerraformRegistryTarget(ctx context.Context, target RemoteTarget, explicitRef string, opts RemoteResolverOptions) (RemoteTarget, string, error) {
	// Parse modules/<namespace>/<name>/<provider>
	segs := strings.Split(strings.Trim(target.RepoPath, "/"), "/")
	if len(segs) != 4 || segs[0] != "modules" {
		return RemoteTarget{}, "", fmt.Errorf("%w: invalid Terraform Registry module path %q", ErrInvalidRemoteURL, target.RepoPath)
	}
	namespace, name, provider := segs[1], segs[2], segs[3]

	apiBase := target.Scheme + "://" + target.Host
	if base, ok := opts.HostRewrite[strings.ToLower(target.Host)]; ok && base != "" {
		apiBase = strings.TrimRight(base, "/")
	}
	endpoint := apiBase + "/v1/" + target.RepoPath
	if target.URLRef != "" {
		endpoint += "/" + url.PathEscape(target.URLRef)
	}

	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}

	var meta struct {
		Source  string `json:"source"`
		Tag     string `json:"tag"`
		Version string `json:"version"`
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err == nil {
		resp, doErr := httpClient.Do(req)
		if doErr == nil {
			defer resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&meta)
			}
		}
	}

	upstreamParseOpts := opts
	if len(upstreamParseOpts.AllowedHosts) == 0 {
		upstreamParseOpts.AllowedHosts = []string{"github.com", "gitlab.com"}
	} else {
		hosts := slices.Clone(upstreamParseOpts.AllowedHosts)
		for _, h := range []string{"github.com", "gitlab.com"} {
			if !slices.Contains(hosts, h) {
				hosts = append(hosts, h)
			}
		}
		upstreamParseOpts.AllowedHosts = hosts
	}

	var upstreamSource string
	if s := strings.TrimSpace(meta.Source); s != "" {
		s = strings.TrimPrefix(s, "git::")
		s = strings.TrimRight(s, "/")
		s = strings.TrimSuffix(s, ".git")
		upstreamSource = s
	} else {
		upstreamSource = fmt.Sprintf("https://github.com/%s/terraform-%s-%s", namespace, provider, name)
	}

	upstreamTarget, err := ParseRemoteURL(upstreamSource, upstreamParseOpts)
	if err != nil {
		fallbackURL := fmt.Sprintf("https://github.com/%s/terraform-%s-%s", namespace, provider, name)
		upstreamTarget, err = ParseRemoteURL(fallbackURL, upstreamParseOpts)
		if err != nil {
			return RemoteTarget{}, "", fmt.Errorf("resolve upstream repository for %s: %w", target.CanonicalRepo, err)
		}
	}

	upstreamRef := ""
	switch {
	case explicitRef != "":
		upstreamRef = explicitRef
	case target.URLRef != "":
		if tag := strings.TrimSpace(meta.Tag); tag != "" && validateRef(tag) == nil {
			upstreamRef = tag
		} else {
			upstreamRef = target.URLRef
		}
	}

	return upstreamTarget, upstreamRef, nil
}

func toggleVPrefix(ref string) string {
	if ref == "" {
		return ""
	}
	if strings.HasPrefix(ref, "v") {
		return strings.TrimPrefix(ref, "v")
	}
	return "v" + ref
}

func validatePathSegment(seg string) error {
	if seg == "" {
		return errors.New("empty path segment")
	}
	if seg == "." || seg == ".." {
		return errors.New("path traversal segment is forbidden")
	}
	if strings.ContainsAny(seg, "\x00\r\n\t\\") {
		return errors.New("forbidden character in path segment")
	}
	return nil
}

func splitRepoAndRef(host string, segs []string) ([]string, string, error) {
	isGitLab := host == "gitlab.com" || strings.Contains(host, "gitlab")

	if isGitLab {
		dashIdx := slices.Index(segs, "-")
		if dashIdx >= 0 {
			if dashIdx < 2 {
				return nil, "", fmt.Errorf("%w: GitLab URL requires <group>/<repo> before /-/", ErrInvalidRemoteURL)
			}
			if dashIdx+2 >= len(segs) || segs[dashIdx+1] != "tree" {
				return nil, "", fmt.Errorf("%w: unsupported GitLab subpath (expected /-/tree/<ref>)", ErrInvalidRemoteURL)
			}
			if strings.HasSuffix(segs[dashIdx-1], ".git") {
				return nil, "", fmt.Errorf("%w: unexpected .git before /-/tree/", ErrInvalidRemoteURL)
			}
			repoSegs := slices.Clone(segs[:dashIdx])
			urlRef := strings.Join(segs[dashIdx+2:], "/")
			return repoSegs, urlRef, nil
		}

		if len(segs) < 2 {
			return nil, "", fmt.Errorf("%w: GitLab URL requires at least <group>/<repo>", ErrInvalidRemoteURL)
		}
		repoSegs := slices.Clone(segs)
		repoSegs[len(repoSegs)-1] = strings.TrimSuffix(repoSegs[len(repoSegs)-1], ".git")
		if repoSegs[len(repoSegs)-1] == "" {
			return nil, "", fmt.Errorf("%w: missing repository name", ErrInvalidRemoteURL)
		}
		return repoSegs, "", nil
	}

	// GitHub (and generic 2-segment <owner>/<repo>[.git][/tree/<ref>])
	if len(segs) < 2 {
		return nil, "", fmt.Errorf("%w: URL requires <owner>/<repo>", ErrInvalidRemoteURL)
	}
	owner := segs[0]
	repo := segs[1]
	if len(segs) == 2 {
		repo = strings.TrimSuffix(repo, ".git")
		if repo == "" {
			return nil, "", fmt.Errorf("%w: missing repository name", ErrInvalidRemoteURL)
		}
		return []string{owner, repo}, "", nil
	}

	if len(segs) >= 4 && segs[2] == "tree" && !strings.HasSuffix(repo, ".git") {
		urlRef := strings.Join(segs[3:], "/")
		return []string{owner, repo}, urlRef, nil
	}

	return nil, "", fmt.Errorf("%w: unsupported repository subpath (expected <owner>/<repo>[.git][/tree/<ref>])", ErrInvalidRemoteURL)
}

func validateRef(ref string) error {
	if ref == "" {
		return nil
	}
	if strings.HasPrefix(ref, "-") {
		return errors.New("ref must not start with '-'")
	}
	if strings.ContainsAny(ref, "\x00\r\n\t \\") {
		return errors.New("ref contains forbidden characters")
	}
	if strings.Contains(ref, "..") || strings.Contains(ref, "@{") || strings.HasPrefix(ref, "/") || strings.HasSuffix(ref, "/") || strings.Contains(ref, "//") {
		return errors.New("ref contains invalid path or revision syntax")
	}
	return nil
}

// Resolve validates source, fetches the repository into an ephemeral temp workspace
// (at ref if provided, or the URL's /tree/<ref>, or default HEAD), stamps RepoName and
// CommitSHA, and returns a ResolvedSource whose Cleanup removes the temp workspace.
// On any error, Resolve removes the temp workspace before returning.
func (r *RemoteResolver) Resolve(ctx context.Context, source, ref string) (ResolvedSource, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	opts := r.Options()
	target, err := ParseRemoteURL(source, opts)
	if err != nil {
		return ResolvedSource{}, err
	}

	effectiveRef := strings.TrimSpace(ref)
	isRegistry := isTerraformRegistryHost(target.Host)
	if isRegistry {
		upstreamTarget, upstreamRef, regErr := resolveTerraformRegistryTarget(ctx, target, effectiveRef, opts)
		if regErr != nil {
			return ResolvedSource{}, regErr
		}
		target = upstreamTarget
		effectiveRef = upstreamRef
	} else if effectiveRef == "" {
		effectiveRef = target.URLRef
	}
	if err := validateRef(effectiveRef); err != nil {
		return ResolvedSource{}, fmt.Errorf("%w: invalid --ref %q: %v", ErrInvalidRemoteURL, effectiveRef, err)
	}

	gitURL, archiveURL, err := resolveTransportURLs(target, effectiveRef, opts)
	if err != nil {
		return ResolvedSource{}, err
	}

	tmpDir, err := os.MkdirTemp("", "drawctl-remote-*")
	if err != nil {
		return ResolvedSource{}, fmt.Errorf("create temp workspace: %w", err)
	}

	var cleanupOnce sync.Once
	cleanup := func() {
		cleanupOnce.Do(func() {
			_ = os.RemoveAll(tmpDir)
		})
	}

	// Ensure tmpDir is always cleaned up on failure even if a caller does not invoke Cleanup.
	success := false
	defer func() {
		if !success {
			cleanup()
		}
	}()

	var commitSHA string
	var gitErr error
	if !opts.DisableGit {
		commitSHA, gitErr = r.fetchWithGit(ctx, tmpDir, gitURL, effectiveRef, opts.GitBinary)
		if gitErr != nil && isRegistry && effectiveRef != "" && ctx.Err() == nil {
			altRef := toggleVPrefix(effectiveRef)
			if altRef != "" && resetTempDir(tmpDir) == nil {
				if altSHA, altErr := r.fetchWithGit(ctx, tmpDir, gitURL, altRef, opts.GitBinary); altErr == nil {
					commitSHA = altSHA
					gitErr = nil
				}
			}
		}
		if gitErr == nil {
			success = true
			return ResolvedSource{
				LocalDir:  tmpDir,
				RepoName:  target.CanonicalRepo,
				CommitSHA: commitSHA,
				Cleanup:   cleanup,
			}, nil
		}
		if ctx.Err() != nil {
			return ResolvedSource{}, fmt.Errorf("fetch cancelled: %w", ctx.Err())
		}
	}

	if archiveURL != "" {
		// Re-create a clean workspace directory before archive extraction in case partial git state exists.
		if err := resetTempDir(tmpDir); err != nil {
			return ResolvedSource{}, err
		}
		repoBase := path.Base(target.RepoPath)
		archiveSHA, archErr := fetchAndExtractArchive(ctx, opts.HTTPClient, archiveURL, tmpDir, repoBase, effectiveRef)
		if archErr == nil {
			success = true
			return ResolvedSource{
				LocalDir:  tmpDir,
				RepoName:  target.CanonicalRepo,
				CommitSHA: archiveSHA,
				Cleanup:   cleanup,
			}, nil
		}
		if gitErr != nil {
			return ResolvedSource{}, fmt.Errorf("git fetch failed (%v); archive fallback failed: %w", gitErr, archErr)
		}
		return ResolvedSource{}, archErr
	}

	if gitErr != nil {
		return ResolvedSource{}, gitErr
	}
	return ResolvedSource{}, errors.New("no transport available to resolve remote repository")
}

func resolveTransportURLs(target RemoteTarget, ref string, opts RemoteResolverOptions) (gitURL string, archiveURL string, err error) {
	if opts.RewriteFetchURL != nil {
		g, a, rewriteErr := opts.RewriteFetchURL(target, ref)
		if rewriteErr != nil {
			return "", "", fmt.Errorf("rewrite fetch URL for %s: %w", target.CanonicalRepo, rewriteErr)
		}
		return g, a, nil
	}

	gitURL = target.CloneURL
	archiveBase := target.Scheme + "://" + target.Host
	if base, ok := opts.HostRewrite[strings.ToLower(target.Host)]; ok && base != "" {
		trimmedBase := strings.TrimRight(base, "/")
		if strings.HasPrefix(strings.ToLower(trimmedBase), "file://") {
			gitURL = trimmedBase + "/" + target.RepoPath + ".git"
			return gitURL, "", nil
		}
		gitURL = trimmedBase + "/" + target.RepoPath + ".git"
		archiveBase = trimmedBase
	}

	if opts.EnableArchiveFallback {
		archiveRef := ref
		if archiveRef == "" {
			archiveRef = "HEAD"
		}
		isGitLab := target.Host == "gitlab.com" || strings.Contains(target.Host, "gitlab")
		if isGitLab {
			repoName := path.Base(target.RepoPath)
			archiveURL = fmt.Sprintf("%s/%s/-/archive/%s/%s-%s.tar.gz", archiveBase, target.RepoPath, url.PathEscape(archiveRef), repoName, url.PathEscape(archiveRef))
		} else {
			archiveURL = fmt.Sprintf("%s/%s/archive/%s.tar.gz", archiveBase, target.RepoPath, url.PathEscape(archiveRef))
		}
	}

	return gitURL, archiveURL, nil
}

func (r *RemoteResolver) fetchWithGit(ctx context.Context, tmpDir, gitURL, ref, gitBin string) (string, error) {
	if strings.TrimSpace(gitBin) == "" {
		gitBin = defaultGitBinary
	}

	if err := runGitCmd(ctx, gitBin, tmpDir, "init"); err != nil {
		return "", fmt.Errorf("git init: %w", err)
	}
	if err := runGitCmd(ctx, gitBin, tmpDir, "remote", "add", "origin", gitURL); err != nil {
		return "", fmt.Errorf("git remote add: %w", err)
	}

	if ref == "" {
		if err := runGitCmd(ctx, gitBin, tmpDir, "fetch", "--depth", "1", "origin", "HEAD"); err != nil {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			// Fallback to full fetch of default refs if shallow HEAD fetch is unsupported.
			if fallbackErr := runGitCmd(ctx, gitBin, tmpDir, "fetch", "origin"); fallbackErr != nil {
				return "", fmt.Errorf("git fetch origin: %w", err)
			}
			if coErr := checkoutDefaultFallback(ctx, gitBin, tmpDir); coErr != nil {
				return "", coErr
			}
		} else if err := runGitCmd(ctx, gitBin, tmpDir, "checkout", "--force", "FETCH_HEAD"); err != nil {
			return "", fmt.Errorf("git checkout FETCH_HEAD: %w", err)
		}
	} else {
		shallowErr := runGitCmd(ctx, gitBin, tmpDir, "fetch", "--depth", "1", "origin", ref)
		if shallowErr == nil {
			if err := runGitCmd(ctx, gitBin, tmpDir, "checkout", "--force", "FETCH_HEAD"); err != nil {
				return "", fmt.Errorf("git checkout FETCH_HEAD for ref %q: %w", ref, err)
			}
		} else {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			// Remotes often disallow shallow fetch of unadvertised commit SHAs; fall back to full fetch + checkout.
			if fullErr := runGitCmd(ctx, gitBin, tmpDir, "fetch", "origin"); fullErr != nil {
				return "", fmt.Errorf("git fetch ref %q: %w", ref, shallowErr)
			}
			if err := checkoutRefAfterFullFetch(ctx, gitBin, tmpDir, ref); err != nil {
				return "", fmt.Errorf("checkout ref %q after fallback fetch: %w", ref, err)
			}
		}
	}

	sha, err := runGitOutput(ctx, gitBin, tmpDir, "rev-parse", "HEAD")
	if err != nil || sha == "" {
		return "", errors.New("git rev-parse HEAD returned empty commit SHA")
	}
	return sha, nil
}

func checkoutDefaultFallback(ctx context.Context, gitBin, tmpDir string) error {
	for _, candidate := range []string{"FETCH_HEAD", "origin/HEAD", "origin/main", "origin/master"} {
		if err := runGitCmd(ctx, gitBin, tmpDir, "checkout", "--force", candidate); err == nil {
			return nil
		}
	}
	return errors.New("git checkout failed for default branch")
}

func checkoutRefAfterFullFetch(ctx context.Context, gitBin, tmpDir, ref string) error {
	if err := runGitCmd(ctx, gitBin, tmpDir, "checkout", "--force", ref); err == nil {
		return nil
	}
	if !strings.HasPrefix(ref, "refs/") && !strings.HasPrefix(ref, "origin/") {
		if err := runGitCmd(ctx, gitBin, tmpDir, "checkout", "--force", "origin/"+ref); err == nil {
			return nil
		}
	}
	return fmt.Errorf("ref %q not found in repository", ref)
}

func runGitOutput(ctx context.Context, gitBin, dir string, args ...string) (string, error) {
	cmdArgs := append([]string{"-C", dir}, args...)
	cmd := exec.CommandContext(ctx, gitBin, cmdArgs...)
	cmd.Env = append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=true",
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return "", fmt.Errorf("%w: %s", err, msg)
		}
		return "", err
	}
	return strings.TrimSpace(stdout.String()), nil
}

func runGitCmd(ctx context.Context, gitBin, dir string, args ...string) error {
	_, err := runGitOutput(ctx, gitBin, dir, args...)
	return err
}

func resetTempDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("reset temp workspace: %w", err)
	}
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
			return fmt.Errorf("clean temp workspace entry %q: %w", entry.Name(), err)
		}
	}
	return nil
}

func fetchAndExtractArchive(ctx context.Context, client *http.Client, archiveURL, destDir, repoBase, ref string) (string, error) {
	if client == nil {
		client = &http.Client{Timeout: defaultHTTPTimeout}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, archiveURL, nil)
	if err != nil {
		return "", fmt.Errorf("build archive request: %w", err)
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("download archive %q: %w", archiveURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("archive endpoint returned HTTP %d", resp.StatusCode)
	}

	commitSHA := ""
	for _, hdrName := range []string{"X-Commit-SHA", "X-Drawctl-Commit"} {
		if cand := strings.TrimSpace(resp.Header.Get(hdrName)); isHexSHA(cand) {
			commitSHA = strings.ToLower(cand)
			break
		}
	}

	gz, err := gzip.NewReader(io.LimitReader(resp.Body, defaultArchiveMaxBytes))
	if err != nil {
		return "", fmt.Errorf("open gzip archive: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)

	type archiveEntry struct {
		rel  string
		data []byte
		mode os.FileMode
		dir  bool
	}
	var entries []archiveEntry
	var entryPaths []string
	var totalBytes int64

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("read tar archive: %w", err)
		}

		if hdr.Typeflag == tar.TypeXGlobalHeader || hdr.Typeflag == tar.TypeXHeader {
			if comment := strings.TrimSpace(hdr.PAXRecords["comment"]); commitSHA == "" && isHexSHA(comment) {
				commitSHA = strings.ToLower(comment)
			}
			continue
		}

		cleanName, err := sanitizeTarPath(hdr.Name)
		if err != nil {
			return "", err
		}
		if cleanName == "" || cleanName == "." || cleanName == ".git" || strings.HasPrefix(cleanName, ".git/") {
			continue
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			entries = append(entries, archiveEntry{rel: cleanName, dir: true, mode: 0o755})
			entryPaths = append(entryPaths, cleanName)
		case tar.TypeReg:
			if hdr.Size < 0 || totalBytes+hdr.Size > defaultArchiveMaxBytes {
				return "", fmt.Errorf("archive exceeds maximum allowed size (%d bytes)", defaultArchiveMaxBytes)
			}
			data, err := io.ReadAll(io.LimitReader(tr, defaultArchiveMaxBytes-totalBytes+1))
			if err != nil {
				return "", fmt.Errorf("read tar entry %q: %w", cleanName, err)
			}
			totalBytes += int64(len(data))
			if totalBytes > defaultArchiveMaxBytes {
				return "", fmt.Errorf("archive exceeds maximum allowed size (%d bytes)", defaultArchiveMaxBytes)
			}
			entries = append(entries, archiveEntry{rel: cleanName, data: data, mode: 0o644})
			entryPaths = append(entryPaths, cleanName)
		case tar.TypeSymlink, tar.TypeLink, tar.TypeChar, tar.TypeBlock, tar.TypeFifo:
			// Ignore symlinks, hardlinks, and device nodes from remote tarballs for containment safety.
			continue
		}
	}

	stripPrefix := detectArchiveRootPrefix(entryPaths, repoBase)
	realDest, err := resolveRootDir(destDir)
	if err != nil {
		return "", err
	}

	for _, entry := range entries {
		rel := entry.rel
		if stripPrefix != "" {
			if rel == stripPrefix {
				continue
			}
			if !strings.HasPrefix(rel, stripPrefix+"/") {
				continue
			}
			rel = strings.TrimPrefix(rel, stripPrefix+"/")
		}
		if rel == "" || rel == ".git" || strings.HasPrefix(rel, ".git/") {
			continue
		}
		normRel, err := facts.NormalizeRelPath(rel)
		if err != nil || normRel == "." {
			continue
		}

		targetPath := filepath.Join(realDest, filepath.FromSlash(normRel))
		if _, ok := containedRelPath(realDest, targetPath); !ok {
			return "", fmt.Errorf("archive entry %q escapes workspace root", entry.rel)
		}

		if entry.dir {
			if err := os.MkdirAll(targetPath, 0o755); err != nil {
				return "", fmt.Errorf("create archive directory %q: %w", normRel, err)
			}
			continue
		}

		if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
			return "", fmt.Errorf("create parent directory for %q: %w", normRel, err)
		}
		if err := os.WriteFile(targetPath, entry.data, entry.mode); err != nil {
			return "", fmt.Errorf("write archive file %q: %w", normRel, err)
		}
	}

	if commitSHA == "" && isHexSHA(ref) {
		commitSHA = strings.ToLower(ref)
	}
	return commitSHA, nil
}

func detectArchiveRootPrefix(paths []string, repoBase string) string {
	if len(paths) == 0 || repoBase == "" {
		return ""
	}
	var commonTop string
	for _, p := range paths {
		top, _, _ := strings.Cut(p, "/")
		if top == "" {
			return ""
		}
		if commonTop == "" {
			commonTop = top
			continue
		}
		if top != commonTop {
			return ""
		}
	}
	if commonTop == repoBase || strings.HasPrefix(commonTop, repoBase+"-") {
		return commonTop
	}
	return ""
}

func sanitizeTarPath(raw string) (string, error) {
	if strings.ContainsAny(raw, "\x00\\") {
		return "", fmt.Errorf("invalid tar entry path %q", raw)
	}
	if strings.HasPrefix(raw, "/") {
		return "", fmt.Errorf("absolute tar entry path %q is forbidden", raw)
	}
	trimmed := strings.TrimPrefix(raw, "./")
	if trimmed == "" || trimmed == "." {
		return "", nil
	}
	for _, seg := range strings.Split(strings.TrimSuffix(trimmed, "/"), "/") {
		if seg == ".." {
			return "", fmt.Errorf("tar entry path %q contains parent traversal", raw)
		}
	}
	cleaned := path.Clean(trimmed)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("tar entry path %q escapes root", raw)
	}
	return cleaned, nil
}

func isHexSHA(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
		if !isHex {
			return false
		}
	}
	return true
}
