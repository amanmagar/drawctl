package extract

import (
	"bytes"
	"context"
	"net/url"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
)

// ResolveGitInfo resolves the repository name and HEAD commit SHA for dir.
// When dir is not a git repository or has no origin remote, it falls back
// cleanly without leaking local absolute filesystem paths.
func ResolveGitInfo(ctx context.Context, dir string) (repoName string, commitSHA string) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		absDir = dir
	}
	if realDir, err := filepath.EvalSymlinks(absDir); err == nil {
		absDir = realDir
	}

	fallbackName := fallbackRepoName(absDir)

	if sha, ok := runGit(ctx, absDir, "rev-parse", "HEAD"); ok {
		commitSHA = sha
	}

	if remoteURL, ok := runGit(ctx, absDir, "remote", "get-url", "origin"); ok {
		repoName = normalizeRemoteRepoName(remoteURL, fallbackName)
	} else {
		repoName = fallbackName
	}

	return repoName, commitSHA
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

func fallbackRepoName(absDir string) string {
	base := filepath.Base(absDir)
	if base == "" || base == "." || base == "/" || base == string(filepath.Separator) {
		return "repo"
	}
	return base
}

func normalizeRemoteRepoName(rawRemote, fallback string) string {
	raw := strings.TrimSpace(rawRemote)
	if raw == "" {
		return fallback
	}

	// Handle SCP-style SSH URLs such as git@github.com:owner/repo.git
	if !strings.Contains(raw, "://") {
		if at := strings.IndexByte(raw, '@'); at >= 0 {
			rest := raw[at+1:]
			if colon := strings.IndexByte(rest, ':'); colon > 0 {
				host := rest[:colon]
				repoPath := strings.Trim(strings.TrimSuffix(rest[colon+1:], ".git"), "/")
				if host != "" && repoPath != "" {
					return host + "/" + repoPath
				}
			}
		}
		// Local filesystem remote path (e.g., /tmp/bare.git or ../bare.git): never leak absolute/relative fs paths.
		base := strings.TrimSuffix(path.Base(filepath.ToSlash(raw)), ".git")
		if base != "" && base != "." && base != "/" {
			return base
		}
		return fallback
	}

	u, err := url.Parse(raw)
	if err != nil {
		return fallback
	}
	if u.Scheme == "file" || u.Host == "" {
		base := strings.TrimSuffix(path.Base(u.Path), ".git")
		if base != "" && base != "." && base != "/" {
			return base
		}
		return fallback
	}

	repoPath := strings.Trim(strings.TrimSuffix(u.Path, ".git"), "/")
	if repoPath == "" {
		return u.Host
	}
	return u.Host + "/" + repoPath
}
