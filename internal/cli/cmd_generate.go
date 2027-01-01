package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/amanmagar/drawctl/pkg/config"
	"github.com/amanmagar/drawctl/pkg/synth"
)

func init() {
	RegisterCommand(Command{
		Name:    "generate",
		Summary: "Extract facts, synthesize Architecture IR via LLM with closed-loop repair, and emit .drawio / .drawio.svg",
		Usage:   "drawctl generate [path|url] [--ref <ref>] [-o prefix] [--types context,containers,sequence,deployment] [--detail compact|full] [--provider gemini|anthropic|openai|openai-compatible|ollama] [--model <model>] [--base-url <url>] [--prune]",
		Run:     runGenerate,
	})
}

func runGenerate(ctx context.Context, app *App, args []string) error {
	fs := flag.NewFlagSet("generate", flag.ContinueOnError)
	var refFlag string
	var outFlag string
	var typesFlag string
	var detailFlag string
	var providerFlag string
	var modelFlag string
	var baseURLFlag string
	var pruneFlag bool

	fs.StringVar(&refFlag, "ref", "", "branch, tag, or commit SHA for remote repositories")
	fs.StringVar(&outFlag, "o", "", "output file prefix (strips .drawio / .drawio.svg)")
	fs.StringVar(&typesFlag, "types", "", "comma-separated diagram view types (context,containers,sequence,deployment)")
	fs.StringVar(&detailFlag, "detail", "", "extraction/layout detail level (compact|full)")
	fs.StringVar(&providerFlag, "provider", "", "LLM provider (gemini|anthropic|openai|openai-compatible|ollama)")
	fs.StringVar(&modelFlag, "model", "", "LLM model override")
	fs.StringVar(&baseURLFlag, "base-url", "", "custom LLM API base URL (e.g. http://localhost:11434/v1)")
	fs.BoolVar(&pruneFlag, "prune", false, "delete removed elements when syncing an existing diagram")

	pos, err := ParseCommandFlags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 1 {
		return NewUsageError("generate accepts at most 1 [path|url] argument, got %d", len(pos))
	}

	source := "."
	if len(pos) == 1 && strings.TrimSpace(pos[0]) != "" {
		source = pos[0]
	}

	var outSet, typesSet, detailSet, providerSet, modelSet, baseURLSet, pruneSet bool
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "o":
			outSet = true
		case "types":
			typesSet = true
		case "detail":
			detailSet = true
		case "provider":
			providerSet = true
		case "model":
			modelSet = true
		case "base-url":
			baseURLSet = true
		case "prune":
			pruneSet = true
		}
	})

	cfg := config.Default()
	if app != nil && app.GlobalCfg != nil {
		cfg = app.GlobalCfg.Clone()
	}

	if outSet {
		if strings.TrimSpace(outFlag) == "" {
			return NewUsageError("-o requires a non-empty output prefix")
		}
		cfg.Output = strings.TrimSpace(outFlag)
	}

	if typesSet {
		parsedTypes := parseCSVList(typesFlag)
		if len(parsedTypes) == 0 {
			return NewUsageError("--types must specify at least one view type when provided")
		}
		cfg.Types = parsedTypes
	} else if len(cfg.Types) == 0 {
		cfg.Types = []string{"containers"}
	}

	if detailSet {
		cfg.Extract.TerraformDetail = strings.TrimSpace(detailFlag)
	}
	if cfg.Extract.TerraformDetail == "" {
		cfg.Extract.TerraformDetail = "compact"
	}

	if providerSet {
		cfg.LLM.Provider = strings.TrimSpace(providerFlag)
	}
	if modelSet {
		cfg.LLM.Model = strings.TrimSpace(modelFlag)
	}
	if baseURLSet {
		cfg.LLM.BaseURL = strings.TrimSpace(baseURLFlag)
	}
	if pruneSet {
		cfg.Sync.Prune = pruneFlag
	}

	if err := cfg.Validate(); err != nil {
		return err
	}

	getenv := os.Getenv
	if app != nil && app.Getenv != nil {
		getenv = app.Getenv
	}

	model := strings.TrimSpace(cfg.LLM.Model)
	if !modelSet && strings.TrimSpace(getenv("DRAWCTL_MODEL")) == "" {
		if !strings.EqualFold(cfg.LLM.Provider, "gemini") && model == config.Default().LLM.Model {
			model = synth.DefaultModelForProvider(cfg.LLM.Provider)
		}
	}

	res, err := synth.Generate(ctx, synth.Options{
		Source:       source,
		Ref:          strings.TrimSpace(refFlag),
		OutputPrefix: cfg.Output,
		Types:        slices.Clone(cfg.Types),
		Detail:       cfg.Extract.TerraformDetail,
		Exclude:      slices.Clone(cfg.Extract.Exclude),
		Prune:        cfg.Sync.Prune,
		Model:        model,
		ProviderConfig: synth.ProviderConfig{
			Provider: cfg.LLM.Provider,
			Model:    model,
			BaseURL:  cfg.LLM.BaseURL,
			Getenv:   getenv,
		},
		Stderr: app.Stderr,
	})
	if err != nil {
		return err
	}

	if res.SyncResult != nil {
		for _, c := range res.SyncResult.Conflicts {
			fmt.Fprintf(
				app.Stderr,
				"conflict: view=%q element=%q manual_label=%q source_label=%q new_label=%q\n",
				c.View,
				c.ElementID,
				c.ManualLabel,
				c.SourceLabel,
				c.NewLabel,
			)
		}
	}

	for _, p := range res.WrittenFiles {
		fmt.Fprintln(app.Stdout, p)
	}
	return nil
}

func parseCSVList(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
