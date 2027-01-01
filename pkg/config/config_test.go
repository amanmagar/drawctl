package config_test

import (
	"errors"
	"slices"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/amanmagar/drawctl/pkg/config"
)

func TestDefaultAndYAMLMarshal(t *testing.T) {
	cfg := config.Default()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Default().Validate() = %v", err)
	}

	raw, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatalf("yaml.Marshal: %v", err)
	}
	var roundTrip config.Config
	if err := yaml.Unmarshal(raw, &roundTrip); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	if roundTrip.Output != cfg.Output || !slices.Equal(roundTrip.Types, cfg.Types) {
		t.Fatalf("YAML round-trip mismatch: got %+v, want %+v", roundTrip, cfg)
	}
}

func TestLoadPrecedenceAndValidation(t *testing.T) {
	env := map[string]string{
		"DRAWCTL_OUTPUT":           "docs/env-arch",
		"DRAWCTL_TYPES":            "context, containers",
		"DRAWCTL_TERRAFORM_DETAIL": "full",
		"DRAWCTL_PROVIDER":         "openai",
		"DRAWCTL_MODEL":            "gpt-5",
		"DRAWCTL_BASE_URL":         "http://localhost:11434/v1",
		"DRAWCTL_PRUNE":            "true",
		"DRAWCTL_STRICT":           "true",
	}

	cliOut := "docs/cli-arch"
	cfg, err := config.Load(config.LoadOptions{
		Getenv: func(k string) string { return env[k] },
		Overrides: config.Overrides{
			Output: &cliOut,
		},
	})
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.Output != "docs/cli-arch" {
		t.Fatalf("Output = %q, want docs/cli-arch", cfg.Output)
	}
	if !slices.Equal(cfg.Types, []string{"context", "containers"}) {
		t.Fatalf("Types = %v", cfg.Types)
	}
	if cfg.Extract.TerraformDetail != "full" || !cfg.Sync.Prune || !cfg.Check.Strict {
		t.Fatalf("unexpected env values in cfg: %+v", cfg)
	}

	badDetail := "verbose"
	_, err = config.Load(config.LoadOptions{
		Overrides: config.Overrides{TerraformDetail: &badDetail},
	})
	if !errors.Is(err, config.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for invalid terraform_detail, got %v", err)
	}
}
