package cli_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/amanmagar/drawctl/internal/cli"
	"github.com/amanmagar/drawctl/pkg/ir"
)

func TestParseCommandFlags_BeforeAndAfterPositional(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	var out string
	var types string
	fs.StringVar(&out, "o", "", "out")
	fs.StringVar(&types, "types", "", "types")

	pos, err := cli.ParseCommandFlags(fs, []string{"spec.json", "-o", "docs/arch", "--types=containers"})
	if err != nil {
		t.Fatalf("ParseCommandFlags failed: %v", err)
	}
	if !slices.Equal(pos, []string{"spec.json"}) {
		t.Fatalf("pos = %v, want [spec.json]", pos)
	}
	if out != "docs/arch" || types != "containers" {
		t.Fatalf("out=%q types=%q", out, types)
	}
}

func TestRenderCLI_EndToEndAndExitCodes(t *testing.T) {
	tmpDir := t.TempDir()
	irPath := filepath.Join(tmpDir, "arch.ir.json")

	doc := &ir.DiagramIR{
		Schema: ir.SchemaV1,
		Metadata: ir.Metadata{
			Title:  "gateway",
			Repo:   "github.com/acme/gateway",
			Commit: "1234abcd",
		},
		Views: []ir.View{
			{
				Type:  ir.ViewContainers,
				Title: "Containers",
				Nodes: []ir.Node{
					{ID: "client", Label: "Client", Role: "external", Plane: ir.PlaneExternal},
					{ID: "gw", Label: "Gateway", Role: "gateway", Plane: ir.PlaneEdge, Provenance: []string{"cmd/gw"}},
					{ID: "worker", Label: "Worker", Role: "worker", Plane: ir.PlaneData, Provenance: []string{"internal/worker"}},
					{ID: "db", Label: "Postgres", Role: "database", Plane: ir.PlaneState, Provenance: []string{"deploy/db.yaml"}},
				},
				Edges: []ir.Edge{
					{ID: "e1", Source: "client", Target: "gw", Label: "HTTPS", Protocol: "https", Kind: ir.KindData},
					{ID: "e2", Source: "gw", Target: "worker", Label: "Dispatch", Kind: ir.KindAsync},
					{ID: "e3", Source: "worker", Target: "db", Label: "SQL", Kind: ir.KindData},
				},
			},
		},
	}

	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if err := os.WriteFile(irPath, raw, 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	t.Run("render omitted types renders all doc views and strips .drawio suffix", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		outFile := filepath.Join(tmpDir, "out", "diagram.drawio")
		code := cli.Main([]string{"render", irPath, "-o", outFile}, &stdout, &stderr)
		if code != cli.ExitOK {
			t.Fatalf("exit code = %d, stderr=%s", code, stderr.String())
		}
		if _, err := os.Stat(outFile); err != nil {
			t.Fatalf("expected %s to exist: %v", outFile, err)
		}
		content, err := os.ReadFile(outFile)
		if err != nil {
			t.Fatalf("ReadFile: %v", err)
		}
		if !strings.Contains(string(content), `data-model-id="gw"`) || !strings.Contains(string(content), `id="legend_box"`) {
			t.Fatalf("unexpected .drawio XML:\n%s", string(content))
		}
	})

	t.Run("explicit --types with present type succeeds", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		outPrefix := filepath.Join(tmpDir, "explicit-out")
		code := cli.Main([]string{"render", irPath, "--types", "containers", "-o", outPrefix}, &stdout, &stderr)
		if code != cli.ExitOK {
			t.Fatalf("exit code = %d, stderr=%s", code, stderr.String())
		}
		if _, err := os.Stat(outPrefix + ".drawio"); err != nil {
			t.Fatalf("expected %s.drawio to exist: %v", outPrefix, err)
		}
	})

	t.Run("explicit --types with absent type returns exit code 2", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := cli.Main([]string{"render", irPath, "--types", "sequence"}, &stdout, &stderr)
		if code != cli.ExitUsage {
			t.Fatalf("exit code = %d, want %d (stderr=%s)", code, cli.ExitUsage, stderr.String())
		}
		if !strings.Contains(stderr.String(), "sequence") {
			t.Fatalf("expected error naming missing type, got: %s", stderr.String())
		}
	})

	t.Run("malformed IR JSON returns exit code 2", func(t *testing.T) {
		badPath := filepath.Join(tmpDir, "bad.json")
		if err := os.WriteFile(badPath, []byte(`{"schema": "wrong"`), 0o644); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		code := cli.Main([]string{"render", badPath}, &stdout, &stderr)
		if code != cli.ExitUsage {
			t.Fatalf("exit code = %d, want %d", code, cli.ExitUsage)
		}
	})

	t.Run("global --config flag is accepted without rejecting local flags", func(t *testing.T) {
		cfgPath := filepath.Join(tmpDir, "custom.yaml")
		if err := os.WriteFile(cfgPath, []byte("output: "+filepath.Join(tmpDir, "from-cfg")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		var stdout, stderr bytes.Buffer
		outPrefix := filepath.Join(tmpDir, "cfg-out")
		code := cli.Main([]string{"--config", cfgPath, "render", irPath, "-o", outPrefix}, &stdout, &stderr)
		if code != cli.ExitOK {
			t.Fatalf("exit code = %d, stderr=%s", code, stderr.String())
		}
		if _, err := os.Stat(outPrefix + ".drawio"); err != nil {
			t.Fatalf("expected %s.drawio to exist: %v", outPrefix, err)
		}

		stdout.Reset()
		stderr.Reset()
		code = cli.Main([]string{"--config", "/tmp/nonexistent-custom.yaml", "render", irPath, "-o", outPrefix}, &stdout, &stderr)
		if code != cli.ExitUsage {
			t.Fatalf("missing --config exit code = %d, want %d (stderr=%s)", code, cli.ExitUsage, stderr.String())
		}
	})

	t.Run("unknown subcommand returns exit code 2", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := cli.Main([]string{"nope"}, &stdout, &stderr)
		if code != cli.ExitUsage {
			t.Fatalf("exit code = %d, want %d", code, cli.ExitUsage)
		}
	})

	t.Run("unsupported remote URL in extract returns exit code 2", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := cli.Main([]string{"extract", "https://bitbucket.org/org/repo"}, &stdout, &stderr)
		if code != cli.ExitUsage {
			t.Fatalf("exit code = %d, want %d (stderr=%s)", code, cli.ExitUsage, stderr.String())
		}
	})

	t.Run("unsupported --provider in generate returns exit code 2", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := cli.Main([]string{"generate", ".", "--provider", "bogus"}, &stdout, &stderr)
		if code != cli.ExitUsage {
			t.Fatalf("exit code = %d, want %d (stderr=%s)", code, cli.ExitUsage, stderr.String())
		}
		if !strings.Contains(stderr.String(), "bogus") {
			t.Fatalf("expected error naming bogus provider, got: %s", stderr.String())
		}
	})

	t.Run("empty --config value returns exit code 2", func(t *testing.T) {
		for _, args := range [][]string{
			{"--config", "", "render", irPath},
			{"-config", "", "render", irPath},
			{"--config=", "render", irPath},
			{"-config=", "render", irPath},
		} {
			var stdout, stderr bytes.Buffer
			code := cli.Main(args, &stdout, &stderr)
			if code != cli.ExitUsage {
				t.Fatalf("args %v: exit code = %d, want %d (stderr=%s)", args, code, cli.ExitUsage, stderr.String())
			}
			if !strings.Contains(stderr.String(), "non-empty") {
				t.Fatalf("args %v: expected non-empty config path error, got: %s", args, stderr.String())
			}
		}
	})
}

