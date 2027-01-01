package config

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// ErrInvalidConfig indicates an invalid configuration value, unknown key,
// or forbidden secret field (mapped to CLI exit code 2).
var ErrInvalidConfig = errors.New("invalid configuration")

// Config defines layered runtime configuration for drawctl.
type Config struct {
	Output  string        `yaml:"output"`
	Types   []string      `yaml:"types"`
	Extract ExtractConfig `yaml:"extract"`
	LLM     LLMConfig     `yaml:"llm"`
	Sync    SyncConfig    `yaml:"sync"`
	Check   CheckConfig   `yaml:"check"`
}

// ExtractConfig configures repository extraction behavior.
type ExtractConfig struct {
	Exclude         []string `yaml:"exclude"`
	TerraformDetail string   `yaml:"terraform_detail"`
}

// LLMConfig configures headless LLM synthesis (API keys come solely from env vars).
type LLMConfig struct {
	Provider string `yaml:"provider"`
	Model    string `yaml:"model"`
	BaseURL  string `yaml:"base_url,omitempty"`
}

// SyncConfig configures layout-preserving diagram reconciliation.
type SyncConfig struct {
	Prune bool `yaml:"prune"`
}

// CheckConfig configures offline provenance and drift gating.
type CheckConfig struct {
	Strict bool `yaml:"strict"`
}

// Overrides carries explicit CLI flag overrides with presence tracking.
type Overrides struct {
	Output          *string
	Types           []string
	TypesSet        bool
	Exclude         []string
	ExcludeSet      bool
	TerraformDetail *string
	Provider        *string
	Model           *string
	BaseURL         *string
	Prune           *bool
	Strict          *bool
}

// LoadOptions specifies config file discovery, env lookup, and CLI flag overrides.
type LoadOptions struct {
	ConfigPath    string
	WorkDir       string
	UserConfigDir string
	Getenv        func(string) string
	Overrides     Overrides
}

// LoaderFunc loads and merges layered configuration.
type LoaderFunc func(opts LoadOptions) (*Config, error)

var (
	loaderMu         sync.RWMutex
	registeredLoader LoaderFunc
)

// RegisterLoader installs the layered configuration loader (registered by loader.go).
func RegisterLoader(fn LoaderFunc) {
	loaderMu.Lock()
	defer loaderMu.Unlock()
	registeredLoader = fn
}

// Default returns built-in default configuration values.
func Default() *Config {
	return &Config{
		Output: "architecture",
		Types:  []string{"containers"},
		Extract: ExtractConfig{
			Exclude:         []string{"mocks/**", "testdata/**", "vendor/**"},
			TerraformDetail: "compact",
		},
		LLM: LLMConfig{
			Provider: "gemini",
			Model:    "gemini-2.5-pro",
		},
		Sync: SyncConfig{
			Prune: false,
		},
		Check: CheckConfig{
			Strict: false,
		},
	}
}

// Clone returns a deep copy of c.
func (c *Config) Clone() *Config {
	if c == nil {
		return Default()
	}
	cp := *c
	cp.Types = slices.Clone(c.Types)
	if cp.Types == nil {
		cp.Types = []string{}
	}
	cp.Extract.Exclude = slices.Clone(c.Extract.Exclude)
	if cp.Extract.Exclude == nil {
		cp.Extract.Exclude = []string{}
	}
	return &cp
}

// Validate checks semantic invariants of the configuration.
func (c *Config) Validate() error {
	if c == nil {
		return fmt.Errorf("%w: config is nil", ErrInvalidConfig)
	}
	if strings.TrimSpace(c.Output) == "" {
		return fmt.Errorf("%w: output prefix must not be empty", ErrInvalidConfig)
	}
	if c.Extract.TerraformDetail != "" &&
		c.Extract.TerraformDetail != "compact" &&
		c.Extract.TerraformDetail != "full" {
		return fmt.Errorf(
			"%w: extract.terraform_detail must be \"compact\" or \"full\", got %q",
			ErrInvalidConfig,
			c.Extract.TerraformDetail,
		)
	}
	for _, vt := range c.Types {
		switch vt {
		case "context", "containers", "sequence", "deployment":
		default:
			return fmt.Errorf("%w: unsupported diagram type %q", ErrInvalidConfig, vt)
		}
	}
	return nil
}

