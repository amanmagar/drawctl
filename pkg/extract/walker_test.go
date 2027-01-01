package extract_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/amanmagar/drawctl/pkg/extract"
)

func TestMatchGlob(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		pattern string
		path    string
		want    bool
	}{
		{name: "double star suffix", pattern: "mocks/**", path: "mocks/store.go", want: true},
		{name: "double star nested", pattern: "mocks/**", path: "mocks/sub/store.go", want: true},
		{name: "double star nonmatch", pattern: "mocks/**", path: "internal/mocks/store.go", want: false},
		{name: "double star prefix and suffix root", pattern: "**/testdata/**", path: "testdata/sample.go", want: true},
		{name: "double star prefix and suffix nested", pattern: "**/testdata/**", path: "pkg/extract/testdata/sample.go", want: true},
		{name: "double star middle zero segs", pattern: "a/**/b.go", path: "a/b.go", want: true},
		{name: "double star middle multi segs", pattern: "a/**/b.go", path: "a/x/y/b.go", want: true},
		{name: "vendor subtree", pattern: "vendor/**", path: "vendor/github.com/x/y.go", want: true},
		{name: "basename wildcard", pattern: "*.pb.go", path: "pkg/api/service.pb.go", want: true},
		{name: "basename wildcard nonmatch", pattern: "*.pb.go", path: "pkg/api/service.go", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := extract.MatchGlob(tt.pattern, tt.path); got != tt.want {
				t.Fatalf("MatchGlob(%q, %q) = %v, want %v", tt.pattern, tt.path, got, tt.want)
			}
		})
	}
}

func TestWalkRepo_SafetyAndExcludes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	outside := t.TempDir()

	writeTestFile(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.com/app\n\ngo 1.23\n")
	writeTestFile(t, filepath.Join(root, "cmd", "app", "main.go"), "package main\nfunc main() {}\n")
	writeTestFile(t, filepath.Join(root, "mocks", "mock_db.go"), "package mocks\n")
	writeTestFile(t, filepath.Join(root, "pkg", "testdata", "fixture.json"), "{}\n")
	writeTestFile(t, filepath.Join(root, "vendor", "dep", "dep.go"), "package dep\n")

	// Blocked secret files (including unreadable permissions on .env to prove walker never opens it).
	dotenvPath := filepath.Join(root, ".env")
	writeTestFile(t, dotenvPath, "SECRET=CANARY\n")
	if err := os.Chmod(dotenvPath, 0o000); err != nil {
		t.Fatalf("chmod .env: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dotenvPath, 0o600) })

	writeTestFile(t, filepath.Join(root, "deploy", ".env.production"), "TOKEN=CANARY\n")
	writeTestFile(t, filepath.Join(root, "infra", "prod.tfvars"), "pw=\"CANARY\"\n")
	writeTestFile(t, filepath.Join(root, "infra", "dev.tfvars.json"), "{}\n")
	writeTestFile(t, filepath.Join(root, "infra", "terraform.tfstate"), "{}\n")
	writeTestFile(t, filepath.Join(root, "infra", "terraform.tfstate.backup"), "{}\n")
	writeTestFile(t, filepath.Join(root, "certs", "server.pem"), "PEM\n")
	writeTestFile(t, filepath.Join(root, "certs", "tls.key"), "KEY\n")

	// Symlinks:
	// 1. Escaping symlink to outside file -> must be skipped.
	outsideFile := filepath.Join(outside, "escape.txt")
	writeTestFile(t, outsideFile, "outside")
	if err := os.Symlink(outsideFile, filepath.Join(root, "escape_link.txt")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	// 2. Symlink inside root pointing to blocked secret file -> must be rejected.
	if err := os.Symlink(filepath.Join(root, "certs", "tls.key"), filepath.Join(root, "innocent_alias.txt")); err != nil {
		t.Fatalf("symlink to blocked target: %v", err)
	}
	// 3. Symlink inside root pointing to valid non-blocked file -> allowed.
	if err := os.Symlink(filepath.Join(root, "go.mod"), filepath.Join(root, "go.mod.link")); err != nil {
		t.Fatalf("symlink to valid target: %v", err)
	}

	entries, err := extract.WalkRepo(root, []string{"mocks/**", "**/testdata/**", "vendor/**"})
	if err != nil {
		t.Fatalf("WalkRepo failed: %v", err)
	}

	gotPaths := make([]string, 0, len(entries))
	for _, e := range entries {
		if strings.HasPrefix(e.RelPath, "/") || strings.Contains(e.RelPath, "\\") {
			t.Fatalf("non-POSIX or non-relative path emitted: %q", e.RelPath)
		}
		gotPaths = append(gotPaths, e.RelPath)
	}

	wantPaths := []string{
		"cmd/app/main.go",
		"go.mod",
		"go.mod.link",
	}
	if !slices.Equal(gotPaths, wantPaths) {
		t.Fatalf("WalkRepo paths = %v, want %v", gotPaths, wantPaths)
	}
}

func TestNewSafeReadFile(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	outside := t.TempDir()

	writeTestFile(t, filepath.Join(root, "main.go"), "package main\n")
	writeTestFile(t, filepath.Join(root, ".env"), "SECRET=CANARY\n")
	writeTestFile(t, filepath.Join(root, "certs", "tls.key"), "PRIVATE\n")
	outsideFile := filepath.Join(outside, "secret.txt")
	writeTestFile(t, outsideFile, "outside")

	if err := os.Symlink(outsideFile, filepath.Join(root, "escape.txt")); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}
	if err := os.Symlink(filepath.Join(root, "certs", "tls.key"), filepath.Join(root, "key_alias.txt")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	readFile := extract.NewSafeReadFile(root)

	if data, err := readFile("main.go"); err != nil || string(data) != "package main\n" {
		t.Fatalf("readFile(main.go) = (%q, %v), want package main", string(data), err)
	}

	blockedCases := []string{
		"",
		".",
		"/etc/passwd",
		"../outside",
		".env",
		"certs/tls.key",
		"escape.txt",
		"key_alias.txt",
	}
	for _, p := range blockedCases {
		if _, err := readFile(p); err == nil {
			t.Fatalf("readFile(%q) unexpectedly succeeded", p)
		}
	}
}

func writeTestFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", p, err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", p, err)
	}
}
