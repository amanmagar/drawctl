package extract_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"github.com/amanmagar/drawctl/pkg/extract"
	"github.com/amanmagar/drawctl/pkg/facts"
)

func TestGoScanner_FixtureExtraction(t *testing.T) {
	t.Parallel()

	rf, err := extract.Extract(context.Background(), filepath.Join("testdata", "gorepo"), extract.ExtractOptions{
		Exclude: []string{}, // keep mocks/ and internal/test/ visible to test demotion tagging
		Now:     "2026-12-28T14:00:00Z",
	})
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}

	// 1. Module extraction.
	if !slices.ContainsFunc(rf.Modules, func(m facts.ModuleFact) bool {
		return m.Language == "go" && m.Name == "github.com/acme/gorepo" && m.Path == "go.mod" && m.Detail == "go 1.23"
	}) {
		t.Fatalf("expected go.mod ModuleFact, got %+v", rf.Modules)
	}

	// 2. Entrypoint extraction (main daemon).
	if !slices.ContainsFunc(rf.Entrypoints, func(e facts.EntrypointFact) bool {
		return e.Name == "gateway" && e.Kind == "daemon" && e.Path == "cmd/gateway/main.go" && !e.Demoted
	}) {
		t.Fatalf("expected gateway daemon EntrypointFact, got %+v", rf.Entrypoints)
	}

	// 3. Exported interface extraction.
	if !slices.ContainsFunc(rf.Interfaces, func(i facts.InterfaceFact) bool {
		return i.Name == "JobRunner" &&
			i.Package == "github.com/acme/gorepo/internal/worker" &&
			i.Path == "internal/worker/pool.go" &&
			slices.Equal(i.Methods, []string{"Enqueue", "Stop"}) &&
			!i.Demoted
	}) {
		t.Fatalf("expected JobRunner InterfaceFact, got %+v", rf.Interfaces)
	}

	// 4. Goroutine / worker spawning pattern.
	if !slices.ContainsFunc(rf.Services, func(s facts.ServiceFact) bool {
		return s.Kind == "worker" && s.Protocol == "goroutine" && s.Path == "internal/worker/pool.go" && !s.Demoted
	}) {
		t.Fatalf("expected worker ServiceFact, got %+v", rf.Services)
	}

	// 5. HTTP, TCP, QUIC, gRPC listeners.
	wantListeners := []struct {
		proto string
		port  string
		path  string
	}{
		{proto: "http", port: "8080", path: "cmd/gateway/main.go"},
		{proto: "tcp", port: "9090", path: "internal/grpcapi/server.go"},
		{proto: "grpc", port: "", path: "internal/grpcapi/server.go"},
		{proto: "quic", port: "4433", path: "internal/grpcapi/server.go"},
	}
	for _, wl := range wantListeners {
		if !slices.ContainsFunc(rf.Listeners, func(l facts.EndpointFact) bool {
			return l.Protocol == wl.proto && l.Port == wl.port && l.Path == wl.path && !l.Demoted
		}) {
			t.Fatalf("missing listener %+v in %+v", wl, rf.Listeners)
		}
	}

	// 6. HTTP, TCP, gRPC dialers.
	wantDialers := []struct {
		proto string
		port  string
		path  string
	}{
		{proto: "https", port: "8443", path: "internal/worker/pool.go"},
		{proto: "tcp", port: "6379", path: "internal/worker/pool.go"},
		{proto: "grpc", port: "50051", path: "internal/grpcapi/server.go"},
	}
	for _, wd := range wantDialers {
		if !slices.ContainsFunc(rf.Dialers, func(d facts.EndpointFact) bool {
			return d.Protocol == wd.proto && d.Port == wd.port && d.Path == wd.path && !d.Demoted
		}) {
			t.Fatalf("missing dialer %+v in %+v", wd, rf.Dialers)
		}
	}

	// 7. Internal dependency edges.
	if !slices.ContainsFunc(rf.Dependencies, func(d facts.DependencyEdge) bool {
		return d.From == "github.com/acme/gorepo/cmd/gateway" &&
			d.To == "github.com/acme/gorepo/internal/worker" &&
			!d.Demoted
	}) {
		t.Fatalf("expected internal dependency gateway -> worker, got %+v", rf.Dependencies)
	}
	if !slices.ContainsFunc(rf.Dependencies, func(d facts.DependencyEdge) bool {
		return d.From == "github.com/acme/gorepo/internal/worker" &&
			d.To == "github.com/acme/gorepo/internal/mocks" &&
			d.Demoted
	}) {
		t.Fatalf("expected test->mock dependency marked Demoted=true, got %+v", rf.Dependencies)
	}

	// 8. Metadata-only os.Getenv / os.LookupEnv secret keys (test-only env excluded).
	for _, wantKey := range []string{"GATEWAY_JWT_SECRET", "WORKER_API_TOKEN"} {
		if !slices.ContainsFunc(rf.Secrets, func(sec facts.SecretRef) bool {
			return sec.Name == wantKey && sec.Kind == "env" && sec.Sensitive && slices.Contains(sec.Keys, wantKey)
		}) {
			t.Fatalf("expected SecretRef %q in %+v", wantKey, rf.Secrets)
		}
	}
	if slices.ContainsFunc(rf.Secrets, func(sec facts.SecretRef) bool {
		return sec.Name == "TEST_ONLY_ENV"
	}) {
		t.Fatalf("test-only env var TEST_ONLY_ENV should not appear in production Secrets: %+v", rf.Secrets)
	}

	// 9. Package demotion and Summary counts.
	var sawMocks, sawTest, sawWorker bool
	for _, p := range rf.Packages {
		switch p.Path {
		case "internal/mocks":
			sawMocks = true
			if !p.Demoted || p.DemoteReason != "mock" {
				t.Fatalf("internal/mocks PackageFact = %+v, want Demoted=true DemoteReason=mock", p)
			}
		case "internal/test":
			sawTest = true
			if !p.Demoted || p.DemoteReason != "test" {
				t.Fatalf("internal/test PackageFact = %+v, want Demoted=true DemoteReason=test", p)
			}
		case "internal/worker":
			sawWorker = true
			if p.Demoted {
				t.Fatalf("internal/worker PackageFact should not be demoted: %+v", p)
			}
		}
	}
	if !sawMocks || !sawTest || !sawWorker {
		t.Fatalf("missing expected packages: mocks=%v test=%v worker=%v", sawMocks, sawTest, sawWorker)
	}

	if rf.Summary.PrimaryPackages != 3 {
		t.Fatalf("Summary.PrimaryPackages = %d, want 3 (cmd/gateway, internal/grpcapi, internal/worker)", rf.Summary.PrimaryPackages)
	}
	if rf.Summary.DemotedMockPackages != 1 {
		t.Fatalf("Summary.DemotedMockPackages = %d, want 1", rf.Summary.DemotedMockPackages)
	}
	if rf.Summary.DemotedTestPackages != 1 {
		t.Fatalf("Summary.DemotedTestPackages = %d, want 1", rf.Summary.DemotedTestPackages)
	}

	// 10. PruneDemoted keeps non-demoted subsystems while preserving Summary counts.
	pruned := rf.PruneDemoted()
	if len(pruned.Packages) != 3 {
		t.Fatalf("len(Pruned.Packages) = %d, want 3", len(pruned.Packages))
	}
	if pruned.Summary.DemotedMockPackages != 1 || pruned.Summary.DemotedTestPackages != 1 {
		t.Fatalf("PruneDemoted must preserve Summary counts: %+v", pruned.Summary)
	}
}

