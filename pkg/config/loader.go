package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

func init() {
	RegisterLoader(loadLayered)
}

type fileConfig struct {
	Output  *string            `yaml:"output"`
	Types   *[]string          `yaml:"types"`
	Extract *fileExtractConfig `yaml:"extract"`
	LLM     *fileLLMConfig     `yaml:"llm"`
	Sync    *fileSyncConfig    `yaml:"sync"`
	Check   *fileCheckConfig   `yaml:"check"`
}

type fileExtractConfig struct {
	Exclude         *[]string `yaml:"exclude"`
	TerraformDetail *string   `yaml:"terraform_detail"`
}

type fileLLMConfig struct {
	Provider *string `yaml:"provider"`
	Model    *string `yaml:"model"`
	BaseURL  *string `yaml:"base_url"`
}

type fileSyncConfig struct {
	Prune *bool `yaml:"prune"`
}

type fileCheckConfig struct {
	Strict *bool `yaml:"strict"`
}

func loadLayered(opts LoadOptions) (*Config, error) {
	cfg := Default()

	userPath, err := resolveUserConfigPath(opts)
	if err != nil {
		return nil, err
	}
	if userPath != "" {
		fc, err := loadYAMLConfigFile(userPath)
		if err != nil {
			return nil, err
		}
		mergeFileConfig(cfg, fc)
	}

	repoPath, err := resolveRepoConfigPath(opts)
	if err != nil {
		return nil, err
	}
	if repoPath != "" {
		fc, err := loadYAMLConfigFile(repoPath)
		if err != nil {
			return nil, err
		}
		mergeFileConfig(cfg, fc)
	}

	if err := ApplyEnv(cfg, opts.Getenv); err != nil {
		return nil, err
	}
	ApplyOverrides(cfg, opts.Overrides)

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func resolveUserConfigPath(opts LoadOptions) (string, error) {
	candidates := make([]string, 0, 2)
	if opts.UserConfigDir != "" {
		candidates = append(candidates, filepath.Join(opts.UserConfigDir, "drawctl", "config.yaml"))
		// When running with the real OS user config dir (e.g., ~/Library/Application Support on macOS),
		// also check ~/.config/drawctl/config.yaml if the primary path is absent.
		if osCfgDir, err := os.UserConfigDir(); err == nil && opts.UserConfigDir == osCfgDir {
			if dotCfg := dotConfigPath(opts.Getenv); dotCfg != "" {
				candidates = append(candidates, dotCfg)
			}
		}
	} else if dotCfg := dotConfigPath(opts.Getenv); dotCfg != "" {
		candidates = append(candidates, dotCfg)
	}

	seen := make(map[string]struct{}, len(candidates))
	for _, candidate := range candidates {
		cleaned := filepath.Clean(candidate)
		if _, ok := seen[cleaned]; ok {
			continue
		}
		seen[cleaned] = struct{}{}

		exists, err := checkConfigFile(cleaned)
		if err != nil {
			return "", err
		}
		if exists {
			return cleaned, nil
		}
	}
	return "", nil
}

func dotConfigPath(getenv func(string) string) string {
	if getenv == nil {
		return ""
	}
	if xdg := strings.TrimSpace(getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(xdg, "drawctl", "config.yaml")
	}
	if home := strings.TrimSpace(getenv("HOME")); home != "" {
		return filepath.Join(home, ".config", "drawctl", "config.yaml")
	}
	return ""
}

func resolveRepoConfigPath(opts LoadOptions) (string, error) {
	if strings.TrimSpace(opts.ConfigPath) != "" {
		resolved := resolveExplicitConfigPath(opts.ConfigPath, opts.WorkDir)
		exists, err := checkConfigFile(resolved)
		if err != nil {
			return "", err
		}
		if !exists {
			return "", fmt.Errorf("%w: config file not found: %s", ErrInvalidConfig, opts.ConfigPath)
		}
		return resolved, nil
	}

	if opts.WorkDir == "" {
		return "", nil
	}

	for _, name := range []string{"drawctl.yaml", ".drawctl.yaml"} {
		candidate := filepath.Join(opts.WorkDir, name)
		exists, err := checkConfigFile(candidate)
		if err != nil {
			return "", err
		}
		if exists {
			return candidate, nil
		}
	}
	return "", nil
}

func resolveExplicitConfigPath(cfgPath, workDir string) string {
	if filepath.IsAbs(cfgPath) || workDir == "" {
		return cfgPath
	}
	inWorkDir := filepath.Join(workDir, cfgPath)
	if _, err := os.Stat(inWorkDir); err == nil {
		return inWorkDir
	}
	return cfgPath
}

func checkConfigFile(path string) (bool, error) {
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("%w: stat %s: %v", ErrInvalidConfig, path, err)
	}
	if info.IsDir() {
		return false, fmt.Errorf("%w: %s is a directory, expected a YAML file", ErrInvalidConfig, path)
	}
	return true, nil
}

