package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/amanmagar/drawctl/pkg/config"
)

func TestLayeredPrecedenceOrder(t *testing.T) {
	t.Parallel()

	userDir := t.TempDir()
	workDir := t.TempDir()

	writeTestFile(t, filepath.Join(userDir, "drawctl", "config.yaml"), `
output: user-out
types: [context]
extract:
  exclude: ["user_excl/**"]
  terraform_detail: full
llm:
  provider: anthropic
  model: claude-3-7-sonnet
  base_url: https://user.example/v1
sync:
  prune: true
check:
  strict: true
`)

	writeTestFile(t, filepath.Join(workDir, "drawctl.yaml"), `
output: repo-out
types: [context, deployment]
extract:
  exclude: ["repo_excl/**"]
llm:
  model: claude-sonnet-4
sync:
  prune: false
`)

	// Layer 1 (defaults) -> Layer 2 (user) -> Layer 3 (repo):
	// Verify repo overrides user where set, while user values survive where repo omits them.
	cfg, err := config.Load(config.LoadOptions{
		WorkDir:       workDir,
		UserConfigDir: userDir,
	})
	if err != nil {
		t.Fatalf("Load(user+repo) unexpected error: %v", err)
	}
	if cfg.Output != "repo-out" {
		t.Fatalf("Output = %q, want repo-out", cfg.Output)
	}
	if !slices.Equal(cfg.Types, []string{"context", "deployment"}) {
		t.Fatalf("Types = %v, want [context deployment]", cfg.Types)
	}
	if !slices.Equal(cfg.Extract.Exclude, []string{"repo_excl/**"}) {
		t.Fatalf("Exclude = %v, want [repo_excl/**]", cfg.Extract.Exclude)
	}
	if cfg.Extract.TerraformDetail != "full" {
		t.Fatalf("TerraformDetail = %q, want full (inherited from user)", cfg.Extract.TerraformDetail)
	}
	if cfg.LLM.Provider != "anthropic" {
		t.Fatalf("Provider = %q, want anthropic (inherited from user)", cfg.LLM.Provider)
	}
	if cfg.LLM.Model != "claude-sonnet-4" {
		t.Fatalf("Model = %q, want claude-sonnet-4", cfg.LLM.Model)
	}
	if cfg.LLM.BaseURL != "https://user.example/v1" {
		t.Fatalf("BaseURL = %q, want https://user.example/v1 (inherited from user)", cfg.LLM.BaseURL)
	}
	if cfg.Sync.Prune {
		t.Fatalf("Sync.Prune = true, want false (repo false must override user true)")
	}
	if !cfg.Check.Strict {
		t.Fatalf("Check.Strict = false, want true (inherited from user)")
	}

	// Layer 4 (env) overrides repo & user; Layer 5 (CLI overrides) beats env.
	env := map[string]string{
		"DRAWCTL_OUTPUT":           "env-out",
		"DRAWCTL_TYPES":            "sequence, containers",
		"DRAWCTL_EXCLUDE":          "env_excl/**, vendor/**",
		"DRAWCTL_TERRAFORM_DETAIL": "compact",
		"DRAWCTL_PROVIDER":         "openai",
		"DRAWCTL_MODEL":            "gpt-5",
		"DRAWCTL_BASE_URL":         "http://127.0.0.1:11434/v1",
		"DRAWCTL_PRUNE":            "true",
		"DRAWCTL_STRICT":           "false",
	}
	cliOutput := "cli-out"
	cliModel := "qwen2.5-coder"
	cliStrict := true

	cfg, err = config.Load(config.LoadOptions{
		WorkDir:       workDir,
		UserConfigDir: userDir,
		Getenv:        func(k string) string { return env[k] },
		Overrides: config.Overrides{
			Output: &cliOutput,
			Model:  &cliModel,
			Strict: &cliStrict,
		},
	})
	if err != nil {
		t.Fatalf("Load(all layers) unexpected error: %v", err)
	}
	if cfg.Output != "cli-out" {
		t.Fatalf("Output = %q, want cli-out", cfg.Output)
	}
	if !slices.Equal(cfg.Types, []string{"sequence", "containers"}) {
		t.Fatalf("Types = %v, want [sequence containers]", cfg.Types)
	}
	if !slices.Equal(cfg.Extract.Exclude, []string{"env_excl/**", "vendor/**"}) {
		t.Fatalf("Exclude = %v, want [env_excl/** vendor/**]", cfg.Extract.Exclude)
	}
	if cfg.Extract.TerraformDetail != "compact" {
		t.Fatalf("TerraformDetail = %q, want compact", cfg.Extract.TerraformDetail)
	}
	if cfg.LLM.Provider != "openai" {
		t.Fatalf("Provider = %q, want openai", cfg.LLM.Provider)
	}
	if cfg.LLM.Model != "qwen2.5-coder" {
		t.Fatalf("Model = %q, want qwen2.5-coder", cfg.LLM.Model)
	}
	if cfg.LLM.BaseURL != "http://127.0.0.1:11434/v1" {
		t.Fatalf("BaseURL = %q, want http://127.0.0.1:11434/v1", cfg.LLM.BaseURL)
	}
	if !cfg.Sync.Prune {
		t.Fatalf("Sync.Prune = false, want true")
	}
	if !cfg.Check.Strict {
		t.Fatalf("Check.Strict = false, want true")
	}
}