func TestVersionCLI(t *testing.T) {
	t.Run("root --version and -v exit 0", func(t *testing.T) {
		for _, flagArg := range []string{"--version", "-version", "-v"} {
			var stdout, stderr bytes.Buffer
			code := cli.Main([]string{flagArg}, &stdout, &stderr)
			if code != cli.ExitOK {
				t.Fatalf("%s: exit code = %d, stderr=%s", flagArg, code, stderr.String())
			}
			if !strings.HasPrefix(stdout.String(), "drawctl ") {
				t.Fatalf("%s: unexpected stdout=%q", flagArg, stdout.String())
			}
			if stderr.Len() != 0 {
				t.Fatalf("%s: unexpected stderr=%q", flagArg, stderr.String())
			}
		}
	})

	t.Run("version subcommand prints build line", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := cli.Main([]string{"version"}, &stdout, &stderr)
		if code != cli.ExitOK {
			t.Fatalf("exit code = %d, stderr=%s", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), "commit:") || !strings.Contains(stdout.String(), "platform:") {
			t.Fatalf("unexpected version output: %q", stdout.String())
		}
	})

	t.Run("version --json emits valid BuildInfo JSON", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := cli.Main([]string{"version", "--json"}, &stdout, &stderr)
		if code != cli.ExitOK {
			t.Fatalf("exit code = %d, stderr=%s", code, stderr.String())
		}
		var info cli.BuildInfo
		if err := json.Unmarshal(stdout.Bytes(), &info); err != nil {
			t.Fatalf("decode version JSON: %v (raw=%s)", err, stdout.String())
		}
		if info.Version == "" || info.GoVersion == "" || info.OS == "" || info.Arch == "" {
			t.Fatalf("incomplete BuildInfo: %+v", info)
		}
	})

	t.Run("version rejects unexpected positional args", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := cli.Main([]string{"version", "extra"}, &stdout, &stderr)
		if code != cli.ExitUsage {
			t.Fatalf("exit code = %d, want %d", code, cli.ExitUsage)
		}
	})
}