// ApplyEnv applies DRAWCTL_* environment variables onto cfg.
func ApplyEnv(cfg *Config, getenv func(string) string) error {
	if cfg == nil || getenv == nil {
		return nil
	}
	if v := strings.TrimSpace(getenv("DRAWCTL_OUTPUT")); v != "" {
		cfg.Output = v
	}
	if v := strings.TrimSpace(getenv("DRAWCTL_TYPES")); v != "" {
		cfg.Types = splitCSV(v)
	}
	if v := strings.TrimSpace(getenv("DRAWCTL_EXCLUDE")); v != "" {
		cfg.Extract.Exclude = splitCSV(v)
	}
	if v := strings.TrimSpace(getenv("DRAWCTL_TERRAFORM_DETAIL")); v != "" {
		cfg.Extract.TerraformDetail = v
	}
	if v := strings.TrimSpace(getenv("DRAWCTL_PROVIDER")); v != "" {
		cfg.LLM.Provider = v
	}
	if v := strings.TrimSpace(getenv("DRAWCTL_MODEL")); v != "" {
		cfg.LLM.Model = v
	}
	if v := strings.TrimSpace(getenv("DRAWCTL_BASE_URL")); v != "" {
		cfg.LLM.BaseURL = v
	}
	if v := strings.TrimSpace(getenv("DRAWCTL_PRUNE")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("%w: DRAWCTL_PRUNE=%q: %v", ErrInvalidConfig, v, err)
		}
		cfg.Sync.Prune = b
	}
	if v := strings.TrimSpace(getenv("DRAWCTL_STRICT")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("%w: DRAWCTL_STRICT=%q: %v", ErrInvalidConfig, v, err)
		}
		cfg.Check.Strict = b
	}
	return nil
}

// ApplyOverrides applies explicit CLI flag overrides onto cfg.
func ApplyOverrides(cfg *Config, o Overrides) {
	if cfg == nil {
		return
	}
	if o.Output != nil {
		cfg.Output = *o.Output
	}
	if o.TypesSet {
		cfg.Types = slices.Clone(o.Types)
		if cfg.Types == nil {
			cfg.Types = []string{}
		}
	}
	if o.ExcludeSet {
		cfg.Extract.Exclude = slices.Clone(o.Exclude)
		if cfg.Extract.Exclude == nil {
			cfg.Extract.Exclude = []string{}
		}
	}
	if o.TerraformDetail != nil {
		cfg.Extract.TerraformDetail = *o.TerraformDetail
	}
	if o.Provider != nil {
		cfg.LLM.Provider = *o.Provider
	}
	if o.Model != nil {
		cfg.LLM.Model = *o.Model
	}
	if o.BaseURL != nil {
		cfg.LLM.BaseURL = *o.BaseURL
	}
	if o.Prune != nil {
		cfg.Sync.Prune = *o.Prune
	}
	if o.Strict != nil {
		cfg.Check.Strict = *o.Strict
	}
}

// Load resolves configuration via the registered layered loader, or falls back to
// defaults + environment variables + CLI flag overrides.
func Load(opts LoadOptions) (*Config, error) {
	loaderMu.RLock()
	fn := registeredLoader
	loaderMu.RUnlock()
	if fn != nil {
		return fn(opts)
	}

	cfg := Default()
	if err := ApplyEnv(cfg, opts.Getenv); err != nil {
		return nil, err
	}
	ApplyOverrides(cfg, opts.Overrides)
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func splitCSV(v string) []string {
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