func TestRepoDiscoveryAndConfigFlagOverride(t *testing.T) {
	t.Parallel()

	t.Run("discovers dot-drawctl.yaml when drawctl.yaml is absent", func(t *testing.T) {
		t.Parallel()
		workDir := t.TempDir()
		writeTestFile(t, filepath.Join(workDir, ".drawctl.yaml"), "output: dot-arch\n")

		cfg, err := config.Load(config.LoadOptions{WorkDir: workDir})
		if err != nil {
			t.Fatalf("Load() unexpected error: %v", err)
		}
		if cfg.Output != "dot-arch" {
			t.Fatalf("Output = %q, want dot-arch", cfg.Output)
		}
	})

	t.Run("prefers drawctl.yaml over .drawctl.yaml", func(t *testing.T) {
		t.Parallel()
		workDir := t.TempDir()
		writeTestFile(t, filepath.Join(workDir, "drawctl.yaml"), "output: plain-arch\n")
		writeTestFile(t, filepath.Join(workDir, ".drawctl.yaml"), "output: dot-arch\n")

		cfg, err := config.Load(config.LoadOptions{WorkDir: workDir})
		if err != nil {
			t.Fatalf("Load() unexpected error: %v", err)
		}
		if cfg.Output != "plain-arch" {
			t.Fatalf("Output = %q, want plain-arch", cfg.Output)
		}
	})

	t.Run("explicit ConfigPath overrides automatic repo discovery", func(t *testing.T) {
		t.Parallel()
		workDir := t.TempDir()
		userDir := t.TempDir()
		writeTestFile(t, filepath.Join(userDir, "drawctl", "config.yaml"), "check:\n  strict: true\n")
		writeTestFile(t, filepath.Join(workDir, "drawctl.yaml"), "output: ignored-repo\nsync:\n  prune: true\n")
		customPath := filepath.Join(t.TempDir(), "custom.yaml")
		writeTestFile(t, customPath, "output: custom-arch\n")

		cfg, err := config.Load(config.LoadOptions{
			ConfigPath:    customPath,
			WorkDir:       workDir,
			UserConfigDir: userDir,
		})
		if err != nil {
			t.Fatalf("Load() unexpected error: %v", err)
		}
		if cfg.Output != "custom-arch" {
			t.Fatalf("Output = %q, want custom-arch", cfg.Output)
		}
		if cfg.Sync.Prune {
			t.Fatalf("Sync.Prune = true, expected drawctl.yaml to be skipped when ConfigPath is set")
		}
		if !cfg.Check.Strict {
			t.Fatalf("Check.Strict = false, expected user config layer to remain active")
		}
	})

	t.Run("missing explicit ConfigPath fails with ErrInvalidConfig", func(t *testing.T) {
		t.Parallel()
		_, err := config.Load(config.LoadOptions{
			ConfigPath: filepath.Join(t.TempDir(), "missing.yaml"),
		})
		if !errors.Is(err, config.ErrInvalidConfig) {
			t.Fatalf("expected ErrInvalidConfig, got %v", err)
		}
	})
}

