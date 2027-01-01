package facts_test

import (
	"testing"

	"github.com/amanmagar/drawctl/pkg/facts"
)

func TestNormalizeRelPath(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "simple file", input: "cmd/gateway/main.go", want: "cmd/gateway/main.go"},
		{name: "leading dot slash", input: "./internal/worker", want: "internal/worker"},
		{name: "windows slashes", input: `pkg\layout\containers.go`, want: "pkg/layout/containers.go"},
		{name: "clean double slash", input: "a//b/./c/", want: "a/b/c"},
		{name: "empty", input: "", wantErr: true},
		{name: "absolute posix", input: "/etc/passwd", wantErr: true},
		{name: "absolute windows", input: `C:\repo\main.go`, wantErr: true},
		{name: "parent traversal", input: "../secret", wantErr: true},
		{name: "nested traversal", input: "a/../../b", wantErr: true},
		{name: "internal dotdot rejected", input: "a/b/../c", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := facts.NormalizeRelPath(tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("NormalizeRelPath(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
			if !tt.wantErr && got != tt.want {
				t.Fatalf("NormalizeRelPath(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestIsBlockedSecretFile(t *testing.T) {
	tests := []struct {
		name string
		path string
		want bool
	}{
		{name: "dotenv", path: ".env", want: true},
		{name: "dotenv local", path: "deploy/.env.production", want: true},
		{name: "tfvars", path: "infra/prod.tfvars", want: true},
		{name: "tfvars json", path: "infra/dev.tfvars.json", want: true},
		{name: "tfstate", path: "terraform.tfstate", want: true},
		{name: "tfstate backup", path: "infra/terraform.tfstate.backup", want: true},
		{name: "pem", path: "certs/server.PEM", want: true},
		{name: "key", path: "certs/tls.key", want: true},
		{name: "normal tf", path: "infra/main.tf", want: false},
		{name: "normal go", path: "cmd/drawctl/main.go", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := facts.IsBlockedSecretFile(tt.path); got != tt.want {
				t.Fatalf("IsBlockedSecretFile(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestIsTestOrMockPath(t *testing.T) {
	tests := []struct {
		name string
		path string
		want bool
	}{
		{name: "go test", path: "pkg/ir/ir_test.go", want: true},
		{name: "ts test", path: "src/app.test.ts", want: true},
		{name: "ts spec", path: "src/app.spec.tsx", want: true},
		{name: "mocks dir", path: "internal/mocks/store.go", want: true},
		{name: "dunder mocks", path: "src/__mocks__/client.ts", want: true},
		{name: "testdata", path: "pkg/render/testdata/sample.drawio", want: true},
		{name: "internal test", path: "internal/test/harness.go", want: true},
		{name: "production go", path: "internal/worker/pool.go", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := facts.IsTestOrMockPath(tt.path); got != tt.want {
				t.Fatalf("IsTestOrMockPath(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

func TestRepoFacts_HasPathAndPruneDemoted(t *testing.T) {
	rf := facts.NewRepoFacts("github.com/acme/gw", "abc1234", "2026-12-28T00:00:00Z")
	rf.Files = []string{
		"cmd/gateway/main.go",
		"internal/worker/pool.go",
		"internal/mocks/mock_pool.go",
		"infra/main.tf",
	}
	rf.Packages = []facts.PackageFact{
		{Name: "worker", Path: "internal/worker", Language: "go"},
		{Name: "mocks", Path: "internal/mocks", Language: "go", Demoted: true, DemoteReason: "mock"},
	}
	rf.Terraform = &facts.TerraformFacts{
		Resources: []facts.TFResourceFact{
			{Type: "aws_vpc", Name: "main", Address: "aws_vpc.main", Path: "infra/main.tf:14"},
		},
	}
	rf.Summary = facts.SummaryFact{
		TotalFiles:          4,
		PrimaryPackages:     1,
		DemotedMockPackages: 1,
	}

	if !rf.HasPath("cmd/gateway") {
		t.Fatalf("expected HasPath to match directory prefix cmd/gateway")
	}
	if !rf.HasPath("infra/main.tf:14") {
		t.Fatalf("expected HasPath to match file with line suffix")
	}
	if rf.HasPath("/cmd/gateway") {
		t.Fatalf("expected HasPath to reject absolute path")
	}
	if rf.HasPath("nonexistent/pkg") {
		t.Fatalf("expected HasPath to reject unknown path")
	}

	pruned := rf.PruneDemoted()
	if len(pruned.Packages) != 1 || pruned.Packages[0].Name != "worker" {
		t.Fatalf("unexpected pruned packages: %+v", pruned.Packages)
	}
	if len(pruned.Files) != 3 {
		t.Fatalf("expected 3 non-mock files, got %v", pruned.Files)
	}
	if pruned.Summary.DemotedMockPackages != 1 {
		t.Fatalf("expected Summary counts preserved, got %+v", pruned.Summary)
	}
}
