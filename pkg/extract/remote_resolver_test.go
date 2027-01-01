package extract_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/amanmagar/drawctl/pkg/extract"
	"github.com/amanmagar/drawctl/pkg/facts"
)

func TestRemoteResolver_CanResolve(t *testing.T) {
	t.Parallel()

	r := extract.NewRemoteResolver(extract.RemoteResolverOptions{})

	tests := []struct {
		name   string
		source string
		want   bool
	}{
		{name: "https github", source: "https://github.com/acme/demo", want: true},
		{name: "http github", source: "http://github.com/acme/demo", want: true},
		{name: "https gitlab nested", source: "https://gitlab.com/org/sub/demo", want: true},
		{name: "ssh scheme", source: "ssh://git@github.com/acme/demo.git", want: true},
		{name: "git scp", source: "git@github.com:acme/demo.git", want: true},
		{name: "file scheme", source: "file:///tmp/repo.git", want: true},
		{name: "local dot", source: ".", want: false},
		{name: "local relative", source: "testdata/gorepo", want: false},
		{name: "local abs", source: "/tmp/local-repo", want: false},
		{name: "empty", source: "", want: false},
		{name: "test stub scheme", source: "stubok://acme/resolved", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := r.CanResolve(tt.source); got != tt.want {
				t.Fatalf("CanResolve(%q) = %v, want %v", tt.source, got, tt.want)
			}
		})
	}
}