func loadYAMLConfigFile(path string) (*fileConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%w: reading %s: %v", ErrInvalidConfig, path, err)
	}

	var root yaml.Node
	astDec := yaml.NewDecoder(bytes.NewReader(data))
	if err := astDec.Decode(&root); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: parsing %s: %v", ErrInvalidConfig, path, err)
	}

	var extra yaml.Node
	if err := astDec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, fmt.Errorf("%w: parsing %s: %v", ErrInvalidConfig, path, err)
		}
		return nil, fmt.Errorf("%w: %s contains multiple YAML documents; expected a single mapping", ErrInvalidConfig, path)
	}

	if isNullOrEmptyDocument(&root) {
		return nil, nil
	}
	if err := validateRootMapping(&root, path); err != nil {
		return nil, err
	}
	if err := rejectAPIKeyNodes(&root, path, make(map[*yaml.Node]bool)); err != nil {
		return nil, err
	}

	var fc fileConfig
	strictDec := yaml.NewDecoder(bytes.NewReader(data))
	strictDec.KnownFields(true)
	if err := strictDec.Decode(&fc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: %s: %v", ErrInvalidConfig, path, err)
	}
	return &fc, nil
}

func isNullOrEmptyDocument(root *yaml.Node) bool {
	if root == nil || len(root.Content) == 0 {
		return true
	}
	top := root.Content[0]
	return top.Kind == yaml.ScalarNode && top.Tag == "!!null"
}

func validateRootMapping(root *yaml.Node, path string) error {
	top := root.Content[0]
	if top.Kind == yaml.AliasNode && top.Alias != nil {
		top = top.Alias
	}
	if top.Kind != yaml.MappingNode {
		return fmt.Errorf("%w: %s: top-level YAML value must be a mapping", ErrInvalidConfig, path)
	}
	return nil
}

func rejectAPIKeyNodes(node *yaml.Node, path string, visited map[*yaml.Node]bool) error {
	if node == nil || visited[node] {
		return nil
	}
	visited[node] = true

	if node.Kind == yaml.AliasNode && node.Alias != nil {
		return rejectAPIKeyNodes(node.Alias, path, visited)
	}

	if node.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(node.Content); i += 2 {
			keyNode := node.Content[i]
			valNode := node.Content[i+1]
			if isForbiddenAPIKey(keyNode.Value) {
				return fmt.Errorf(
					"%w: %s: forbidden key %q (line %d) — API keys must be provided via environment variables (GEMINI_API_KEY, ANTHROPIC_API_KEY, OPENAI_API_KEY), never in config files",
					ErrInvalidConfig,
					path,
					keyNode.Value,
					keyNode.Line,
				)
			}
			if err := rejectAPIKeyNodes(valNode, path, visited); err != nil {
				return err
			}
		}
		return nil
	}

	for _, child := range node.Content {
		if err := rejectAPIKeyNodes(child, path, visited); err != nil {
			return err
		}
	}
	return nil
}

func isForbiddenAPIKey(key string) bool {
	normalized := strings.ToLower(strings.TrimSpace(key))
	normalized = strings.ReplaceAll(normalized, "-", "_")
	return normalized == "api_key" || normalized == "apikey"
}

func mergeFileConfig(cfg *Config, fc *fileConfig) {
	if cfg == nil || fc == nil {
		return
	}
	if fc.Output != nil {
		cfg.Output = *fc.Output
	}
	if fc.Types != nil {
		cfg.Types = slices.Clone(*fc.Types)
		if cfg.Types == nil {
			cfg.Types = []string{}
		}
	}
	if fc.Extract != nil {
		if fc.Extract.Exclude != nil {
			cfg.Extract.Exclude = slices.Clone(*fc.Extract.Exclude)
			if cfg.Extract.Exclude == nil {
				cfg.Extract.Exclude = []string{}
			}
		}
		if fc.Extract.TerraformDetail != nil {
			cfg.Extract.TerraformDetail = *fc.Extract.TerraformDetail
		}
	}
	if fc.LLM != nil {
		if fc.LLM.Provider != nil {
			cfg.LLM.Provider = *fc.LLM.Provider
		}
		if fc.LLM.Model != nil {
			cfg.LLM.Model = *fc.LLM.Model
		}
		if fc.LLM.BaseURL != nil {
			cfg.LLM.BaseURL = *fc.LLM.BaseURL
		}
	}
	if fc.Sync != nil && fc.Sync.Prune != nil {
		cfg.Sync.Prune = *fc.Sync.Prune
	}
	if fc.Check != nil && fc.Check.Strict != nil {
		cfg.Check.Strict = *fc.Check.Strict
	}
}
