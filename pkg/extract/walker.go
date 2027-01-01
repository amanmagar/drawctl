package extract

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/amanmagar/drawctl/pkg/facts"
)

// WalkRepo safely walks rootDir and returns deterministic, sorted FileEntry
// metadata for all non-excluded, non-blocked files strictly contained within rootDir.
// It always skips .git/, enforces symlink containment, and never opens or emits
// files matching facts.IsBlockedSecretFile.
func WalkRepo(rootDir string, excludeGlobs []string) ([]FileEntry, error) {
	realRoot, err := resolveRootDir(rootDir)
	if err != nil {
		return nil, err
	}

	entries := make([]FileEntry, 0)
	walkErr := filepath.WalkDir(realRoot, func(curPath string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		relOS, err := filepath.Rel(realRoot, curPath)
		if err != nil {
			return fmt.Errorf("relative path for %q: %w", curPath, err)
		}
		if relOS == "." {
			return nil
		}

		relPosix := filepath.ToSlash(relOS)
		normRel, err := facts.NormalizeRelPath(relPosix)
		if err != nil {
			return nil
		}

		isSymlink := d.Type()&os.ModeSymlink != 0
		if d.IsDir() {
			if d.Name() == ".git" || normRel == ".git" {
				return filepath.SkipDir
			}
			if isExcludedPath(normRel, true, excludeGlobs) {
				return filepath.SkipDir
			}
			return nil
		}

		if facts.IsBlockedSecretFile(normRel) {
			return nil
		}
		if isExcludedPath(normRel, false, excludeGlobs) {
			return nil
		}

		if isSymlink {
			entry, ok := resolveSymlinkEntry(realRoot, curPath, normRel, d.Name())
			if ok {
				entries = append(entries, entry)
			}
			return nil
		}

		info, err := d.Info()
		if err != nil {
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}

		entries = append(entries, FileEntry{
			RelPath: normRel,
			Name:    d.Name(),
			Ext:     strings.ToLower(path.Ext(normRel)),
			Size:    info.Size(),
			IsDir:   false,
		})
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("walk repository: %w", walkErr)
	}

	slices.SortFunc(entries, func(a, b FileEntry) int {
		return strings.Compare(a.RelPath, b.RelPath)
	})
	return entries, nil
}

// NewSafeReadFile returns a reader function scoped strictly to rootDir.
// It rejects any path escaping rootDir, any symlink escaping rootDir,
// and any file or symlink target matching facts.IsBlockedSecretFile.
func NewSafeReadFile(rootDir string) func(relPath string) ([]byte, error) {
	realRoot, rootErr := resolveRootDir(rootDir)

	return func(relPath string) ([]byte, error) {
		if rootErr != nil {
			return nil, rootErr
		}
		norm, err := facts.NormalizeRelPath(relPath)
		if err != nil {
			return nil, fmt.Errorf("invalid relative path %q: %w", relPath, err)
		}
		if norm == "." {
			return nil, fmt.Errorf("cannot read directory %q", norm)
		}
		if facts.IsBlockedSecretFile(norm) {
			return nil, fmt.Errorf("refusing to read blocked secret file %q", norm)
		}

		candidate := filepath.Join(realRoot, filepath.FromSlash(norm))
		if _, err := os.Lstat(candidate); err != nil {
			return nil, fmt.Errorf("stat %q: %w", norm, err)
		}

		resolved, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			return nil, fmt.Errorf("resolve %q: %w", norm, err)
		}

		targetRelPosix, contained := containedRelPath(realRoot, resolved)
		if !contained || targetRelPosix == "." {
			return nil, fmt.Errorf("path %q escapes repository root", norm)
		}
		if facts.IsBlockedSecretFile(targetRelPosix) || facts.IsBlockedSecretFile(filepath.Base(resolved)) {
			return nil, fmt.Errorf("refusing to read blocked secret file target for %q", norm)
		}

		st, err := os.Stat(resolved)
		if err != nil {
			return nil, fmt.Errorf("stat resolved %q: %w", norm, err)
		}
		if st.IsDir() {
			return nil, fmt.Errorf("cannot read directory %q", norm)
		}

		data, err := os.ReadFile(resolved)
		if err != nil {
			return nil, fmt.Errorf("read %q: %w", norm, err)
		}
		return data, nil
	}
}