func TestRemoteResolver_ParseRemoteURL(t *testing.T) {
	t.Parallel()

	defaultOpts := extract.RemoteResolverOptions{}

	tests := []struct {
		name          string
		rawURL        string
		opts          extract.RemoteResolverOptions
		wantErr       bool
		wantCanonical string
		wantRef       string
	}{
		{
			name:          "github standard",
			rawURL:        "https://github.com/acme/gateway",
			opts:          defaultOpts,
			wantCanonical: "github.com/acme/gateway",
		},
		{
			name:          "github dot git and uppercase host",
			rawURL:        "HTTPS://GITHUB.COM/acme/gateway.git/",
			opts:          defaultOpts,
			wantCanonical: "github.com/acme/gateway",
		},
		{
			name:          "github tree branch with slash",
			rawURL:        "https://github.com/acme/gateway/tree/feature/v2",
			opts:          defaultOpts,
			wantCanonical: "github.com/acme/gateway",
			wantRef:       "feature/v2",
		},
		{
			name:          "gitlab nested groups",
			rawURL:        "https://gitlab.com/org/platform/edge/gateway.git",
			opts:          defaultOpts,
			wantCanonical: "gitlab.com/org/platform/edge/gateway",
		},
		{
			name:          "gitlab nested groups with tree ref",
			rawURL:        "https://gitlab.com/org/platform/edge/gateway/-/tree/release/v1.0",
			opts:          defaultOpts,
			wantCanonical: "gitlab.com/org/platform/edge/gateway",
			wantRef:       "release/v1.0",
		},
		{
			name:    "reject http in default production mode",
			rawURL:  "http://github.com/acme/gateway",
			opts:    defaultOpts,
			wantErr: true,
		},
		{
			name:    "reject ssh scp",
			rawURL:  "git@github.com:acme/gateway.git",
			opts:    defaultOpts,
			wantErr: true,
		},
		{
			name:    "reject file scheme",
			rawURL:  "file:///tmp/repo.git",
			opts:    defaultOpts,
			wantErr: true,
		},
		{
			name:    "reject unsupported host",
			rawURL:  "https://bitbucket.org/acme/gateway",
			opts:    defaultOpts,
			wantErr: true,
		},
		{
			name:    "reject lookalike host",
			rawURL:  "https://github.com.evil.example/acme/gateway",
			opts:    defaultOpts,
			wantErr: true,
		},
		{
			name:    "reject embedded credentials",
			rawURL:  "https://user:secret@github.com/acme/gateway",
			opts:    defaultOpts,
			wantErr: true,
		},
		{
			name:          "terraform registry latest",
			rawURL:        "https://registry.terraform.io/modules/Azure/avm-res-network-virtualnetwork/azurerm/latest",
			opts:          defaultOpts,
			wantCanonical: "registry.terraform.io/modules/Azure/avm-res-network-virtualnetwork/azurerm",
			wantRef:       "",
		},
		{
			name:          "terraform registry pinned version",
			rawURL:        "https://registry.terraform.io/modules/terraform-aws-modules/eks/aws/20.31.0",
			opts:          defaultOpts,
			wantCanonical: "registry.terraform.io/modules/terraform-aws-modules/eks/aws",
			wantRef:       "20.31.0",
		},
		{
			name:          "opentofu registry latest",
			rawURL:        "https://registry.opentofu.org/modules/hashicorp/consul/aws/latest",
			opts:          defaultOpts,
			wantCanonical: "registry.opentofu.org/modules/hashicorp/consul/aws",
			wantRef:       "",
		},
		{
			name:    "reject terraform registry provider path",
			rawURL:  "https://registry.terraform.io/providers/hashicorp/aws/latest",
			opts:    defaultOpts,
			wantErr: true,
		},
		{
			name:    "reject token only credentials",
			rawURL:  "https://ghp_token@github.com/acme/gateway",
			opts:    defaultOpts,
			wantErr: true,
		},
		{
			name:    "reject custom port on default host",
			rawURL:  "https://github.com:8443/acme/gateway",
			opts:    defaultOpts,
			wantErr: true,
		},
		{
			name:    "reject missing repo",
			rawURL:  "https://github.com/acme",
			opts:    defaultOpts,
			wantErr: true,
		},
		{
			name:    "reject dot git empty repo",
			rawURL:  "https://github.com/acme/.git",
			opts:    defaultOpts,
			wantErr: true,
		},
		{
			name:    "reject path traversal",
			rawURL:  "https://github.com/acme/../other/gateway",
			opts:    defaultOpts,
			wantErr: true,
		},
		{
			name:    "reject percent-encoded traversal",
			rawURL:  "https://github.com/acme/%2e%2e/gateway",
			opts:    defaultOpts,
			wantErr: true,
		},
		{
			name:    "reject query parameters",
			rawURL:  "https://github.com/acme/gateway?tab=readme",
			opts:    defaultOpts,
			wantErr: true,
		},
		{
			name:    "reject github non-tree subpath",
			rawURL:  "https://github.com/acme/gateway/blob/main/README.md",
			opts:    defaultOpts,
			wantErr: true,
		},
		{
			name:    "reject github empty tree ref",
			rawURL:  "https://github.com/acme/gateway/tree/",
			opts:    defaultOpts,
			wantErr: true,
		},
		{
			name:    "reject gitlab missing repo before dash",
			rawURL:  "https://gitlab.com/org/-/tree/main",
			opts:    defaultOpts,
			wantErr: true,
		},
		{
			name:    "reject gitlab non-tree subpath",
			rawURL:  "https://gitlab.com/org/repo/-/issues",
			opts:    defaultOpts,
			wantErr: true,
		},
		{
			name:   "allow insecure http when configured for local host",
			rawURL: "http://127.0.0.1:8080/acme/gateway",
			opts: extract.RemoteResolverOptions{
				AllowedHosts:      []string{"127.0.0.1:8080"},
				AllowInsecureHTTP: true,
			},
			wantCanonical: "127.0.0.1:8080/acme/gateway",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := extract.ParseRemoteURL(tt.rawURL, tt.opts)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ParseRemoteURL(%q) succeeded, want error", tt.rawURL)
				}
				if !errors.Is(err, extract.ErrInvalidRemoteURL) {
					t.Fatalf("error = %v, want wrapping ErrInvalidRemoteURL", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseRemoteURL(%q) unexpected error: %v", tt.rawURL, err)
			}
			if got.CanonicalRepo != tt.wantCanonical {
				t.Fatalf("CanonicalRepo = %q, want %q", got.CanonicalRepo, tt.wantCanonical)
			}
			if got.URLRef != tt.wantRef {
				t.Fatalf("URLRef = %q, want %q", got.URLRef, tt.wantRef)
			}
		})
	}
}