func TestGoScanner_TestOnlyPackageDemoted(t *testing.T) {
	t.Parallel()

	repo := t.TempDir()
	writeTestFile(t, filepath.Join(repo, "go.mod"), "module example.com/onlytest\n\ngo 1.23\n")
	writeTestFile(t, filepath.Join(repo, "pkg", "suite", "suite_test.go"), "package suite\nimport \"testing\"\nfunc TestX(t *testing.T) {}\n")
	writeTestFile(t, filepath.Join(repo, "cmd", "tool", "main.go"), "package main\nfunc main() {}\n")

	rf, err := extract.Extract(context.Background(), repo, extract.ExtractOptions{Now: "2026-12-28T14:00:00Z"})
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}

	if !slices.ContainsFunc(rf.Packages, func(p facts.PackageFact) bool {
		return p.Path == "pkg/suite" && p.Demoted && p.DemoteReason == "test"
	}) {
		t.Fatalf("expected test-only package pkg/suite to be demoted: %+v", rf.Packages)
	}
	if !slices.ContainsFunc(rf.Entrypoints, func(e facts.EntrypointFact) bool {
		return e.Name == "tool" && e.Kind == "cli"
	}) {
		t.Fatalf("expected tool cli entrypoint: %+v", rf.Entrypoints)
	}
}
