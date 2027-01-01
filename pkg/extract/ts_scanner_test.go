package extract_test

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/amanmagar/drawctl/pkg/extract"
	"github.com/amanmagar/drawctl/pkg/facts"
)

func TestTSScanner_FixtureExtraction(t *testing.T) {
	t.Parallel()

	fixtureDir := filepath.Join("testdata", "tsrepo")
	absFixture, err := filepath.Abs(fixtureDir)
	if err != nil {
		t.Fatalf("filepath.Abs: %v", err)
	}

	rf, err := extract.Extract(context.Background(), fixtureDir, extract.ExtractOptions{
		Exclude: []string{}, // keep __mocks__/ and test/ visible to verify demotion tagging
		Now:     "2026-12-28T14:00:00Z",
	})
	if err != nil {
		t.Fatalf("Extract failed: %v", err)
	}

	if !slices.Contains(rf.Languages, "typescript") {
		t.Fatalf("expected typescript in Languages, got %v", rf.Languages)
	}

	// 1. Workspace modules (root + members) and JSONC tsconfig details.
	if !slices.ContainsFunc(rf.Modules, func(m facts.ModuleFact) bool {
		return m.Language == "typescript" &&
			m.Name == "acme-tsrepo" &&
			m.Path == "package.json" &&
			strings.Contains(m.Detail, "workspaces=packages/*")
	}) {
		t.Fatalf("expected root workspace ModuleFact, got %+v", rf.Modules)
	}
	if !slices.ContainsFunc(rf.Modules, func(m facts.ModuleFact) bool {
		return m.Language == "typescript" &&
			m.Name == "@acme/gateway" &&
			m.Path == "packages/gateway/package.json" &&
			strings.Contains(m.Detail, "workspace-member") &&
			strings.Contains(m.Detail, "rootDir=packages/gateway/src")
	}) {
		t.Fatalf("expected @acme/gateway workspace-member ModuleFact, got %+v", rf.Modules)
	}

	// 2. Entrypoints (main, bin, scripts).
	wantEntrypoints := []struct {
		name string
		kind string
		path string
	}{
		{name: "@acme/shared", kind: "library", path: "packages/shared/src/index.ts"},
		{name: "gateway-cli", kind: "cli", path: "packages/gateway/src/cli.ts"},
		{name: "@acme/gateway:start", kind: "daemon", path: "packages/gateway/src/server.ts"},
	}
	for _, we := range wantEntrypoints {
		if !slices.ContainsFunc(rf.Entrypoints, func(e facts.EntrypointFact) bool {
			return e.Name == we.name && e.Kind == we.kind && e.Path == we.path && e.Language == "typescript" && !e.Demoted
		}) {
			t.Fatalf("missing entrypoint %+v in %+v", we, rf.Entrypoints)
		}
	}

	// 3. Exported interface extraction.
	if !slices.ContainsFunc(rf.Interfaces, func(i facts.InterfaceFact) bool {
		return i.Name == "DispatchClient" &&
			i.Package == "@acme/shared" &&
			i.Path == "packages/shared/src/index.ts" &&
			slices.Equal(i.Methods, []string{"close", "enqueue"}) &&
			!i.Demoted
	}) {
		t.Fatalf("expected DispatchClient InterfaceFact, got %+v", rf.Interfaces)
	}

	// 4. Listeners & Services (HTTP, WebSocket, gRPC, Worker).
	wantListeners := []struct {
		proto string
		port  string
		path  string
	}{
		{proto: "http", port: "8080", path: "packages/gateway/src/server.ts"},
		{proto: "ws", port: "8081", path: "packages/gateway/src/server.ts"},
		{proto: "grpc", port: "50051", path: "packages/gateway/src/server.ts"},
	}
	for _, wl := range wantListeners {
		if !slices.ContainsFunc(rf.Listeners, func(l facts.EndpointFact) bool {
			return l.Protocol == wl.proto && l.Port == wl.port && l.Path == wl.path && !l.Demoted
		}) {
			t.Fatalf("missing listener %+v in %+v", wl, rf.Listeners)
		}
	}

	for _, wantKind := range []string{"http", "websocket", "grpc", "worker"} {
		if !slices.ContainsFunc(rf.Services, func(s facts.ServiceFact) bool {
			return s.Kind == wantKind && s.Path == "packages/gateway/src/server.ts" && !s.Demoted
		}) {
			t.Fatalf("missing service kind %q in %+v", wantKind, rf.Services)
		}
	}

	// 5. Outbound fetch dialer.
	if !slices.ContainsFunc(rf.Dialers, func(d facts.EndpointFact) bool {
		return d.Protocol == "https" &&
			d.Port == "8443" &&
			d.Path == "packages/shared/src/client.ts" &&
			!d.Demoted
	}) {
		t.Fatalf("expected https:8443 fetch dialer, got %+v", rf.Dialers)
	}

	// 6. Workspace and tsconfig/relative dependencies.
	if !slices.ContainsFunc(rf.Dependencies, func(d facts.DependencyEdge) bool {
		return d.From == "@acme/gateway" && d.To == "@acme/shared" && d.Kind == "workspace" && !d.Demoted
	}) {
		t.Fatalf("expected workspace dependency @acme/gateway -> @acme/shared, got %+v", rf.Dependencies)
	}
	if !slices.ContainsFunc(rf.Dependencies, func(d facts.DependencyEdge) bool {
		return d.From == "@acme/gateway" && d.To == "@acme/shared" && d.Kind == "import" && !d.Demoted
	}) {
		t.Fatalf("expected import dependency @acme/gateway -> @acme/shared, got %+v", rf.Dependencies)
	}
	if !slices.ContainsFunc(rf.Dependencies, func(d facts.DependencyEdge) bool {
		return d.From == "@acme/gateway" && strings.Contains(d.To, "__mocks__") && d.Demoted
	}) {
		t.Fatalf("expected test->mock dependency marked Demoted=true, got %+v", rf.Dependencies)
	}

	// 7. Metadata-only process.env keys (no .env, no comments/strings/test-only keys).
	for _, wantKey := range []struct {
		name      string
		sensitive bool
	}{
		{name: "GATEWAY_JWT_SECRET", sensitive: true},
		{name: "SHARED_API_TOKEN", sensitive: true},
		{name: "DATABASE_URL", sensitive: false},
	} {
		if !slices.ContainsFunc(rf.Secrets, func(sec facts.SecretRef) bool {
			return sec.Name == wantKey.name &&
				sec.Kind == "env" &&
				sec.Sensitive == wantKey.sensitive &&
				slices.Contains(sec.Keys, wantKey.name)
		}) {
			t.Fatalf("expected SecretRef %+v in %+v", wantKey, rf.Secrets)
		}
	}
	for _, forbiddenKey := range []string{"TEST_ONLY_TS_ENV", "COMMENT_IGNORED_SECRET", "STRING_IGNORED_SECRET"} {
		if slices.ContainsFunc(rf.Secrets, func(sec facts.SecretRef) bool {
			return sec.Name == forbiddenKey
		}) {
			t.Fatalf("unexpected SecretRef %q in %+v", forbiddenKey, rf.Secrets)
		}
	}

	// 8. Package demotion & exports.
	var sawMocks, sawTest, sawGateway, sawShared bool
	for _, p := range rf.Packages {
		switch p.Path {
		case "packages/gateway/__mocks__":
			sawMocks = true
			if !p.Demoted || p.DemoteReason != "mock" {
				t.Fatalf("mock package = %+v, want Demoted=true DemoteReason=mock", p)
			}
		case "test":
			sawTest = true
			if !p.Demoted || p.DemoteReason != "test" {
				t.Fatalf("test package = %+v, want Demoted=true DemoteReason=test", p)
			}
		case "packages/gateway/src":
			sawGateway = true
			if p.Demoted {
				t.Fatalf("packages/gateway/src should not be demoted: %+v", p)
			}
			for _, exp := range []string{"startGateway", "registerRoutes", "RouteConfig", "runCLI"} {
				if !slices.Contains(p.Exports, exp) {
					t.Fatalf("expected export %q on packages/gateway/src, got %v", exp, p.Exports)
				}
			}
		case "packages/shared/src":
			sawShared = true
			if p.Demoted {
				t.Fatalf("packages/shared/src should not be demoted: %+v", p)
			}
			for _, exp := range []string{"DispatchClient", "JobQueue", "createHeader", "chargeBilling"} {
				if !slices.Contains(p.Exports, exp) {
					t.Fatalf("expected export %q on packages/shared/src, got %v", exp, p.Exports)
				}
			}
		}
	}
	if !sawMocks || !sawTest || !sawGateway || !sawShared {
		t.Fatalf("missing expected packages: mocks=%v test=%v gateway=%v shared=%v", sawMocks, sawTest, sawGateway, sawShared)
	}

	// 9. Zero secret value leakage, zero absolute paths, and strictly repo-relative POSIX paths.
	rawJSON, err := json.Marshal(rf)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	for _, forbidden := range []string{"CANARY_TS_DOTENV_NEVER_READ", "supersecret_value_123", absFixture, "/Users/"} {
		if bytes.Contains(rawJSON, []byte(forbidden)) {
			t.Fatalf("RepoFacts leaked forbidden string %q", forbidden)
		}
	}
	for _, f := range rf.Files {
		if _, err := facts.NormalizeRelPath(f); err != nil {
			t.Fatalf("non-repo-relative path %q in Files: %v", f, err)
		}
		if facts.IsBlockedSecretFile(f) {
			t.Fatalf("blocked secret file %q appeared in Files", f)
		}
	}

	// 10. PruneDemoted keeps primary packages and preserves Summary counts.
	pruned := rf.PruneDemoted()
	if len(pruned.Packages) != 2 {
		t.Fatalf("len(Pruned.Packages) = %d, want 2: %+v", len(pruned.Packages), pruned.Packages)
	}
	if pruned.Summary.DemotedMockPackages != 1 || pruned.Summary.DemotedTestPackages != 1 {
		t.Fatalf("PruneDemoted must preserve Summary counts: %+v", pruned.Summary)
	}
}