func TestUserConfigHomeFallbackAndEmptyLists(t *testing.T) {
	t.Parallel()

	t.Run("discovers ~/.config/drawctl/config.yaml from HOME when UserConfigDir is empty", func(t *testing.T) {
		t.Parallel()
		home := t.TempDir()
		writeTestFile(t, filepath.Join(home, ".config", "drawctl", "config.yaml"), "llm:\n  provider: openai\n")

		cfg, err := config.Load(config.LoadOptions{
			Getenv: func(k string) string {
				if k == "HOME" {
					return home
				}
				return ""
			},
		})
		if err != nil {
			t.Fatalf("Load() unexpected error: %v", err)
		}
		if cfg.LLM.Provider != "openai" {
			t.Fatalf("Provider = %q, want openai", cfg.LLM.Provider)
		}
	})

	t.Run("explicit empty exclude list and empty base_url override prior layer", func(t *testing.T) {
		t.Parallel()
		userDir := t.TempDir()
		workDir := t.TempDir()
		writeTestFile(t, filepath.Join(userDir, "drawctl", "config.yaml"), `
llm:
  base_url: https://user.example/v1
`)
		writeTestFile(t, filepath.Join(workDir, "drawctl.yaml"), `
extract:
  exclude: []
llm:
  base_url: ""
`)

		cfg, err := config.Load(config.LoadOptions{
			WorkDir:       workDir,
			UserConfigDir: userDir,
		})
		if err != nil {
			t.Fatalf("Load() unexpected error: %v", err)
		}
		if len(cfg.Extract.Exclude) != 0 {
			t.Fatalf("Exclude = %v, want empty slice", cfg.Extract.Exclude)
		}
		if cfg.LLM.BaseURL != "" {
			t.Fatalf("BaseURL = %q, want empty string", cfg.LLM.BaseURL)
		}
	})
}

func TestEmptyYAMLFilesAllowed(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		content string
	}{
		{name: "completely empty", content: ""},
		{name: "whitespace and comments only", content: "# comment only\n   \n# another\n"},
		{name: "empty document marker", content: "---\n"},
		{name: "explicit null", content: "null\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			workDir := t.TempDir()
			writeTestFile(t, filepath.Join(workDir, "drawctl.yaml"), tc.content)

			cfg, err := config.Load(config.LoadOptions{WorkDir: workDir})
			if err != nil {
				t.Fatalf("Load() unexpected error for %s: %v", tc.name, err)
			}
			if cfg.Output != "architecture" {
				t.Fatalf("Output = %q, want default architecture", cfg.Output)
			}
		})
	}
}

