package extract_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/amanmagar/drawctl/pkg/extract"
	"github.com/amanmagar/drawctl/pkg/facts"
)

func TestExtract_DeterminismAndZeroSecretsOrAbsPaths(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	fixtureDir := filepath.Join("testdata", "gorepo")
	absFixture, err := filepath.Abs(fixtureDir)
	if err != nil {
		t.Fatalf("filepath.Abs: %v", err)
	}

	opts := extract.ExtractOptions{
		Exclude: []string{},
		Now:     "2026-12-28T14:00:00Z",
	}

	rf1, err := extract.Extract(ctx, fixtureDir, opts)
	if err != nil {
		t.Fatalf("first Extract failed: %v", err)
	}
	rf2, err := extract.Extract(ctx, fixtureDir, opts)
	if err != nil {
		t.Fatalf("second Extract failed: %v", err)
	}

	b1, err := json.MarshalIndent(rf1, "", "  ")
	if err != nil {
		t.Fatalf("json.MarshalIndent 1: %v", err)
	}
	b2, err := json.MarshalIndent(rf2, "", "  ")
	if err != nil {
		t.Fatalf("json.MarshalIndent 2: %v", err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatalf("Extract output is not deterministic:\n--- 1 ---\n%s\n--- 2 ---\n%s", string(b1), string(b2))
	}

	serialized := string(b1)
	canaries := []string{
		"CANARY_DOTENV_NEVER_READ",
		"CANARY_PEM_NEVER_READ",
		"CANARY_KEY_NEVER_READ",
		"CANARY_TFVARS_NEVER_READ",
		"CANARY_TFSTATE_NEVER_READ",
		absFixture,
		"/Users/",
	}
	for _, canary := range canaries {
		if strings.Contains(serialized, canary) {
			t.Fatalf("RepoFacts JSON leaked forbidden string %q:\n%s", canary, serialized)
		}
	}

	for _, f := range rf1.Files {
		if _, err := facts.NormalizeRelPath(f); err != nil {
			t.Fatalf("non-repo-relative path %q in Files: %v", f, err)
		}
		if facts.IsBlockedSecretFile(f) {
			t.Fatalf("blocked secret file %q appeared in Files", f)
		}
	}

	if rf1.Summary.TotalFiles != len(rf1.Files) {
		t.Fatalf("Summary.TotalFiles = %d, want %d", rf1.Summary.TotalFiles, len(rf1.Files))
	}
}

func TestExtract_NonV1LanguageFallback(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	writeTestFile(t, filepath.Join(repo, "Cargo.toml"), "[package]\nname = \"engine\"\n")
	writeTestFile(t, filepath.Join(repo, "src", "main.rs"), "fn main() {}\n")
	writeTestFile(t, filepath.Join(repo, "pyproject.toml"), "[project]\nname = \"cli\"\n")
	writeTestFile(t, filepath.Join(repo, "scripts", "run.py"), "print('ok')\n")
	writeTestFile(t, filepath.Join(repo, "pom.xml"), "<project></project>\n")
	writeTestFile(t, filepath.Join(repo, "Main.java"), "class Main {}\n")

	rf, err := extract.Extract(context.Background(), repo, extract.ExtractOptions{
		Now: "2026-12-28T14:00:00Z",
	})
	if err != nil {
		t.Fatalf("Extract non-v1 repo failed: %v", err)
	}

	for _, wantLang := range []string{"java", "python", "rust"} {
		if !slices.Contains(rf.Languages, wantLang) {
			t.Fatalf("expected language %q in %v", wantLang, rf.Languages)
		}
	}
	if len(rf.Modules) < 3 {
		t.Fatalf("expected at least 3 discovered manifest modules, got %+v", rf.Modules)
	}
	if rf.Summary.TotalFiles != 6 {
		t.Fatalf("Summary.TotalFiles = %d, want 6", rf.Summary.TotalFiles)
	}
}

type stubSourceResolver struct {
	prefix  string
	dir     string
	repo    string
	commit  string
	err     error
	cleaned atomic.Int32
}

func (r *stubSourceResolver) CanResolve(source string) bool {
	return strings.HasPrefix(source, r.prefix)
}

func (r *stubSourceResolver) Resolve(_ context.Context, _ string, _ string) (extract.ResolvedSource, error) {
	return extract.ResolvedSource{
		LocalDir:  r.dir,
		RepoName:  r.repo,
		CommitSHA: r.commit,
		Cleanup: func() {
			r.cleaned.Add(1)
		},
	}, r.err
}

var stubResolverSeq atomic.Int64

func TestExtract_SourceResolverLifecycleAndGitInfo(t *testing.T) {
	id := stubResolverSeq.Add(1)
	okPrefix := fmt.Sprintf("stubok-%d://", id)
	errPrefix := fmt.Sprintf("stuberr-%d://", id)

	repoDir := t.TempDir()
	writeTestFile(t, filepath.Join(repoDir, "go.mod"), "module github.com/acme/resolved\n\ngo 1.23\n")
	writeTestFile(t, filepath.Join(repoDir, "main.go"), "package main\nfunc main() {}\n")

	okResolver := &stubSourceResolver{
		prefix: okPrefix,
		dir:    repoDir,
		repo:   "github.com/acme/resolved",
		commit: "deadbeef1234",
	}
	errResolver := &stubSourceResolver{
		prefix: errPrefix,
		dir:    repoDir,
		err:    errors.New("simulated fetch failure"),
	}
	extract.RegisterResolver(okResolver)
	extract.RegisterResolver(errResolver)

	rf, err := extract.Extract(context.Background(), okPrefix+"acme/resolved", extract.ExtractOptions{
		Now: "2026-12-28T14:00:00Z",
	})
	if err != nil {
		t.Fatalf("Extract with okResolver failed: %v", err)
	}
	if rf.Repo != "github.com/acme/resolved" || rf.Commit != "deadbeef1234" {
		t.Fatalf("got repo=%q commit=%q, want github.com/acme/resolved / deadbeef1234", rf.Repo, rf.Commit)
	}
	if okResolver.cleaned.Load() != 1 {
		t.Fatalf("expected Cleanup called once on success, got %d", okResolver.cleaned.Load())
	}

	if _, err := extract.Extract(context.Background(), errPrefix+"acme/broken", extract.ExtractOptions{}); err == nil {
		t.Fatalf("expected error from errResolver")
	}
	if errResolver.cleaned.Load() != 1 {
		t.Fatalf("expected Cleanup called once on error, got %d", errResolver.cleaned.Load())
	}
}

func TestResolveGitInfo(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("non-git directory falls back cleanly", func(t *testing.T) {
		t.Parallel()
		dir := filepath.Join(t.TempDir(), "my-service")
		writeTestFile(t, filepath.Join(dir, "README.md"), "hi\n")

		repo, sha := extract.ResolveGitInfo(ctx, dir)
		if repo != "my-service" {
			t.Fatalf("repo = %q, want my-service", repo)
		}
		if sha != "" {
			t.Fatalf("sha = %q, want empty", sha)
		}
	})

	t.Run("git repo resolves HEAD sha and normalized ssh origin without leaking local paths", func(t *testing.T) {
		t.Parallel()
		if _, err := exec.LookPath("git"); err != nil {
			t.Skip("git binary not available")
		}

		dir := filepath.Join(t.TempDir(), "edge-gw")
		writeTestFile(t, filepath.Join(dir, "main.go"), "package main\nfunc main() {}\n")

		run := func(args ...string) {
			cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
			}
		}

		run("init")
		run("config", "user.email", "test@example.com")
		run("config", "user.name", "Test User")
		run("config", "commit.gpgsign", "false")
		run("remote", "add", "origin", "git@github.com:acme/edge-gw.git")
		run("add", ".")
		run("commit", "--no-gpg-sign", "-m", "init")

		repo, sha := extract.ResolveGitInfo(ctx, dir)
		if repo != "github.com/acme/edge-gw" {
			t.Fatalf("repo = %q, want github.com/acme/edge-gw", repo)
		}
		if len(sha) != 40 {
			t.Fatalf("sha = %q, expected 40-char commit SHA", sha)
		}

		// Re-point origin to a local filesystem path and ensure local path is never leaked.
		run("remote", "set-url", "origin", "/tmp/some-local-dir/bare-gw.git")
		repoLocal, _ := extract.ResolveGitInfo(ctx, dir)
		if strings.Contains(repoLocal, "/tmp/") || strings.HasPrefix(repoLocal, "/") {
			t.Fatalf("ResolveGitInfo leaked local remote path: %q", repoLocal)
		}
		if repoLocal != "bare-gw" {
			t.Fatalf("repoLocal = %q, want bare-gw", repoLocal)
		}
	})
}