func TestRemoteResolver_LocalBareGitAndRefResolution(t *testing.T) {
	requireGit(t, true)

	tmpRoot := t.TempDir()
	scopedTmp := filepath.Join(tmpRoot, "worktmp")
	if err := os.MkdirAll(scopedTmp, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", scopedTmp)

	fx := createRemoteGitFixture(t, tmpRoot)

	resolver := extract.NewRemoteResolver(extract.RemoteResolverOptions{
		HostRewrite: map[string]string{
			"github.com": "file://" + filepath.ToSlash(fx.bareRoot),
			"gitlab.com": "file://" + filepath.ToSlash(fx.bareRoot),
		},
	})

	ctx := context.Background()

	t.Run("default HEAD resolution and cleanup", func(t *testing.T) {
		rs, err := resolver.Resolve(ctx, "https://github.com/acme/demo", "")
		if err != nil {
			t.Fatalf("Resolve default HEAD failed: %v", err)
		}
		if rs.RepoName != "github.com/acme/demo" {
			t.Fatalf("RepoName = %q, want github.com/acme/demo", rs.RepoName)
		}
		if rs.CommitSHA != fx.shaMainV2 {
			t.Fatalf("CommitSHA = %q, want %q", rs.CommitSHA, fx.shaMainV2)
		}
		if _, err := os.Stat(filepath.Join(rs.LocalDir, "cmd", "api", "main.go")); err != nil {
			t.Fatalf("expected cmd/api/main.go in resolved workspace: %v", err)
		}
		rs.Cleanup()
		if _, err := os.Stat(rs.LocalDir); !os.IsNotExist(err) {
			t.Fatalf("expected Cleanup to remove %q, stat err=%v", rs.LocalDir, err)
		}
	})

	t.Run("branch ref resolution", func(t *testing.T) {
		rs, err := resolver.Resolve(ctx, "https://github.com/acme/demo", "feature/async")
		if err != nil {
			t.Fatalf("Resolve branch failed: %v", err)
		}
		defer rs.Cleanup()

		if rs.CommitSHA != fx.shaFeature {
			t.Fatalf("CommitSHA = %q, want %q", rs.CommitSHA, fx.shaFeature)
		}
		if _, err := os.Stat(filepath.Join(rs.LocalDir, "pkg", "worker", "worker.go")); err != nil {
			t.Fatalf("expected worker.go on feature/async branch: %v", err)
		}
	})

	t.Run("tag ref resolution", func(t *testing.T) {
		rs, err := resolver.Resolve(ctx, "https://github.com/acme/demo", "v1.2.3")
		if err != nil {
			t.Fatalf("Resolve tag failed: %v", err)
		}
		defer rs.Cleanup()

		if rs.CommitSHA != fx.shaMainV2 {
			t.Fatalf("CommitSHA = %q, want %q", rs.CommitSHA, fx.shaMainV2)
		}
	})

	t.Run("commit SHA ref resolution", func(t *testing.T) {
		rs, err := resolver.Resolve(ctx, "https://github.com/acme/demo", fx.shaMainV1)
		if err != nil {
			t.Fatalf("Resolve commit SHA failed: %v", err)
		}
		defer rs.Cleanup()

		if rs.CommitSHA != fx.shaMainV1 {
			t.Fatalf("CommitSHA = %q, want %q", rs.CommitSHA, fx.shaMainV1)
		}
		data, err := os.ReadFile(filepath.Join(rs.LocalDir, "cmd", "api", "main.go"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "version=v1") {
			t.Fatalf("expected v1 commit content, got:\n%s", string(data))
		}
	})

	t.Run("gitlab nested group URL with tree ref", func(t *testing.T) {
		rs, err := resolver.Resolve(ctx, "https://gitlab.com/org/platform/sub/svc/-/tree/feature/async", "")
		if err != nil {
			t.Fatalf("Resolve nested gitlab URL failed: %v", err)
		}
		defer rs.Cleanup()

		if rs.RepoName != "gitlab.com/org/platform/sub/svc" {
			t.Fatalf("RepoName = %q, want gitlab.com/org/platform/sub/svc", rs.RepoName)
		}
		if rs.CommitSHA != fx.shaFeature {
			t.Fatalf("CommitSHA = %q, want %q", rs.CommitSHA, fx.shaFeature)
		}
	})

	t.Run("invalid ref cleans up workspace", func(t *testing.T) {
		if _, err := resolver.Resolve(ctx, "https://github.com/acme/demo", "does-not-exist"); err == nil {
			t.Fatalf("expected error for nonexistent ref")
		}
		assertEmptyDir(t, scopedTmp)
	})

	t.Run("flag-like ref rejected as invalid", func(t *testing.T) {
		_, err := resolver.Resolve(ctx, "https://github.com/acme/demo", "--upload-pack=evil")
		if !errors.Is(err, extract.ErrInvalidRemoteURL) {
			t.Fatalf("expected ErrInvalidRemoteURL, got %v", err)
		}
		assertEmptyDir(t, scopedTmp)
	})

	t.Run("cancelled context cleans up workspace", func(t *testing.T) {
		cancelCtx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := resolver.Resolve(cancelCtx, "https://github.com/acme/demo", ""); err == nil {
			t.Fatalf("expected error on cancelled context")
		}
		assertEmptyDir(t, scopedTmp)
	})
}

func TestRemoteResolver_UnadvertisedSHAFallback_Offline(t *testing.T) {
	requireGit(t, true)

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git binary not available")
	}

	tmpRoot := t.TempDir()
	scopedTmp := filepath.Join(tmpRoot, "shatmp")
	if err := os.MkdirAll(scopedTmp, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", scopedTmp)

	fx := createRemoteGitFixture(t, tmpRoot)

	// Wrapper git binary that rejects `fetch --depth 1 origin <sha1>` just like a remote
	// with uploadpack.allowAnySHA1InWant=false, forcing RemoteResolver to fall back to
	// non-shallow `git fetch origin` + `git checkout --force <sha1>`.
	markerFile := filepath.Join(tmpRoot, "shallow-rejected.marker")
	wrapperGit := filepath.Join(tmpRoot, "git-wrapper.sh")
	script := "#!/bin/sh\n" +
		"for arg in \"$@\"; do\n" +
		"  if [ \"$arg\" = \"" + fx.shaMainV1 + "\" ]; then\n" +
		"    for prev in \"$@\"; do\n" +
		"      if [ \"$prev\" = \"--depth\" ]; then\n" +
		"        echo \"rejected\" > \"" + markerFile + "\"\n" +
		"        echo \"fatal: remote error: upload-pack: not our ref " + fx.shaMainV1 + "\" >&2\n" +
		"        exit 128\n" +
		"      fi\n" +
		"    done\n" +
		"  fi\n" +
		"done\n" +
		"exec \"" + realGit + "\" \"$@\"\n"
	if err := os.WriteFile(wrapperGit, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	resolver := extract.NewRemoteResolver(extract.RemoteResolverOptions{
		HostRewrite: map[string]string{
			"github.com": "file://" + filepath.ToSlash(fx.bareRoot),
		},
		GitBinary: wrapperGit,
	})

	rs, err := resolver.Resolve(context.Background(), "https://github.com/acme/demo", fx.shaMainV1)
	if err != nil {
		t.Fatalf("Resolve unadvertised SHA fallback failed: %v", err)
	}
	defer rs.Cleanup()

	if _, err := os.Stat(markerFile); err != nil {
		t.Fatalf("expected shallow SHA fetch attempt to be intercepted and retried via full fetch: %v", err)
	}
	if rs.CommitSHA != fx.shaMainV1 {
		t.Fatalf("CommitSHA = %q, want %q", rs.CommitSHA, fx.shaMainV1)
	}
	data, err := os.ReadFile(filepath.Join(rs.LocalDir, "cmd", "api", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "version=v1") {
		t.Fatalf("expected v1 source at sha1, got:\n%s", string(data))
	}
}

func TestRemoteResolver_SmartHTTPServerAndUnadvertisedSHA(t *testing.T) {
	requireGit(t, true)

	gitExecOut, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Skip("cannot determine git --exec-path")
	}
	backendPath := filepath.Join(strings.TrimSpace(string(gitExecOut)), "git-http-backend")
	if _, err := os.Stat(backendPath); err != nil {
		t.Skipf("git-http-backend not available at %s", backendPath)
	}

	// Clear proxy env vars so loopback smart-HTTP tests talk directly to 127.0.0.1.
	t.Setenv("HTTP_PROXY", "")
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("http_proxy", "")
	t.Setenv("https_proxy", "")

	tmpRoot := t.TempDir()
	scopedTmp := filepath.Join(tmpRoot, "httptmp")
	if err := os.MkdirAll(scopedTmp, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", scopedTmp)

	fx := createRemoteGitFixture(t, tmpRoot)

	// Serve bare repos via git-http-backend (with default uploadpack where unadvertised SHAs
	// cannot be fetched shallowly, forcing non-shallow fallback!).
	cgiHandler := &cgi.Handler{
		Path: backendPath,
		Dir:  fx.bareRoot,
		Env: []string{
			"GIT_PROJECT_ROOT=" + fx.bareRoot,
			"GIT_HTTP_EXPORT_ALL=1",
		},
	}
	srv := httptest.NewServer(cgiHandler)
	defer srv.Close()

	// Skip cleanly in restricted sandboxes that forbid loopback TCP connect().
	if conn, dialErr := net.Dial("tcp", srv.Listener.Addr().String()); dialErr != nil {
		t.Skipf("loopback TCP blocked in current environment: %v", dialErr)
	} else {
		_ = conn.Close()
	}

	resolver := extract.NewRemoteResolver(extract.RemoteResolverOptions{
		HostRewrite: map[string]string{
			"github.com": srv.URL,
		},
	})

	ctx := context.Background()

	t.Run("smart HTTP shallow branch fetch", func(t *testing.T) {
		rs, err := resolver.Resolve(ctx, "https://github.com/acme/demo", "feature/async")
		if err != nil {
			t.Fatalf("smart HTTP branch fetch failed: %v", err)
		}
		defer rs.Cleanup()

		if rs.CommitSHA != fx.shaFeature {
			t.Fatalf("CommitSHA = %q, want %q", rs.CommitSHA, fx.shaFeature)
		}
	})

	t.Run("smart HTTP unadvertised SHA triggers fallback fetch", func(t *testing.T) {
		rs, err := resolver.Resolve(ctx, "https://github.com/acme/demo", fx.shaMainV1)
		if err != nil {
			t.Fatalf("smart HTTP unadvertised SHA fetch failed: %v", err)
		}
		defer rs.Cleanup()

		if rs.CommitSHA != fx.shaMainV1 {
			t.Fatalf("CommitSHA = %q, want %q", rs.CommitSHA, fx.shaMainV1)
		}
		data, err := os.ReadFile(filepath.Join(rs.LocalDir, "cmd", "api", "main.go"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "version=v1") {
			t.Fatalf("expected v1 source at sha1, got:\n%s", string(data))
		}
	})

	t.Run("smart HTTP invalid ref cleans up temp dir", func(t *testing.T) {
		if _, err := resolver.Resolve(ctx, "https://github.com/acme/demo", "missing-ref"); err == nil {
			t.Fatalf("expected error for missing ref over smart HTTP")
		}
		assertEmptyDir(t, scopedTmp)
	})

	t.Run("direct http host allowed when AllowInsecureHTTP enabled", func(t *testing.T) {
		parsedSrv, err := url.Parse(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		httpResolver := extract.NewRemoteResolver(extract.RemoteResolverOptions{
			AllowedHosts:      []string{parsedSrv.Host},
			AllowInsecureHTTP: true,
		})
		rs, err := httpResolver.Resolve(ctx, srv.URL+"/acme/demo.git", "v1.2.3")
		if err != nil {
			t.Fatalf("direct http resolve failed: %v", err)
		}
		defer rs.Cleanup()
		if rs.CommitSHA != fx.shaMainV2 {
			t.Fatalf("CommitSHA = %q, want %q", rs.CommitSHA, fx.shaMainV2)
		}
	})
}

func TestRemoteResolver_HTTPArchiveFallbackAndSecurity(t *testing.T) {
	requireGit(t, true)

	tmpRoot := t.TempDir()
	scopedTmp := filepath.Join(tmpRoot, "archtmp")
	if err := os.MkdirAll(scopedTmp, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", scopedTmp)

	fx := createRemoteGitFixture(t, tmpRoot)

	// Build a real git archive tarball with --prefix=demo-v1.2.3/ so it includes PAX comment SHA.
	archiveBytes, err := exec.Command("git", "-C", fx.demoBare, "archive", "--format=tar.gz", "--prefix=demo-v1.2.3/", "v1.2.3").Output()
	if err != nil {
		t.Fatalf("git archive failed: %v", err)
	}

	evilArchive := buildMaliciousTarGz(t, "../../escape.txt", "pwned")

	mux := http.NewServeMux()
	mux.HandleFunc("/acme/demo/archive/v1.2.3.tar.gz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(archiveBytes)
	})
	mux.HandleFunc("/acme/demo/archive/evil.tar.gz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(evilArchive)
	})
	// All .git endpoints intentionally 404 to force archive fallback.
	// Use an in-memory RoundTripper backed by httptest.NewRecorder so archive fallback tests
	// remain 100% offline even when loopback TCP sockets are restricted.
	httpClient := &http.Client{
		Transport: handlerRoundTripper{handler: mux},
	}

	resolver := extract.NewRemoteResolver(extract.RemoteResolverOptions{
		HostRewrite: map[string]string{
			"github.com": "http://archive.local",
		},
		EnableArchiveFallback: true,
		HTTPClient:            httpClient,
		GitBinary:             filepath.Join(tmpRoot, "nonexistent-git"),
	})

	ctx := context.Background()

	t.Run("archive fallback extracts files and PAX commit SHA", func(t *testing.T) {
		rs, err := resolver.Resolve(ctx, "https://github.com/acme/demo", "v1.2.3")
		if err != nil {
			t.Fatalf("archive fallback Resolve failed: %v", err)
		}
		defer rs.Cleanup()

		if rs.CommitSHA != fx.shaMainV2 {
			t.Fatalf("CommitSHA = %q, want %q", rs.CommitSHA, fx.shaMainV2)
		}
		if _, err := os.Stat(filepath.Join(rs.LocalDir, "cmd", "api", "main.go")); err != nil {
			t.Fatalf("expected stripped root file cmd/api/main.go: %v", err)
		}
	})

	t.Run("archive path traversal rejected and cleaned up", func(t *testing.T) {
		if _, err := resolver.Resolve(ctx, "https://github.com/acme/demo", "evil"); err == nil {
			t.Fatalf("expected archive traversal error")
		}
		if _, err := os.Stat(filepath.Join(tmpRoot, "escape.txt")); !os.IsNotExist(err) {
			t.Fatalf("tar traversal wrote outside workspace!")
		}
		assertEmptyDir(t, scopedTmp)
	})

	t.Run("archive 404 rejected and cleaned up", func(t *testing.T) {
		if _, err := resolver.Resolve(ctx, "https://github.com/acme/demo", "missing"); err == nil {
			t.Fatalf("expected 404 error")
		}
		assertEmptyDir(t, scopedTmp)
	})
}

func TestRemoteResolver_ExtractEndToEndAndZeroLeakage(t *testing.T) {
	requireGit(t, true)

	tmpRoot := t.TempDir()
	scopedTmp := filepath.Join(tmpRoot, "e2etmp")
	if err := os.MkdirAll(scopedTmp, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", scopedTmp)

	fx := createRemoteGitFixture(t, tmpRoot)

	defResolver := extract.DefaultRemoteResolver()
	origOpts := defResolver.Options()
	t.Cleanup(func() {
		defResolver.SetOptions(origOpts)
	})

	defResolver.SetOptions(extract.RemoteResolverOptions{
		HostRewrite: map[string]string{
			"gitlab.com": "file://" + filepath.ToSlash(fx.bareRoot),
		},
	})

	rf, err := extract.Extract(context.Background(), "https://gitlab.com/org/platform/sub/svc", extract.ExtractOptions{
		Ref: "feature/async",
		Now: "2026-12-28T14:00:00Z",
	})
	if err != nil {
		t.Fatalf("extract.Extract remote failed: %v", err)
	}

	if rf.Repo != "gitlab.com/org/platform/sub/svc" {
		t.Fatalf("rf.Repo = %q, want gitlab.com/org/platform/sub/svc", rf.Repo)
	}
	if rf.Commit != fx.shaFeature {
		t.Fatalf("rf.Commit = %q, want %q", rf.Commit, fx.shaFeature)
	}
	if !slices.Contains(rf.Files, "pkg/worker/worker.go") {
		t.Fatalf("expected pkg/worker/worker.go in rf.Files, got %v", rf.Files)
	}
	if slices.Contains(rf.Files, ".env") {
		t.Fatalf("blocked .env file appeared in rf.Files: %v", rf.Files)
	}
	for _, f := range rf.Files {
		if _, err := facts.NormalizeRelPath(f); err != nil {
			t.Fatalf("non-repo-relative path %q: %v", f, err)
		}
	}

	raw, err := json.MarshalIndent(rf, "", "  ")
	if err != nil {
		t.Fatalf("marshal RepoFacts: %v", err)
	}
	serialized := string(raw)
	for _, forbidden := range []string{
		"CANARY_REMOTE_SECRET_DO_NOT_LEAK",
		"drawctl-remote-",
		tmpRoot,
		scopedTmp,
	} {
		if strings.Contains(serialized, forbidden) {
			t.Fatalf("RepoFacts JSON leaked forbidden string %q:\n%s", forbidden, serialized)
		}
	}

	assertEmptyDir(t, scopedTmp)
}

type remoteFixture struct {
	bareRoot   string
	demoBare   string
	svcBare    string
	shaMainV1  string
	shaMainV2  string
	shaFeature string
}

func createRemoteGitFixture(t *testing.T, root string) remoteFixture {
	t.Helper()

	work := filepath.Join(root, "work-seed")
	writeTestFile(t, filepath.Join(work, "go.mod"), "module github.com/acme/demo\n\ngo 1.23\n")
	writeTestFile(t, filepath.Join(work, "cmd", "api", "main.go"), "package main\nconst version = \"version=v1\"\nfunc main() {}\n")
	writeTestFile(t, filepath.Join(work, ".env"), "API_TOKEN=CANARY_REMOTE_SECRET_DO_NOT_LEAK\n")

	gitRun(t, work, "init", "-b", "main")
	gitRun(t, work, "config", "user.email", "test@example.com")
	gitRun(t, work, "config", "user.name", "Test User")
	gitRun(t, work, "config", "commit.gpgsign", "false")
	gitRun(t, work, "add", ".")
	gitRun(t, work, "commit", "--no-gpg-sign", "-m", "v1")
	sha1 := gitOut(t, work, "rev-parse", "HEAD")

	writeTestFile(t, filepath.Join(work, "cmd", "api", "main.go"), "package main\nconst version = \"version=v2\"\nfunc main() {}\n")
	gitRun(t, work, "add", ".")
	gitRun(t, work, "commit", "--no-gpg-sign", "-m", "v2")
	gitRun(t, work, "tag", "v1.2.3")
	sha2 := gitOut(t, work, "rev-parse", "HEAD")

	gitRun(t, work, "checkout", "-b", "feature/async")
	writeTestFile(t, filepath.Join(work, "pkg", "worker", "worker.go"), "package worker\nfunc Run() {}\n")
	gitRun(t, work, "add", ".")
	gitRun(t, work, "commit", "--no-gpg-sign", "-m", "worker")
	sha3 := gitOut(t, work, "rev-parse", "HEAD")

	gitRun(t, work, "checkout", "main")

	bareRoot := filepath.Join(root, "bare")
	demoBare := filepath.Join(bareRoot, "acme", "demo.git")
	svcBare := filepath.Join(bareRoot, "org", "platform", "sub", "svc.git")

	for _, bare := range []string{demoBare, svcBare} {
		if err := os.MkdirAll(filepath.Dir(bare), 0o755); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("git", "clone", "--bare", work, bare).CombinedOutput()
		if err != nil {
			t.Fatalf("git clone --bare failed: %v\n%s", err, string(out))
		}
		gitRun(t, bare, "symbolic-ref", "HEAD", "refs/heads/main")
		gitRun(t, bare, "update-server-info")
	}

	return remoteFixture{
		bareRoot:   bareRoot,
		demoBare:   demoBare,
		svcBare:    svcBare,
		shaMainV1:  sha1,
		shaMainV2:  sha2,
		shaFeature: sha3,
	}
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func requireGit(t *testing.T, required bool) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		if required {
			t.Skip("git binary not available")
		}
	}
}

func assertEmptyDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%q): %v", dir, err)
	}
	if len(entries) != 0 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("expected temp dir %q to be empty, found leaked entries: %v", dir, names)
	}
}

func buildMaliciousTarGz(t *testing.T, name, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{
		Name:     name,
		Mode:     0o644,
		Size:     int64(len(body)),
		Typeflag: tar.TypeReg,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type handlerRoundTripper struct {
	handler http.Handler
}

func (rt handlerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	rt.handler.ServeHTTP(rec, req)
	resp := rec.Result()
	resp.Request = req
	return resp, nil
}

func TestRemoteResolver_TerraformRegistryOffline(t *testing.T) {
	t.Parallel()
	requireGit(t, true)

	bareRoot := t.TempDir()
	repoDir := filepath.Join(bareRoot, "Azure", "terraform-azurerm-avm-res-network-virtualnetwork.git")
	workDir := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(repoDir), 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, "", "init", "--bare", repoDir)
	gitRun(t, workDir, "init", "-b", "main")
	gitRun(t, workDir, "config", "user.email", "test@example.com")
	gitRun(t, workDir, "config", "user.name", "Test")
	gitRun(t, workDir, "config", "commit.gpgsign", "false")
	if err := os.WriteFile(filepath.Join(workDir, "main.tf"), []byte(`resource "azurerm_virtual_network" "this" {}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, workDir, "add", ".")
	gitRun(t, workDir, "commit", "-m", "init vnet")
	gitRun(t, workDir, "remote", "add", "origin", repoDir)
	gitRun(t, workDir, "push", "origin", "main")

	var gotPath string
	regClient := &http.Client{
		Transport: handlerRoundTripper{
			handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]string{
					"source": "https://github.com/Azure/terraform-azurerm-avm-res-network-virtualnetwork",
				})
			}),
		},
	}

	resolver := extract.NewRemoteResolver(extract.RemoteResolverOptions{
		HTTPClient: regClient,
		HostRewrite: map[string]string{
			"github.com": "file://" + bareRoot,
		},
	})

	rs, err := resolver.Resolve(context.Background(), "https://registry.terraform.io/modules/Azure/avm-res-network-virtualnetwork/azurerm/latest", "")
	if err != nil {
		t.Fatalf("Resolve registry URL failed: %v", err)
	}
	defer rs.Cleanup()

	if gotPath != "/v1/modules/Azure/avm-res-network-virtualnetwork/azurerm" {
		t.Fatalf("registry API path = %q", gotPath)
	}
	if rs.RepoName != "github.com/Azure/terraform-azurerm-avm-res-network-virtualnetwork" {
		t.Fatalf("rs.RepoName = %q", rs.RepoName)
	}
	if len(rs.CommitSHA) < 7 {
		t.Fatalf("expected commit SHA, got %q", rs.CommitSHA)
	}
	localDir := rs.LocalDir
	rs.Cleanup()
	if _, err := os.Stat(localDir); !os.IsNotExist(err) {
		t.Fatalf("expected temp dir %q removed on Cleanup", localDir)
	}
}