func TestStrictValidationAndSecretGuardrails(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		fileName     string
		content      string
		wantSubstr   string
		asUserConfig bool
		asConfigFlag bool
	}{
		{
			name:       "unknown root key",
			fileName:   "drawctl.yaml",
			content:    "outpt: docs/arch\n",
			wantSubstr: "outpt",
		},
		{
			name:       "unknown extract key",
			fileName:   "drawctl.yaml",
			content:    "extract:\n  detial: full\n",
			wantSubstr: "detial",
		},
		{
			name:       "unknown llm key",
			fileName:   "drawctl.yaml",
			content:    "llm:\n  temperature: 0.2\n",
			wantSubstr: "temperature",
		},
		{
			name:       "unknown sync key",
			fileName:   "drawctl.yaml",
			content:    "sync:\n  auto_prune: true\n",
			wantSubstr: "auto_prune",
		},
		{
			name:       "unknown check key",
			fileName:   "drawctl.yaml",
			content:    "check:\n  fail_on_warn: true\n",
			wantSubstr: "fail_on_warn",
		},
		{
			name:         "unknown key in user config",
			fileName:     "config.yaml",
			content:      "bad_user_key: 1\n",
			wantSubstr:   "bad_user_key",
			asUserConfig: true,
		},
		{
			name:       "api_key under llm in drawctl.yaml",
			fileName:   "drawctl.yaml",
			content:    "llm:\n  provider: openai\n  api_key: sk-secret-123\n",
			wantSubstr: "environment variables",
		},
		{
			name:       "api_key at root in .drawctl.yaml",
			fileName:   ".drawctl.yaml",
			content:    "api_key: sk-secret-123\n",
			wantSubstr: "environment variables",
		},
		{
			name:         "api_key in explicit --config file",
			fileName:     "custom.yaml",
			content:      "llm:\n  API_KEY: sk-secret-123\n",
			wantSubstr:   "environment variables",
			asConfigFlag: true,
		},
		{
			name:       "apiKey camelCase under llm",
			fileName:   "drawctl.yaml",
			content:    "llm:\n  apiKey: sk-secret-123\n",
			wantSubstr: "environment variables",
		},
		{
			name:       "invalid terraform_detail",
			fileName:   "drawctl.yaml",
			content:    "extract:\n  terraform_detail: verbose\n",
			wantSubstr: "terraform_detail",
		},
		{
			name:       "invalid diagram type",
			fileName:   "drawctl.yaml",
			content:    "types: [containers, flowchart]\n",
			wantSubstr: "flowchart",
		},
		{
			name:       "empty output",
			fileName:   "drawctl.yaml",
			content:    "output: \"   \"\n",
			wantSubstr: "output",
		},
		{
			name:       "non-mapping top-level YAML",
			fileName:   "drawctl.yaml",
			content:    "- containers\n- context\n",
			wantSubstr: "mapping",
		},
		{
			name:       "multi-document YAML rejected",
			fileName:   "drawctl.yaml",
			content:    "output: a\n---\noutput: b\n",
			wantSubstr: "multiple YAML documents",
		},
		{
			name:       "malformed YAML syntax",
			fileName:   "drawctl.yaml",
			content:    "llm:\n  provider: [unclosed\n",
			wantSubstr: "parsing",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			opts := config.LoadOptions{}
			switch {
			case tc.asUserConfig:
				userDir := t.TempDir()
				writeTestFile(t, filepath.Join(userDir, "drawctl", tc.fileName), tc.content)
				opts.UserConfigDir = userDir
			case tc.asConfigFlag:
				cfgPath := filepath.Join(t.TempDir(), tc.fileName)
				writeTestFile(t, cfgPath, tc.content)
				opts.ConfigPath = cfgPath
			default:
				workDir := t.TempDir()
				writeTestFile(t, filepath.Join(workDir, tc.fileName), tc.content)
				opts.WorkDir = workDir
			}

			_, err := config.Load(opts)
			if !errors.Is(err, config.ErrInvalidConfig) {
				t.Fatalf("expected ErrInvalidConfig, got %v", err)
			}
			if !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantSubstr)
			}
		})
	}
}

func TestInvalidEnvBooleans(t *testing.T) {
	t.Parallel()

	for _, envKey := range []string{"DRAWCTL_PRUNE", "DRAWCTL_STRICT"} {
		t.Run(envKey, func(t *testing.T) {
			t.Parallel()
			_, err := config.Load(config.LoadOptions{
				Getenv: func(k string) string {
					if k == envKey {
						return "not-a-bool"
					}
					return ""
				},
			})
			if !errors.Is(err, config.ErrInvalidConfig) {
				t.Fatalf("expected ErrInvalidConfig for %s, got %v", envKey, err)
			}
		})
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%s): %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%s): %v", path, err)
	}
}