// MatchGlob matches a repo-relative POSIX path against a glob pattern supporting "**" segments.
func MatchGlob(pattern, relPath string) bool {
	pat := cleanGlob(pattern)
	rel, err := facts.NormalizeRelPath(relPath)
	if err != nil || rel == "." {
		return false
	}
	if pat == "" {
		return false
	}

	if !strings.Contains(pat, "/") {
		matched, err := path.Match(pat, path.Base(rel))
		if err == nil && matched {
			return true
		}
		matched, err = path.Match(pat, rel)
		return err == nil && matched
	}

	patSegs := strings.Split(pat, "/")
	pathSegs := strings.Split(rel, "/")
	return matchSegments(patSegs, pathSegs)
}

func resolveRootDir(rootDir string) (string, error) {
	if strings.TrimSpace(rootDir) == "" {
		return "", fmt.Errorf("root directory must not be empty")
	}
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return "", fmt.Errorf("resolve absolute root %q: %w", rootDir, err)
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return "", fmt.Errorf("resolve symlinks for root %q: %w", rootDir, err)
	}
	info, err := os.Stat(realRoot)
	if err != nil {
		return "", fmt.Errorf("stat root %q: %w", rootDir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("root path %q is not a directory", rootDir)
	}
	return realRoot, nil
}

func resolveSymlinkEntry(realRoot, symlinkPath, normRel, name string) (FileEntry, bool) {
	resolved, err := filepath.EvalSymlinks(symlinkPath)
	if err != nil {
		return FileEntry{}, false
	}
	targetRelPosix, contained := containedRelPath(realRoot, resolved)
	if !contained || targetRelPosix == "." {
		return FileEntry{}, false
	}
	if facts.IsBlockedSecretFile(targetRelPosix) || facts.IsBlockedSecretFile(filepath.Base(resolved)) {
		return FileEntry{}, false
	}

	st, err := os.Stat(resolved)
	if err != nil || !st.Mode().IsRegular() {
		return FileEntry{}, false
	}

	return FileEntry{
		RelPath: normRel,
		Name:    name,
		Ext:     strings.ToLower(path.Ext(normRel)),
		Size:    st.Size(),
		IsDir:   false,
	}, true
}

func containedRelPath(realRoot, target string) (string, bool) {
	rel, err := filepath.Rel(realRoot, target)
	if err != nil {
		return "", false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func isExcludedPath(relPath string, isDir bool, excludeGlobs []string) bool {
	for _, rawPat := range excludeGlobs {
		trimmedRaw := strings.TrimSpace(rawPat)
		pat := cleanGlob(trimmedRaw)
		if pat == "" {
			continue
		}
		if MatchGlob(pat, relPath) {
			return true
		}
		if strings.HasSuffix(trimmedRaw, "/") && MatchGlob(pat+"/**", relPath) {
			return true
		}
		if isDir && strings.HasSuffix(pat, "/**") {
			dirPat := strings.TrimSuffix(pat, "/**")
			if dirPat != "" && MatchGlob(dirPat, relPath) {
				return true
			}
		}
	}
	return false
}

func cleanGlob(pattern string) string {
	p := strings.TrimSpace(pattern)
	p = strings.ReplaceAll(p, "\\", "/")
	p = strings.TrimPrefix(p, "./")
	p = strings.TrimPrefix(p, "/")
	p = strings.TrimSuffix(p, "/")
	return p
}

func matchSegments(patSegs, pathSegs []string) bool {
	m, n := len(patSegs), len(pathSegs)
	dp := make([][]bool, m+1)
	for i := range dp {
		dp[i] = make([]bool, n+1)
	}
	dp[0][0] = true

	for i := 1; i <= m; i++ {
		if patSegs[i-1] == "**" {
			dp[i][0] = dp[i-1][0]
		}
	}

	for i := 1; i <= m; i++ {
		p := patSegs[i-1]
		for j := 1; j <= n; j++ {
			if p == "**" {
				dp[i][j] = dp[i-1][j] || dp[i][j-1]
				continue
			}
			if dp[i-1][j-1] && matchSegment(p, pathSegs[j-1]) {
				dp[i][j] = true
			}
		}
	}

	return dp[m][n]
}

func matchSegment(pat, seg string) bool {
	if pat == "*" || pat == "**" {
		return true
	}
	// Handle intra-segment "**" defensively by collapsing to "*".
	collapsed := strings.ReplaceAll(pat, "**", "*")
	matched, err := path.Match(collapsed, seg)
	return err == nil && matched
}