func TestTSScanner_EdgeCases(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		files map[string]string
		check func(t *testing.T, rf *facts.RepoFacts)
	}{
		{
			name: "relative imports across directories and fastify/ws/destructured env",
			files: map[string]string{
				"package.json": `{"name": "edge-svc", "workspaces": {"packages": ["apps/*"]}}`,
				"tsconfig.json": `{
					// JSONC comment with URL "https://not-a-comment.local"
					"compilerOptions": {
						"rootDir": "src",
						"outDir": "build",
						"paths": {
							"@lib/*": ["./src/lib/*"],
						},
					},
				}`,
				"src/index.mts": `
					import fastify from "fastify";
					import WebSocket from "ws";
					import { helper } from "@lib/util";
					import { runJob } from "./jobs/runner.mjs";

					const { AUTH_SIGNING_KEY, PORT = "4000" } = process.env;
					const app = fastify({ logger: true });
					app.listen({ port: 4000, host: "0.0.0.0" });
					new WebSocket("wss://stream.example.com:9443/events");
					void AUTH_SIGNING_KEY;
					void PORT;
					void helper;
					void runJob;
				`,
				"src/lib/util.ts":    `export const helper = () => "ok";`,
				"src/jobs/runner.mts": `export function runJob(): void {}`,
			},
			check: func(t *testing.T, rf *facts.RepoFacts) {
				t.Helper()
				if !slices.ContainsFunc(rf.Dependencies, func(d facts.DependencyEdge) bool {
					return d.From == "edge-svc" && d.To == "edge-svc/lib" && d.Kind == "import"
				}) {
					t.Fatalf("expected @lib/* alias dependency, got %+v", rf.Dependencies)
				}
				if !slices.ContainsFunc(rf.Dependencies, func(d facts.DependencyEdge) bool {
					return d.From == "edge-svc" && d.To == "edge-svc/jobs" && d.Kind == "import"
				}) {
					t.Fatalf("expected relative .mjs -> .mts dependency, got %+v", rf.Dependencies)
				}
				if !slices.ContainsFunc(rf.Listeners, func(l facts.EndpointFact) bool {
					return l.Protocol == "http" && l.Port == "4000" && l.Path == "src/index.mts"
				}) {
					t.Fatalf("expected fastify port 4000 listener, got %+v", rf.Listeners)
				}
				if !slices.ContainsFunc(rf.Dialers, func(d facts.EndpointFact) bool {
					return d.Protocol == "wss" && d.Port == "9443" && d.Path == "src/index.mts"
				}) {
					t.Fatalf("expected wss:9443 dialer, got %+v", rf.Dialers)
				}
				if !slices.ContainsFunc(rf.Secrets, func(s facts.SecretRef) bool {
					return s.Name == "AUTH_SIGNING_KEY" && s.Sensitive
				}) {
					t.Fatalf("expected destructured AUTH_SIGNING_KEY secret, got %+v", rf.Secrets)
				}
				if !slices.ContainsFunc(rf.Secrets, func(s facts.SecretRef) bool {
					return s.Name == "PORT" && !s.Sensitive
				}) {
					t.Fatalf("expected destructured PORT env key, got %+v", rf.Secrets)
				}
			},
		},
		{
			name: "test-only directory demoted while blocked dotenv never read",
			files: map[string]string{
				".env.local":             "CANARY_LOCAL_ENV_SECRET=never_read\n",
				"src/app.ts":             `export const version = "1";`,
				"src/unit/app.spec.ts":   `const k = process.env.SPEC_ONLY_KEY; void k;`,
				"src/mocks/fake_repo.ts": `export class FakeRepo {}`,
			},
			check: func(t *testing.T, rf *facts.RepoFacts) {
				t.Helper()
				if !slices.ContainsFunc(rf.Packages, func(p facts.PackageFact) bool {
					return p.Path == "src/unit" && p.Demoted && p.DemoteReason == "test"
				}) {
					t.Fatalf("expected src/unit demoted as test, got %+v", rf.Packages)
				}
				if !slices.ContainsFunc(rf.Packages, func(p facts.PackageFact) bool {
					return p.Path == "src/mocks" && p.Demoted && p.DemoteReason == "mock"
				}) {
					t.Fatalf("expected src/mocks demoted as mock, got %+v", rf.Packages)
				}
				if slices.ContainsFunc(rf.Secrets, func(s facts.SecretRef) bool {
					return s.Name == "SPEC_ONLY_KEY" || s.Name == "CANARY_LOCAL_ENV_SECRET"
				}) {
					t.Fatalf("test/dotenv keys leaked into Secrets: %+v", rf.Secrets)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			repo := t.TempDir()
			for rel, content := range tt.files {
				writeTestFile(t, filepath.Join(repo, filepath.FromSlash(rel)), content)
			}
			rf, err := extract.Extract(context.Background(), repo, extract.ExtractOptions{
				Exclude: []string{},
				Now:     "2026-12-28T14:00:00Z",
			})
			if err != nil {
				t.Fatalf("Extract failed: %v", err)
			}
			tt.check(t, rf)
		})
	}
}
